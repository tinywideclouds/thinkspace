package workbench

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/tinywideclouds.com/thinkspace/internal/gitfs"
	wb "github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// GoGitInspector implements workbench.Inspector using go-git against any Git repository
// on disk—whether managed by GoGitEngine, GoExecEngine, or CompositeVersioner.
type GoGitInspector struct {
	workbenchRoot string
}

func NewGoGitInspector(workbenchRoot string) *GoGitInspector {
	return &GoGitInspector{workbenchRoot: workbenchRoot}
}

func (g *GoGitInspector) discoverRepos() (singleRepo string, mountedRepos map[string]string, err error) {
	if _, statErr := os.Stat(filepath.Join(g.workbenchRoot, ".git")); statErr == nil {
		return g.workbenchRoot, nil, nil
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return "", nil, statErr
	}

	entries, readErr := os.ReadDir(g.workbenchRoot)
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			return "", nil, nil
		}
		return "", nil, readErr
	}

	mounted := make(map[string]string)
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		candidateDir := filepath.Join(g.workbenchRoot, entry.Name())
		if _, statErr := os.Stat(filepath.Join(candidateDir, ".git")); statErr == nil {
			mounted[entry.Name()] = candidateDir
		}
	}
	return "", mounted, nil
}

func (g *GoGitInspector) InspectWorkbench(ctx context.Context, baseBranch string) (wb.Status, error) {
	if err := ctx.Err(); err != nil {
		return wb.Status{}, err
	}
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)

	singleDir, mountedRepos, err := g.discoverRepos()
	if err != nil {
		return wb.Status{}, fmt.Errorf("discovering workbench repositories: %w", err)
	}

	if singleDir != "" {
		return inspectSingleRepo(singleDir, baseBranch)
	}

	merged := wb.Status{
		BaseBranch:       baseBranch,
		CurrentRef:       baseBranch,
		Branches:         []string{},
		ActiveCandidates: []string{},
		Proposals:        []wb.ProposalRecord{},
	}
	if len(mountedRepos) == 0 {
		return merged, nil
	}

	branchSet := make(map[string]bool)
	candSet := make(map[string]bool)
	propByID := make(map[string]wb.ProposalRecord)

	names := make([]string, 0, len(mountedRepos))
	for name := range mountedRepos {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		sub, subErr := inspectSingleRepo(mountedRepos[name], baseBranch)
		if subErr != nil {
			return wb.Status{}, fmt.Errorf("inspecting mounted repo %s: %w", name, subErr)
		}
		if sub.IsPreview {
			merged.IsPreview = true
			merged.PreviewCandidateID = sub.PreviewCandidateID
			merged.CurrentRef = sub.CurrentRef
		}
		for _, b := range sub.Branches {
			branchSet[b] = true
		}
		for _, cand := range sub.ActiveCandidates {
			candSet[cand] = true
		}
		for _, p := range sub.Proposals {
			if existing, exists := propByID[p.CandidateID]; !exists || existing.Status == "in_flight" {
				propByID[p.CandidateID] = p
			}
		}
	}

	for b := range branchSet {
		merged.Branches = append(merged.Branches, b)
	}
	for cand := range candSet {
		merged.ActiveCandidates = append(merged.ActiveCandidates, cand)
	}
	for _, p := range propByID {
		merged.Proposals = append(merged.Proposals, p)
	}

	sort.Strings(merged.Branches)
	sort.Sort(sort.Reverse(sort.StringSlice(merged.ActiveCandidates)))
	sort.Slice(merged.Proposals, func(i, j int) bool {
		return merged.Proposals[i].CandidateID > merged.Proposals[j].CandidateID
	})

	return merged, nil
}

func (g *GoGitInspector) ReadFileAtRef(ctx context.Context, baseBranch string, ref string, filePath string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	slashPath, err := wb.SanitizeRelativePath(filePath)
	if err != nil {
		return nil, err
	}

	singleDir, mountedRepos, err := g.discoverRepos()
	if err != nil {
		return nil, fmt.Errorf("discovering workbench repositories: %w", err)
	}

	if singleDir != "" {
		return readRepoFileAtRef(singleDir, ref, slashPath)
	}

	parts := strings.SplitN(slashPath, "/", 2)
	if len(parts) < 2 {
		return nil, fmt.Errorf("path %q must reference a file inside a mounted repository", filePath)
	}
	repoName, relPath := parts[0], parts[1]
	repoDir, exists := mountedRepos[repoName]
	if !exists {
		return nil, fmt.Errorf("mounted repository %q not found", repoName)
	}

	data, readErr := readRepoFileAtRef(repoDir, ref, relPath)
	if readErr != nil && ref != baseBranch {
		baseRef, isFirstParent := splitFirstParentSuffix(ref)
		if !isFirstParent || !repoHasRef(repoDir, baseRef) {
			// Fall back to baseBranch when a candidate/proposal only modified a sibling repository.
			return readRepoFileAtRef(repoDir, baseBranch, relPath)
		}
	}
	return data, readErr
}

func (g *GoGitInspector) ListTreeAtRef(ctx context.Context, baseBranch string, ref string) ([]wb.TreeEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)

	singleDir, mountedRepos, err := g.discoverRepos()
	if err != nil {
		return nil, fmt.Errorf("discovering workbench repositories: %w", err)
	}

	if singleDir != "" {
		return listRepoTreeAtRef(ctx, singleDir, ref)
	}

	names := make([]string, 0, len(mountedRepos))
	for name := range mountedRepos {
		names = append(names, name)
	}
	sort.Strings(names)

	var combined []wb.TreeEntry
	for _, name := range names {
		combined = append(combined, wb.TreeEntry{
			Path:  name,
			Name:  name,
			IsDir: true,
		})

		subEntries, listErr := listRepoTreeAtRef(ctx, mountedRepos[name], ref)
		if listErr != nil && ref != baseBranch {
			subEntries, listErr = listRepoTreeAtRef(ctx, mountedRepos[name], baseBranch)
		}
		if listErr != nil {
			return nil, fmt.Errorf("listing tree for repo %s at ref %q: %w", name, ref, listErr)
		}
		for _, entry := range subEntries {
			entry.Path = name + "/" + entry.Path
			combined = append(combined, entry)
		}
	}

	sort.Slice(combined, func(i, j int) bool {
		return combined[i].Path < combined[j].Path
	})
	return combined, nil
}

func inspectSingleRepo(repoDir string, baseBranch string) (wb.Status, error) {
	status := wb.Status{
		BaseBranch:       baseBranch,
		CurrentRef:       baseBranch,
		Branches:         []string{},
		ActiveCandidates: []string{},
		Proposals:        []wb.ProposalRecord{},
	}

	repository, err := git.PlainOpen(repoDir)
	if err != nil {
		if errors.Is(err, git.ErrRepositoryNotExists) {
			return status, nil
		}
		return wb.Status{}, fmt.Errorf("opening repository: %w", err)
	}

	if headRef, headErr := repository.Head(); headErr == nil {
		short := headRef.Name().Short()
		status.CurrentRef = short
		if strings.HasPrefix(short, "candidate/") {
			status.IsPreview = true
			status.PreviewCandidateID = strings.TrimPrefix(short, "candidate/")
		}
	}

	if branchIter, brErr := repository.Branches(); brErr == nil {
		_ = branchIter.ForEach(func(ref *plumbing.Reference) error {
			short := ref.Name().Short()
			if strings.HasPrefix(short, "candidate/") {
				candID := strings.TrimPrefix(short, "candidate/")
				status.ActiveCandidates = append(status.ActiveCandidates, candID)
				status.Proposals = append(status.Proposals, wb.ProposalRecord{
					CandidateID: candID,
					Status:      "in_flight",
					CommitSHA:   ref.Hash().String(),
				})
			} else {
				status.Branches = append(status.Branches, short)
			}
			return nil
		})
	}

	if tagIter, tagErr := repository.Tags(); tagErr == nil {
		_ = tagIter.ForEach(func(ref *plumbing.Reference) error {
			short := ref.Name().Short()
			if !strings.HasPrefix(short, "proposal-") {
				return nil
			}
			candID := strings.TrimPrefix(short, "proposal-")
			rec := wb.ProposalRecord{
				CandidateID: candID,
				Status:      "archived",
				CommitSHA:   ref.Hash().String(),
			}
			if tagObj, objErr := repository.TagObject(ref.Hash()); objErr == nil {
				rec.CommitSHA = tagObj.Target.String()
				rec.Status, rec.Message = parseProposalTagMessage(tagObj.Message)
			}
			status.Proposals = append(status.Proposals, rec)
			return nil
		})
	}

	sort.Strings(status.Branches)
	sort.Sort(sort.Reverse(sort.StringSlice(status.ActiveCandidates)))
	sort.Slice(status.Proposals, func(i, j int) bool {
		return status.Proposals[i].CandidateID > status.Proposals[j].CandidateID
	})

	return status, nil
}

func splitFirstParentSuffix(raw string) (baseRef string, firstParent bool) {
	trimmed := strings.TrimSpace(raw)
	for _, suffix := range []string{"~1", "^1", "^", "~"} {
		if strings.HasSuffix(trimmed, suffix) {
			return strings.TrimSuffix(trimmed, suffix), true
		}
	}
	return trimmed, false
}

func repoHasRef(repoDir string, ref string) bool {
	repository, err := git.PlainOpen(repoDir)
	if err != nil {
		return false
	}
	_, err = resolveRepoCommit(repository, ref)
	return err == nil
}

func resolveRepoCommit(repository *git.Repository, ref string) (*object.Commit, error) {
	baseRef, wantFirstParent := splitFirstParentSuffix(ref)
	if baseRef == "" {
		return nil, fmt.Errorf("ref cannot be empty")
	}

	var candidates []plumbing.ReferenceName
	if strings.HasPrefix(baseRef, "candidate/") {
		candID := strings.TrimPrefix(baseRef, "candidate/")
		candidates = append(candidates,
			plumbing.NewBranchReferenceName("candidate/"+candID),
			plumbing.ReferenceName("refs/tags/proposal-"+candID),
		)
	} else {
		candidates = append(candidates,
			plumbing.NewBranchReferenceName(baseRef),
			plumbing.NewBranchReferenceName("candidate/"+baseRef),
			plumbing.ReferenceName("refs/tags/"+baseRef),
			plumbing.ReferenceName("refs/tags/proposal-"+baseRef),
		)
	}

	var resolvedHash plumbing.Hash
	for _, refName := range candidates {
		if r, err := repository.Reference(refName, true); err == nil {
			resolvedHash = r.Hash()
			break
		}
	}

	if resolvedHash.IsZero() {
		revHash, err := repository.ResolveRevision(plumbing.Revision(baseRef))
		if err != nil {
			return nil, fmt.Errorf("ref %q not found: %w", ref, err)
		}
		resolvedHash = *revHash
	}

	if tagObj, err := repository.TagObject(resolvedHash); err == nil {
		resolvedHash = tagObj.Target
	}

	commit, err := repository.CommitObject(resolvedHash)
	if err != nil {
		return nil, err
	}

	if wantFirstParent {
		if commit.NumParents() == 0 {
			return nil, fmt.Errorf("commit for ref %q has no parent commit", baseRef)
		}
		return commit.Parent(0)
	}

	return commit, nil
}

func readRepoFileAtRef(repoDir string, ref string, slashPath string) ([]byte, error) {
	repository, err := git.PlainOpen(repoDir)
	if err != nil {
		return nil, fmt.Errorf("opening repository: %w", err)
	}

	commit, err := resolveRepoCommit(repository, ref)
	if err != nil {
		return nil, err
	}
	tree, err := commit.Tree()
	if err != nil {
		return nil, fmt.Errorf("getting tree for ref %q: %w", ref, err)
	}
	f, err := tree.File(slashPath)
	if err != nil {
		return nil, fmt.Errorf("file %q not found at ref %q: %w", slashPath, ref, err)
	}
	reader, err := f.Reader()
	if err != nil {
		return nil, fmt.Errorf("opening file %q at ref %q: %w", slashPath, ref, err)
	}
	defer func() { _ = reader.Close() }()

	return io.ReadAll(reader)
}

func listRepoTreeAtRef(ctx context.Context, repoDir string, ref string) ([]wb.TreeEntry, error) {
	repository, err := git.PlainOpen(repoDir)
	if err != nil {
		return nil, fmt.Errorf("opening repository: %w", err)
	}

	commit, err := resolveRepoCommit(repository, ref)
	if err != nil {
		return nil, err
	}
	tree, err := commit.Tree()
	if err != nil {
		return nil, fmt.Errorf("getting tree for ref %q: %w", ref, err)
	}

	var files []wb.TreeEntry
	err = tree.Files().ForEach(func(f *object.File) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		slash := filepath.ToSlash(f.Name)
		files = append(files, wb.TreeEntry{
			Path:      slash,
			Name:      path.Base(slash),
			IsDir:     false,
			SizeBytes: f.Size,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	dirSet := make(map[string]bool)
	for _, f := range files {
		dir := path.Dir(f.Path)
		for dir != "." && dir != "/" && dir != "" {
			dirSet[dir] = true
			dir = path.Dir(dir)
		}
	}

	out := make([]wb.TreeEntry, 0, len(files)+len(dirSet))
	for dir := range dirSet {
		out = append(out, wb.TreeEntry{
			Path:  dir,
			Name:  path.Base(dir),
			IsDir: true,
		})
	}
	out = append(out, files...)

	sort.Slice(out, func(i, j int) bool {
		return out[i].Path < out[j].Path
	})
	return out, nil
}

func parseProposalTagMessage(raw string) (status string, msg string) {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "ACCEPTED:") {
		return "accepted", strings.TrimSpace(strings.TrimPrefix(trimmed, "ACCEPTED:"))
	}
	if strings.HasPrefix(trimmed, "REJECTED:") {
		return "rejected", strings.TrimSpace(strings.TrimPrefix(trimmed, "REJECTED:"))
	}
	return "archived", trimmed
}
