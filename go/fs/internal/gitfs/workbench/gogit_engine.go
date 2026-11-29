package workbench

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/tinywideclouds.com/thinkspace/internal/gitfs"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// GoGitEngine implements thinkspace.WorkbenchVersioner using the pure Go go-git library.
type GoGitEngine struct {
	mu             sync.Mutex
	workbenchRoot  string
	sharedCodebase bool
}

func NewGoGitEngine(workbenchRoot string, sharedCodebase bool) *GoGitEngine {
	return &GoGitEngine{
		workbenchRoot:  workbenchRoot,
		sharedCodebase: sharedCodebase,
	}
}

func (c *GoGitEngine) Head(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	repository, err := git.PlainOpen(c.workbenchRoot)
	if err != nil {
		if errors.Is(err, git.ErrRepositoryNotExists) {
			return "", nil
		}
		return "", fmt.Errorf("opening repository: %w", err)
	}

	headRef, err := repository.Head()
	if err != nil {
		if errors.Is(err, plumbing.ErrReferenceNotFound) {
			return "", nil
		}
		return "", fmt.Errorf("resolving HEAD: %w", err)
	}
	return headRef.Hash().String(), nil
}

func (c *GoGitEngine) InitWorkbench(ctx context.Context, baseBranch string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	if err := gitfs.ValidateRefSegment(baseBranch); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	targetBranch := plumbing.NewBranchReferenceName(baseBranch)

	repository, err := git.PlainInit(c.workbenchRoot, false)
	if err != nil && !errors.Is(err, git.ErrRepositoryAlreadyExists) {
		return fmt.Errorf("initializing native git repository: %w", err)
	}

	if err == nil {
		headReference := plumbing.NewSymbolicReference(plumbing.HEAD, targetBranch)
		if err := repository.Storer.SetReference(headReference); err != nil {
			return fmt.Errorf("setting %s branch reference: %w", baseBranch, err)
		}

		worktree, err := repository.Worktree()
		if err != nil {
			return fmt.Errorf("getting worktree for initial commit: %w", err)
		}

		_, err = worktree.Commit("chore: initialize workbench", &git.CommitOptions{
			Author:            gitfs.DefaultSignature("Workbench Engine", "engine@local.thinkspace"),
			AllowEmptyCommits: true,
		})
		if err != nil {
			return fmt.Errorf("creating initial commit: %w", err)
		}
		return nil
	}

	repository, err = git.PlainOpen(c.workbenchRoot)
	if err != nil {
		return fmt.Errorf("opening repository: %w", err)
	}

	headReference, err := repository.Head()
	if err != nil {
		return fmt.Errorf("resolving HEAD: %w", err)
	}

	if headReference.Name() == targetBranch {
		return nil
	}

	worktree, err := repository.Worktree()
	if err != nil {
		return fmt.Errorf("getting worktree: %w", err)
	}

	err = worktree.Checkout(&git.CheckoutOptions{
		Hash:   headReference.Hash(),
		Branch: targetBranch,
		Create: true,
		Keep:   true,
	})
	if err != nil {
		if checkoutErr := worktree.Checkout(&git.CheckoutOptions{
			Branch: targetBranch,
			Keep:   true,
		}); checkoutErr != nil {
			return fmt.Errorf("checking out workbench branch %s: %w", baseBranch, checkoutErr)
		}
	}

	return nil
}

func (c *GoGitEngine) Snapshot(ctx context.Context, baseBranch string, message string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	if err := gitfs.ValidateRefSegment(baseBranch); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	repository, err := git.PlainOpen(c.workbenchRoot)
	if err != nil {
		return "", fmt.Errorf("opening repository: %w", err)
	}

	worktree, err := repository.Worktree()
	if err != nil {
		return "", fmt.Errorf("getting worktree: %w", err)
	}

	if err := worktree.AddWithOptions(&git.AddOptions{All: true}); err != nil {
		return "", fmt.Errorf("staging all files: %w", err)
	}

	commitHash, err := worktree.Commit(message, &git.CommitOptions{
		Author:            gitfs.DefaultSignature("Workbench Engine", "engine@local.thinkspace"),
		AllowEmptyCommits: true,
	})
	if err != nil {
		return "", fmt.Errorf("committing checkpoint: %w", err)
	}

	return commitHash.String(), nil
}

func (c *GoGitEngine) SpawnCandidateSandbox(ctx context.Context, baseBranch string, candidateID string) (workbench.CandidateSandbox, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	if err := gitfs.ValidateRefSegment(baseBranch); err != nil {
		return nil, err
	}
	if err := gitfs.ValidateRefSegment(candidateID); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	sandboxDirectory, err := os.MkdirTemp("", fmt.Sprintf("sandbox-%s-*", candidateID))
	if err != nil {
		return nil, fmt.Errorf("creating temp sandbox directory: %w", err)
	}

	cleanupOnErr := func() {
		_ = os.RemoveAll(sandboxDirectory)
	}

	repository, err := git.PlainCloneContext(ctx, sandboxDirectory, false, &git.CloneOptions{
		URL: c.workbenchRoot,
	})
	if err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("cloning repository to sandbox: %w", err)
	}

	worktree, err := repository.Worktree()
	if err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("getting sandbox worktree: %w", err)
	}

	targetBranch := plumbing.NewBranchReferenceName(baseBranch)
	if err := worktree.Checkout(&git.CheckoutOptions{
		Branch: targetBranch,
	}); err != nil {
		// Non-HEAD branches in the origin repo are cloned under refs/remotes/origin/<baseBranch>
		remoteRefName := plumbing.NewRemoteReferenceName("origin", baseBranch)
		remoteRef, remoteErr := repository.Reference(remoteRefName, true)
		if remoteErr != nil {
			cleanupOnErr()
			return nil, fmt.Errorf("checking out base branch %s in sandbox: %w", baseBranch, err)
		}
		if createErr := worktree.Checkout(&git.CheckoutOptions{
			Hash:   remoteRef.Hash(),
			Branch: targetBranch,
			Create: true,
		}); createErr != nil {
			cleanupOnErr()
			return nil, fmt.Errorf("checking out remote base branch %s in sandbox: %w", baseBranch, createErr)
		}
	}

	headReference, err := repository.Head()
	if err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("resolving sandbox HEAD: %w", err)
	}

	candidateBranch := plumbing.NewBranchReferenceName(fmt.Sprintf("candidate/%s", candidateID))
	if err := worktree.Checkout(&git.CheckoutOptions{
		Hash:   headReference.Hash(),
		Branch: candidateBranch,
		Create: true,
	}); err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("creating sandbox candidate branch: %w", err)
	}

	return &goGitSandbox{
		repoMu:           &c.mu,
		workbenchRoot:    c.workbenchRoot,
		sandboxDirectory: sandboxDirectory,
		scopedDirectory:  filepath.Join(sandboxDirectory, baseBranch),
		baseBranch:       baseBranch,
		baseHash:         headReference.Hash(),
		candidateID:      candidateID,
		sharedCodebase:   c.sharedCodebase,
	}, nil
}

func (c *GoGitEngine) PreviewCandidate(ctx context.Context, baseBranch string, candidateID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	if err := gitfs.ValidateRefSegment(baseBranch); err != nil {
		return err
	}
	if err := gitfs.ValidateRefSegment(candidateID); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	repository, err := git.PlainOpen(c.workbenchRoot)
	if err != nil {
		return fmt.Errorf("opening repository: %w", err)
	}
	worktree, err := repository.Worktree()
	if err != nil {
		return fmt.Errorf("getting worktree: %w", err)
	}

	candidateBranch := plumbing.NewBranchReferenceName(fmt.Sprintf("candidate/%s", candidateID))
	return worktree.Checkout(&git.CheckoutOptions{
		Branch: candidateBranch,
		Force:  true,
	})
}

func (c *GoGitEngine) ReadCandidateDiff(ctx context.Context, baseBranch string, candidateID string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	if err := gitfs.ValidateRefSegment(baseBranch); err != nil {
		return "", err
	}
	if err := gitfs.ValidateRefSegment(candidateID); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	repository, err := git.PlainOpen(c.workbenchRoot)
	if err != nil {
		return "", fmt.Errorf("opening repository: %w", err)
	}

	targetBranch := plumbing.NewBranchReferenceName(baseBranch)
	candidateBranch := plumbing.NewBranchReferenceName(fmt.Sprintf("candidate/%s", candidateID))

	candidateReference, err := repository.Reference(candidateBranch, true)
	if err == nil {
		baseReference, baseErr := repository.Reference(targetBranch, true)
		if baseErr != nil {
			return "", fmt.Errorf("resolving base branch %s: %w", baseBranch, baseErr)
		}

		baseCommit, commitErr := repository.CommitObject(baseReference.Hash())
		if commitErr != nil {
			return "", fmt.Errorf("getting base commit: %w", commitErr)
		}

		candidateCommit, candCommitErr := repository.CommitObject(candidateReference.Hash())
		if candCommitErr != nil {
			return "", fmt.Errorf("getting candidate commit: %w", candCommitErr)
		}

		baseTree, treeErr := baseCommit.Tree()
		if treeErr != nil {
			return "", fmt.Errorf("getting base tree: %w", treeErr)
		}

		candidateTree, candTreeErr := candidateCommit.Tree()
		if candTreeErr != nil {
			return "", fmt.Errorf("getting candidate tree: %w", candTreeErr)
		}

		patch, patchErr := baseTree.Patch(candidateTree)
		if patchErr != nil {
			return "", fmt.Errorf("generating patch: %w", patchErr)
		}

		return patch.String(), nil
	} else if !errors.Is(err, plumbing.ErrReferenceNotFound) {
		return "", fmt.Errorf("looking up candidate branch %s: %w", candidateBranch, err)
	}

	tagRefName := plumbing.ReferenceName(fmt.Sprintf("refs/tags/proposal-%s", candidateID))
	tagReference, err := repository.Reference(tagRefName, true)
	if err != nil {
		return "", fmt.Errorf("candidate %s not found as active branch or proposal tag: %w", candidateID, err)
	}

	commitHash := tagReference.Hash()
	if tagObj, tagErr := repository.TagObject(commitHash); tagErr == nil {
		commitHash = tagObj.Target
	}

	candidateCommit, err := repository.CommitObject(commitHash)
	if err != nil {
		return "", fmt.Errorf("getting tagged candidate commit: %w", err)
	}

	candidateTree, err := candidateCommit.Tree()
	if err != nil {
		return "", fmt.Errorf("getting candidate tree: %w", err)
	}

	parentTree := &object.Tree{}
	if candidateCommit.NumParents() > 0 {
		parentCommit, parentErr := candidateCommit.Parent(0)
		if parentErr != nil {
			return "", fmt.Errorf("getting parent commit for tagged candidate: %w", parentErr)
		}
		parentTree, err = parentCommit.Tree()
		if err != nil {
			return "", fmt.Errorf("getting parent tree: %w", err)
		}
	}

	patch, err := parentTree.Patch(candidateTree)
	if err != nil {
		return "", fmt.Errorf("generating patch from proposal tag: %w", err)
	}

	return patch.String(), nil
}

func (c *GoGitEngine) createAnnotatedTag(repository *git.Repository, targetHash plumbing.Hash, candidateID string, reason string) error {
	tagName := fmt.Sprintf("proposal-%s", candidateID)

	tagObj := &object.Tag{
		Name:       tagName,
		Message:    reason,
		TargetType: plumbing.CommitObject,
		Target:     targetHash,
		Tagger:     *gitfs.DefaultSignature("Workbench Engine", "engine@local.thinkspace"),
	}

	obj := repository.Storer.NewEncodedObject()
	if err := tagObj.Encode(obj); err != nil {
		return err
	}

	tagHash, err := repository.Storer.SetEncodedObject(obj)
	if err != nil {
		return err
	}

	referenceName := plumbing.ReferenceName(fmt.Sprintf("refs/tags/%s", tagName))
	reference := plumbing.NewHashReference(referenceName, tagHash)

	return repository.Storer.SetReference(reference)
}

func (c *GoGitEngine) Accept(ctx context.Context, baseBranch string, candidateID string, reason string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	if err := gitfs.ValidateRefSegment(baseBranch); err != nil {
		return err
	}
	if err := gitfs.ValidateRefSegment(candidateID); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	repository, err := git.PlainOpen(c.workbenchRoot)
	if err != nil {
		return fmt.Errorf("opening repository: %w", err)
	}
	worktree, err := repository.Worktree()
	if err != nil {
		return fmt.Errorf("getting worktree: %w", err)
	}

	targetBranch := plumbing.NewBranchReferenceName(baseBranch)
	candidateBranch := plumbing.NewBranchReferenceName(fmt.Sprintf("candidate/%s", candidateID))

	candidateReference, err := repository.Reference(candidateBranch, true)
	if err != nil {
		return fmt.Errorf("resolving candidate branch: %w", err)
	}

	fastForwardReference := plumbing.NewHashReference(targetBranch, candidateReference.Hash())
	if err := repository.Storer.SetReference(fastForwardReference); err != nil {
		return fmt.Errorf("fast-forwarding branch reference: %w", err)
	}

	if err := c.createAnnotatedTag(repository, candidateReference.Hash(), candidateID, fmt.Sprintf("ACCEPTED: %s", reason)); err != nil {
		return fmt.Errorf("creating accepted tag: %w", err)
	}

	headReference := plumbing.NewSymbolicReference(plumbing.HEAD, targetBranch)
	if err := repository.Storer.SetReference(headReference); err != nil {
		return fmt.Errorf("updating HEAD reference: %w", err)
	}

	if err := worktree.Checkout(&git.CheckoutOptions{
		Branch: targetBranch,
		Force:  true,
	}); err != nil {
		return fmt.Errorf("syncing worktree after fast-forward: %w", err)
	}

	if err := repository.Storer.RemoveReference(candidateBranch); err != nil {
		return fmt.Errorf("removing accepted candidate branch reference: %w", err)
	}
	return nil
}

func (c *GoGitEngine) Reject(ctx context.Context, baseBranch string, candidateID string, reason string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	if err := gitfs.ValidateRefSegment(baseBranch); err != nil {
		return err
	}
	if err := gitfs.ValidateRefSegment(candidateID); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	repository, err := git.PlainOpen(c.workbenchRoot)
	if err != nil {
		return fmt.Errorf("opening repository: %w", err)
	}
	worktree, err := repository.Worktree()
	if err != nil {
		return fmt.Errorf("getting worktree: %w", err)
	}

	targetBranch := plumbing.NewBranchReferenceName(baseBranch)

	if err := worktree.Checkout(&git.CheckoutOptions{
		Branch: targetBranch,
		Force:  true,
	}); err != nil {
		return fmt.Errorf("returning to base branch %s: %w", baseBranch, err)
	}

	candidateBranch := plumbing.NewBranchReferenceName(fmt.Sprintf("candidate/%s", candidateID))
	candidateReference, err := repository.Reference(candidateBranch, true)
	if err != nil {
		if errors.Is(err, plumbing.ErrReferenceNotFound) {
			return nil
		}
		return fmt.Errorf("resolving candidate branch %s for rejection: %w", candidateBranch, err)
	}

	if err := c.createAnnotatedTag(repository, candidateReference.Hash(), candidateID, fmt.Sprintf("REJECTED: %s", reason)); err != nil {
		return fmt.Errorf("creating rejected tag: %w", err)
	}
	if err := repository.Storer.RemoveReference(candidateBranch); err != nil {
		return fmt.Errorf("removing candidate branch reference: %w", err)
	}

	return nil
}

type goGitSandbox struct {
	repoMu           *sync.Mutex
	workbenchRoot    string
	sandboxDirectory string
	scopedDirectory  string
	baseBranch       string
	baseHash         plumbing.Hash
	candidateID      string
	sharedCodebase   bool
}

func (s *goGitSandbox) resolveSafePath(targetPath string) (string, error) {
	if targetPath == "" {
		return "", fmt.Errorf("target path cannot be empty")
	}

	baseDir := s.scopedDirectory
	if s.sharedCodebase {
		baseDir = s.sandboxDirectory
	}

	cleaned := filepath.Clean(targetPath)
	if filepath.IsAbs(cleaned) || strings.HasPrefix(filepath.ToSlash(cleaned), "/") {
		return "", fmt.Errorf("absolute path %q is not allowed in sandbox", targetPath)
	}

	slashPath := filepath.ToSlash(cleaned)
	if slashPath == s.baseBranch {
		slashPath = "."
	} else if strings.HasPrefix(slashPath, s.baseBranch+"/") {
		slashPath = strings.TrimPrefix(slashPath, s.baseBranch+"/")
	}

	fullPath := filepath.Join(baseDir, filepath.FromSlash(slashPath))
	rel, err := filepath.Rel(baseDir, fullPath)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes sandbox root", targetPath)
	}

	return fullPath, nil
}

func (s *goGitSandbox) ResolvePath(path string) string {
	fullPath, err := s.resolveSafePath(path)
	if err != nil {
		return ""
	}
	return fullPath
}

func (s *goGitSandbox) WriteFile(ctx context.Context, path string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.HasSuffix(path, "/") || strings.HasSuffix(path, string(filepath.Separator)) {
		return fmt.Errorf("target path %q appears to be a directory, cannot write file", path)
	}
	fullPath, err := s.resolveSafePath(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
		return err
	}
	return os.WriteFile(fullPath, data, 0644)
}

func (s *goGitSandbox) ReadFile(ctx context.Context, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fullPath, err := s.resolveSafePath(path)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(fullPath)
}

func (s *goGitSandbox) ExecuteCommand(ctx context.Context, command string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, command, args...)
	if s.sharedCodebase {
		cmd.Dir = s.sandboxDirectory
	} else {
		cmd.Dir = s.scopedDirectory
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("exec %s failed: %w - %s", command, err, stderr.String())
	}
	return strings.TrimSpace(stdout.String()), nil
}

// ApplyDraft commits the sandbox worktree directly atop baseHash so multi-attempt retries
// produce a single squashed commit whose parent is always the fork point on baseBranch.
func (s *goGitSandbox) ApplyDraft(ctx context.Context, message string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	repository, err := git.PlainOpen(s.sandboxDirectory)
	if err != nil {
		return fmt.Errorf("opening sandbox repository: %w", err)
	}

	worktree, err := repository.Worktree()
	if err != nil {
		return fmt.Errorf("getting sandbox worktree: %w", err)
	}

	if err := worktree.AddWithOptions(&git.AddOptions{All: true}); err != nil {
		return fmt.Errorf("staging files in sandbox: %w", err)
	}

	opts := &git.CommitOptions{
		Author:            gitfs.DefaultSignature("Agent Workbench", "agent@local.thinkspace"),
		AllowEmptyCommits: true,
	}
	if !s.baseHash.IsZero() {
		opts.Parents = []plumbing.Hash{s.baseHash}
	}

	_, err = worktree.Commit(message, opts)
	if err != nil {
		return fmt.Errorf("committing sandbox changes: %w", err)
	}

	return nil
}

func (s *goGitSandbox) DeliverForReview(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.repoMu != nil {
		s.repoMu.Lock()
		defer s.repoMu.Unlock()
	}

	repository, err := git.PlainOpen(s.sandboxDirectory)
	if err != nil {
		return fmt.Errorf("opening sandbox repository: %w", err)
	}

	referenceName := fmt.Sprintf("refs/heads/candidate/%s", s.candidateID)

	err = repository.Push(&git.PushOptions{
		RemoteName: "origin",
		RefSpecs: []config.RefSpec{
			config.RefSpec(fmt.Sprintf("+%s:%s", referenceName, referenceName)),
		},
	})
	if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
		return fmt.Errorf("pushing sandbox to main directory: %w", err)
	}

	return nil
}

func (s *goGitSandbox) TearDown(ctx context.Context) error {
	return os.RemoveAll(s.sandboxDirectory)
}
