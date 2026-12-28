package thinkspace

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/tinywideclouds.com/fileindex/pkg/fileindex"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// IndexRootObserver is the directory-root lifecycle hook (satisfied by fileindex.Server)
// notified when a space workbench is created, switched to, mutated, or misses an fs:// lookup.
type IndexRootObserver interface {
	RegisterRoot(scope string, root fs.FS) error
	CheckRoot(ctx context.Context, scope string) error
}

// NotifyFileUpserted updates the active fileindex in O(1) when a file is written directly to a SourceRoot.
func (sm *ServiceManager) NotifyFileUpserted(spaceID string, rootID string, relPath string, content []byte) {
	if sm == nil || validateID(spaceID) != nil {
		return
	}
	sm.mu.RLock()
	obs := sm.indexObserver
	sm.mu.RUnlock()
	if obs == nil {
		return
	}
	if fileObs, ok := obs.(fileindex.FileObserver); ok {
		scopedRel := path.Join(NormalizeSourceRootID(rootID), strings.TrimPrefix(path.Clean(relPath), "/"))
		fileObs.UpsertFile(spaceID, scopedRel, content)
	}
}

// RelatedWorkbenchFiles queries the space's local Information AST (when backed by fileindex.GraphQuery)
// for files connected to target via outbound links, backlinks, sibling parent URIs, or shared topics.
func (sm *ServiceManager) RelatedWorkbenchFiles(ctx context.Context, spaceID string, target string, limit int) []fileindex.RelatedFile {
	if sm == nil || validateID(spaceID) != nil {
		return nil
	}
	sm.mu.RLock()
	obs := sm.indexObserver
	sm.mu.RUnlock()
	gq, ok := obs.(fileindex.GraphQuery)
	if !ok {
		return nil
	}
	related, err := gq.Related(ctx, spaceID, target, limit)
	if err != nil {
		return nil
	}
	return related
}

// SourceResolver unpacks bang-attached ContextSources at the bundle boundary:
//  1. Built-in `fs://<rootID>/<relPath>` workbench chips are read from the target SourceRoot and
//     emitted as standard relative paths (`<relPath>` on the active root, `<rootID>/<relPath>` on sibling roots),
//     enriched with a compact local Information AST neighborhood footer when connected files exist in the workbench.
//  2. Non-workbench schemes (`wiki://`, `gutenberg://`, `https://*.wikipedia.org/...`) delegate to VirtualRegistry.
//  3. Unclaimed `http(s)://` URLs remain in ContextSources for external URLContext.
type SourceResolver struct {
	manager         *ServiceManager
	spaceID         string
	activeRootID    string
	virtualRegistry *workbench.VirtualRegistry
}

// AcceptsContextSource validates whether rawURI is a recognized `fs://` workbench URI,
// a registered VirtualRegistry source, or a standard `http(s)://` web URL.
func (r *SourceResolver) AcceptsContextSource(kind string, rawURI string) (canonicalURI string, accepted bool) {
	trimmed := strings.TrimSpace(rawURI)
	if trimmed == "" {
		return "", false
	}

	if rootID, relPath, ok := workbench.ParseFSURI(trimmed); ok {
		formatted, err := workbench.FormatFSURI(rootID, relPath)
		if err != nil {
			return "", false
		}
		return formatted, true
	}

	if r != nil && r.virtualRegistry != nil {
		if _, vURI, ok := r.virtualRegistry.Match(kind, trimmed); ok {
			if strings.HasPrefix(trimmed, "https://") || strings.HasPrefix(trimmed, "http://") {
				return trimmed, true
			}
			return vURI, true
		}
	}

	if strings.HasPrefix(trimmed, "https://") || strings.HasPrefix(trimmed, "http://") {
		return trimmed, true
	}
	return "", false
}

// ResolveSources materializes built-in `fs://` and registered virtual ContextSources into
// WorkbenchItems, returning only unclaimed external web URLs in remainingWebSources.
func (r *SourceResolver) ResolveSources(
	ctx context.Context,
	sources []cognition.ContextSource,
) (
	items []cognition.WorkbenchItem,
	remainingWebSources []cognition.ContextSource,
	hasExternalAttribution bool,
	err error,
) {
	if len(sources) == 0 {
		return nil, nil, false, nil
	}

	seenPaths := make(map[string]bool, len(sources))

	for _, src := range sources {
		if ctx != nil && ctx.Err() != nil {
			return nil, nil, false, ctx.Err()
		}
		rawTarget := strings.TrimSpace(src.URL)
		if rawTarget == "" {
			rawTarget = strings.TrimSpace(src.RetrievalURL)
		}
		if rawTarget == "" {
			continue
		}

		// 1. Built-in workbench transport URI (`fs://<rootID>/<relPath>`) -> unpacked to standard relative path
		if rootID, relPath, isFS := workbench.ParseFSURI(rawTarget); isFS {
			item, resolveErr := r.resolveBuiltInFS(ctx, rootID, relPath, src.Title)
			if resolveErr != nil {
				return nil, nil, false, resolveErr
			}
			if !seenPaths[item.Path] {
				seenPaths[item.Path] = true
				items = append(items, item)
			}
			continue
		}

		// 2. Delegated external VirtualRegistry scheme (`wiki://`, `gutenberg://`, etc.)
		if r != nil && r.virtualRegistry != nil {
			vItem, matched, vErr := r.virtualRegistry.ReadOrFailureStub(
				ctx,
				src.Kind,
				rawTarget,
				src.Title,
				workbench.VirtualReadOptions{},
			)
			if vErr != nil {
				return nil, nil, false, vErr
			}
			if matched {
				if seenPaths[vItem.URI] {
					continue
				}
				seenPaths[vItem.URI] = true
				if vItem.SourceURL != "" && vItem.Status == workbench.VirtualStatusOK {
					hasExternalAttribution = true
				}
				tok := vItem.TokenCount
				if tok <= 0 && vItem.Content != "" {
					tok = cognition.EstimateTextTokens(vItem.Content)
				}
				items = append(items, cognition.WorkbenchItem{
					Path:       vItem.URI,
					Content:    vItem.Content,
					TokenCount: tok,
				})
				continue
			}
		}

		// 3. Unclaimed external web URL (Gemini URLContext)
		remainingWebSources = append(remainingWebSources, src)
	}

	return items, remainingWebSources, hasExternalAttribution, nil
}

func (r *SourceResolver) resolveBuiltInFS(
	ctx context.Context,
	rootID string,
	relPath string,
	fallbackTitle string,
) (cognition.WorkbenchItem, error) {
	normRoot := NormalizeSourceRootID(rootID)
	effectiveActiveRoot := DefaultSourceRootID
	if r != nil && strings.TrimSpace(r.activeRootID) != "" {
		effectiveActiveRoot = NormalizeSourceRootID(r.activeRootID)
	}

	cleanBundlePath := relPath
	if normRoot != effectiveActiveRoot {
		cleanBundlePath = normRoot + "/" + relPath
	}

	if r == nil || r.manager == nil || strings.TrimSpace(r.spaceID) == "" {
		stub := formatMissingWorkbenchFileStub(cleanBundlePath, fallbackTitle, fmt.Errorf("workspace manager unavailable"))
		return cognition.WorkbenchItem{
			Path:       cleanBundlePath,
			Content:    stub,
			TokenCount: cognition.EstimateTextTokens(stub),
		}, nil
	}

	rootSvc := r.manager.GetServiceForRoot(r.spaceID, normRoot)
	if rootSvc == nil {
		stub := formatMissingWorkbenchFileStub(cleanBundlePath, fallbackTitle, fmt.Errorf("workbench root %q not found", normRoot))
		return cognition.WorkbenchItem{
			Path:       cleanBundlePath,
			Content:    stub,
			TokenCount: cognition.EstimateTextTokens(stub),
		}, nil
	}

	raw, err := rootSvc.WorkspaceFS(r.spaceID).ReadFile(ctx, relPath)
	if err != nil {
		if ctx != nil && ctx.Err() != nil {
			return cognition.WorkbenchItem{}, ctx.Err()
		}
		r.manager.NotifyWorkbenchCheck(ctx, r.spaceID)
		stub := formatMissingWorkbenchFileStub(cleanBundlePath, fallbackTitle, err)
		return cognition.WorkbenchItem{
			Path:       cleanBundlePath,
			Content:    stub,
			TokenCount: cognition.EstimateTextTokens(stub),
		}, nil
	}

	content := string(raw)
	scopedIndexTarget := path.Join(normRoot, relPath)
	if related := r.manager.RelatedWorkbenchFiles(ctx, r.spaceID, scopedIndexTarget, 6); len(related) > 0 {
		content = appendRelatedWorkbenchFooter(content, effectiveActiveRoot, related)
	}

	return cognition.WorkbenchItem{
		Path:       cleanBundlePath,
		Content:    content,
		TokenCount: cognition.EstimateTextTokens(content),
	}, nil
}

func appendRelatedWorkbenchFooter(content string, activeRoot string, related []fileindex.RelatedFile) string {
	var b strings.Builder
	b.WriteString(strings.TrimRight(content, "\n"))
	b.WriteString("\n\n---\n")
	b.WriteString("<!-- ThinkSpace Local Reference Graph -->\n")
	b.WriteString("**Related in Workbench** *(already available locally via `read_file` or `!f` if deeper detail is needed)*:\n")
	rootPrefix := activeRoot + "/"
	for _, rel := range related {
		displayPath := strings.TrimPrefix(rel.Path, rootPrefix)
		headingHint := ""
		if len(rel.Headings) > 0 {
			maxH := min(len(rel.Headings), 4)
			headingHint = " — sections: " + strings.Join(rel.Headings[:maxH], ", ")
		}
		fmt.Fprintf(&b, "- `%s` (%s, ~%d tokens, %s)%s\n",
			displayPath, rel.Title, rel.Tokens, rel.Relation, headingHint)
	}
	return b.String()
}

func formatMissingWorkbenchFileStub(relPath string, title string, cause error) string {
	errMsg := "file not found"
	if cause != nil {
		errMsg = strings.TrimSpace(cause.Error())
	}
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "path: %s\n", relPath)
	if strings.TrimSpace(title) != "" {
		fmt.Fprintf(&b, "title: %q\n", strings.TrimSpace(title))
	}
	b.WriteString("status: NOT_FOUND\n")
	fmt.Fprintf(&b, "error: %q\n", errMsg)
	b.WriteString("---\n\n")
	b.WriteString("[Workbench Notice: This attached workbench file was not found at HEAD (it may have been renamed, moved, or deleted, and the workbench file index has been refreshed). Check the Mapbook directory tree or `inspect_workspace` for its current path rather than guessing its contents.]\n")
	return b.String()
}