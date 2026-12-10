package workbench

import (
	"context"
	"fmt"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/fileutils"
)

// Explorer provides unified read-only inspection across the live working directory,
// historical/in-flight VCS refs, and registered virtual workbench schemes without mutating disk.
type Explorer struct {
	fs              TreeLister
	inspector       Inspector
	versioner       Versioner
	virtualRegistry *VirtualRegistry
}

func NewExplorer(fs TreeLister, inspector Inspector, versioner Versioner) *Explorer {
	return &Explorer{
		fs:        fs,
		inspector: inspector,
		versioner: versioner,
	}
}

func (e *Explorer) WithVirtualRegistry(reg *VirtualRegistry) *Explorer {
	if e != nil {
		e.virtualRegistry = reg
	}
	return e
}

func normalizeBranch(branch string) string {
	if trimmed := strings.TrimSpace(branch); trimmed != "" {
		return trimmed
	}
	return DefaultBaseBranch
}

func normalizeCandidateIDOrRef(raw string) string {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, "refs/heads/")
	trimmed = strings.TrimPrefix(trimmed, "refs/tags/")
	trimmed = strings.TrimPrefix(trimmed, "candidate/")
	trimmed = strings.TrimPrefix(trimmed, "proposal-")
	return strings.TrimSpace(trimmed)
}

func (e *Explorer) Status(ctx context.Context, baseBranch string) (Status, error) {
	base := normalizeBranch(baseBranch)
	status := Status{
		BaseBranch:       base,
		CurrentRef:       base,
		Branches:         []string{},
		ActiveCandidates: []string{},
		Proposals:        []ProposalRecord{},
	}

	if e == nil {
		return status, nil
	}

	if e.inspector != nil {
		inspected, err := e.inspector.InspectWorkbench(ctx, base)
		if err != nil {
			return Status{}, err
		}
		if inspected.Branches == nil {
			inspected.Branches = []string{}
		}
		if inspected.ActiveCandidates == nil {
			inspected.ActiveCandidates = []string{}
		}
		if inspected.Proposals == nil {
			inspected.Proposals = []ProposalRecord{}
		}
		status = inspected
	}

	if multi, ok := e.versioner.(MultiHeadInspector); ok {
		if heads, err := multi.Heads(ctx); err == nil && len(heads) > 0 {
			status.Heads = heads
		}
	} else if headInsp, ok := e.versioner.(HeadInspector); ok {
		if sha, err := headInsp.Head(ctx); err == nil && sha != "" {
			status.Heads = map[string]string{"workbench": sha}
		}
	}

	return status, nil
}

func (e *Explorer) ListTree(ctx context.Context, baseBranch string, ref string) ([]TreeEntry, error) {
	if e == nil {
		return []TreeEntry{}, nil
	}

	trimmedRef := strings.TrimSpace(ref)
	if trimmedRef != "" {
		if e.inspector == nil {
			return nil, fmt.Errorf("workbench inspector is not configured")
		}
		entries, err := e.inspector.ListTreeAtRef(ctx, normalizeBranch(baseBranch), trimmedRef)
		if err != nil {
			return nil, err
		}
		if entries == nil {
			return []TreeEntry{}, nil
		}
		return entries, nil
	}

	if e.fs == nil {
		return []TreeEntry{}, nil
	}
	return e.fs.ListTree(ctx)
}

func (e *Explorer) InspectFile(ctx context.Context, baseBranch string, ref string, targetPath string) (FilePreview, error) {
	if e == nil {
		return FilePreview{}, fmt.Errorf("workbench explorer is not initialized")
	}

	if IsSchemeURI(targetPath) {
		if e.virtualRegistry == nil {
			return FilePreview{}, fmt.Errorf("no virtual workbench provider registered for %q", targetPath)
		}
		provider, vURI, ok := e.virtualRegistry.Match("", targetPath)
		if !ok {
			return FilePreview{}, fmt.Errorf("no virtual workbench provider registered for %q", targetPath)
		}
		item, err := provider.Read(ctx, vURI, VirtualReadOptions{})
		if err != nil {
			return FilePreview{}, err
		}
		virtualRef := item.RevisionID
		if virtualRef == "" {
			virtualRef = "virtual"
		}
		previewPath, _, _ := strings.Cut(item.URI, "#")
		preview := BuildFilePreview(previewPath, virtualRef, []byte(item.Content))
		preview.Path = item.URI
		return preview, nil
	}

	cleanSlash, err := SanitizeRelativePath(targetPath)
	if err != nil {
		return FilePreview{}, err
	}

	trimmedRef := strings.TrimSpace(ref)
	if trimmedRef == "" {
		if e.fs == nil {
			return FilePreview{}, fmt.Errorf("workbench filesystem is not initialized")
		}
		raw, readErr := e.fs.ReadFile(ctx, cleanSlash)
		if readErr != nil {
			return FilePreview{}, readErr
		}
		activeRef := normalizeBranch(baseBranch)
		if st, stErr := e.Status(ctx, activeRef); stErr == nil && st.CurrentRef != "" {
			activeRef = st.CurrentRef
		}
		return BuildFilePreview(cleanSlash, activeRef, raw), nil
	}

	if e.inspector == nil {
		return FilePreview{}, fmt.Errorf("workbench inspector is not configured")
	}

	raw, err := e.inspector.ReadFileAtRef(ctx, normalizeBranch(baseBranch), trimmedRef, cleanSlash)
	if err != nil {
		return FilePreview{}, err
	}
	return BuildFilePreview(cleanSlash, trimmedRef, raw), nil
}

// ReadCandidateDiff resolves the unified diff for an active candidate/<id> branch
// or archived proposal-<id> tag without mutating the working directory.
func (e *Explorer) ReadCandidateDiff(ctx context.Context, baseBranch string, candidateIDOrRef string) (string, error) {
	if e == nil || e.versioner == nil {
		return "", fmt.Errorf("workbench versioner is not configured")
	}
	candID := normalizeCandidateIDOrRef(candidateIDOrRef)
	if candID == "" {
		return "", fmt.Errorf("candidate ID cannot be empty")
	}
	return e.versioner.ReadCandidateDiff(ctx, normalizeBranch(baseBranch), candID)
}

// InspectCandidateChanges resolves the unified diff for candidateIDOrRef and enriches each
// changed file with exact 1-based fileutils.ChangeBlocks computed between the candidate commit
// and its pre-change parent commit (<ref>~1) when an Inspector is available.
func (e *Explorer) InspectCandidateChanges(ctx context.Context, baseBranch string, candidateIDOrRef string) (string, []FileChangeRef, error) {
	normBase := normalizeBranch(baseBranch)
	diffText, err := e.ReadCandidateDiff(ctx, normBase, candidateIDOrRef)
	if err != nil {
		return "", nil, err
	}

	files := SummarizeUnifiedDiff(diffText)
	if len(files) == 0 {
		return diffText, []FileChangeRef{}, nil
	}

	if e.inspector == nil {
		return diffText, files, nil
	}

	candID := normalizeCandidateIDOrRef(candidateIDOrRef)
	targetRef := "candidate/" + candID
	parentRef := targetRef + "~1"

	for i := range files {
		entry := &files[i]
		var newText, oldText string

		if entry.Status != "deleted" {
			if rawNew, newErr := e.inspector.ReadFileAtRef(ctx, normBase, targetRef, entry.Path); newErr == nil && !IsBinaryPayload(rawNew) {
				newText = string(rawNew)
			} else if rawTag, tagErr := e.inspector.ReadFileAtRef(ctx, normBase, "proposal-"+candID, entry.Path); tagErr == nil && !IsBinaryPayload(rawTag) {
				newText = string(rawTag)
			}
		}

		if entry.Status != "added" {
			basePath := entry.Path
			if entry.OldPath != "" {
				basePath = entry.OldPath
			}
			if rawOld, oldErr := e.inspector.ReadFileAtRef(ctx, normBase, parentRef, basePath); oldErr == nil && !IsBinaryPayload(rawOld) {
				oldText = string(rawOld)
			} else if rawTagOld, tagOldErr := e.inspector.ReadFileAtRef(ctx, normBase, "proposal-"+candID+"~1", basePath); tagOldErr == nil && !IsBinaryPayload(rawTagOld) {
				oldText = string(rawTagOld)
			} else if rawBase, baseErr := e.inspector.ReadFileAtRef(ctx, normBase, normBase, basePath); baseErr == nil && !IsBinaryPayload(rawBase) && string(rawBase) != newText {
				oldText = string(rawBase)
			}
		}

		if oldText != "" || newText != "" {
			entry.Blocks = fileutils.ComputeLineChanges(oldText, newText)
		}
	}

	return diffText, files, nil
}
