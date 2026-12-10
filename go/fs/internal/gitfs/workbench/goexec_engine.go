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

	"github.com/tinywideclouds.com/thinkspace/internal/gitfs"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// GoExecEngine implements workbench.Versioner using the native Git CLI.
type GoExecEngine struct {
	mu             sync.Mutex
	workbenchRoot  string
	sandboxRoot    string
	sharedCodebase bool
}

func NewGoExecEngine(workbenchRoot string, sharedCodebase bool) *GoExecEngine {
	return &GoExecEngine{
		workbenchRoot:  workbenchRoot,
		sharedCodebase: sharedCodebase,
	}
}

// SetSandboxRoot configures a deterministic parent directory (such as a shared Docker volume path)
// where candidate sandboxes are materialized as <sandboxRoot>/<candidateID>.
func (c *GoExecEngine) SetSandboxRoot(dir string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sandboxRoot = strings.TrimSpace(dir)
}

func (c *GoExecEngine) allocateSandboxDirLocked(candidateID string) (string, error) {
	if c.sandboxRoot == "" {
		return os.MkdirTemp("", fmt.Sprintf("sandbox-%s-*", candidateID))
	}
	if err := os.MkdirAll(c.sandboxRoot, 0755); err != nil {
		return "", fmt.Errorf("creating sandbox root %s: %w", c.sandboxRoot, err)
	}
	dir := filepath.Join(c.sandboxRoot, candidateID)
	if err := os.RemoveAll(dir); err != nil {
		return "", fmt.Errorf("cleaning previous deterministic sandbox dir %s: %w", dir, err)
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("creating deterministic sandbox dir %s: %w", dir, err)
	}
	return dir, nil
}

// OpenCandidateSandbox attaches a CandidateSandbox handle to an already-spawned deterministic
// sandbox directory on a shared volume (used by separate language-plugin containers).
func (c *GoExecEngine) OpenCandidateSandbox(baseBranch string, candidateID string) (workbench.CandidateSandbox, error) {
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	if err := gitfs.ValidateRefSegment(baseBranch); err != nil {
		return nil, err
	}
	if err := gitfs.ValidateRefSegment(candidateID); err != nil {
		return nil, err
	}

	c.mu.Lock()
	root := c.sandboxRoot
	c.mu.Unlock()
	if root == "" {
		return nil, fmt.Errorf("sandboxRoot is not configured on GoExecEngine")
	}

	sandboxDirectory := filepath.Join(root, candidateID)
	info, err := os.Stat(sandboxDirectory)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("existing sandbox directory %s not found: %w", sandboxDirectory, os.ErrNotExist)
	}

	baseCommitSHA, _ := gitfs.RunGit(context.Background(), c.workbenchRoot, "rev-parse", "refs/heads/"+baseBranch)

	return &execSandbox{
		repoMu:            &c.mu,
		mainRepoDirectory: c.workbenchRoot,
		sandboxDirectory:  sandboxDirectory,
		scopedDirectory:   filepath.Join(sandboxDirectory, baseBranch),
		baseBranch:        baseBranch,
		baseCommitSHA:     baseCommitSHA,
		candidateID:       candidateID,
		sharedCodebase:    c.sharedCodebase,
		delivered:         true, // Owned by spawning host process
	}, nil
}

func (c *GoExecEngine) Head(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, err := gitfs.RunGit(ctx, c.workbenchRoot, "rev-parse", "--git-dir"); err != nil {
		return "", nil
	}
	return gitfs.RunGit(ctx, c.workbenchRoot, "rev-parse", "HEAD")
}

func (c *GoExecEngine) InitWorkbench(ctx context.Context, baseBranch string) error {
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	if err := gitfs.ValidateRefSegment(baseBranch); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.ensureBranchCheckedOutLocked(ctx, baseBranch)
}

func (c *GoExecEngine) ensureBranchCheckedOutLocked(ctx context.Context, baseBranch string) error {
	if _, err := gitfs.RunGit(ctx, c.workbenchRoot, "rev-parse", "--git-dir"); err != nil {
		if _, initErr := gitfs.RunGit(ctx, c.workbenchRoot, "init", "-b", baseBranch); initErr != nil {
			if _, fallbackErr := gitfs.RunGit(ctx, c.workbenchRoot, "init"); fallbackErr != nil {
				return fallbackErr
			}
			if _, branchErr := gitfs.RunGit(ctx, c.workbenchRoot, "branch", "-M", baseBranch); branchErr != nil {
				return branchErr
			}
		}
		if _, err := gitfs.RunGit(ctx, c.workbenchRoot, "commit", "--allow-empty", "-m", "chore: initialize workbench"); err != nil {
			return err
		}
		return nil
	}

	if _, err := gitfs.RunGit(ctx, c.workbenchRoot, "show-ref", "--verify", "--quiet", "refs/heads/"+baseBranch); err != nil {
		if _, err := gitfs.RunGit(ctx, c.workbenchRoot, "switch", "-c", baseBranch); err != nil {
			return err
		}
	} else {
		currentBranch, branchErr := gitfs.RunGit(ctx, c.workbenchRoot, "branch", "--show-current")
		if branchErr != nil {
			return branchErr
		}
		if currentBranch != baseBranch {
			if _, err := gitfs.RunGit(ctx, c.workbenchRoot, "switch", baseBranch); err != nil {
				return err
			}
		}
	}

	return nil
}

func (c *GoExecEngine) Snapshot(ctx context.Context, baseBranch string, message string) (string, error) {
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	if err := gitfs.ValidateRefSegment(baseBranch); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.ensureBranchCheckedOutLocked(ctx, baseBranch); err != nil {
		return "", err
	}
	if _, err := gitfs.RunGit(ctx, c.workbenchRoot, "add", "--all"); err != nil {
		return "", err
	}
	if _, err := gitfs.RunGit(ctx, c.workbenchRoot, "commit", "--allow-empty", "-m", message); err != nil {
		return "", err
	}
	return gitfs.RunGit(ctx, c.workbenchRoot, "rev-parse", "HEAD")
}

func (c *GoExecEngine) SpawnCandidateSandbox(ctx context.Context, baseBranch string, candidateID string) (workbench.CandidateSandbox, error) {
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	if err := gitfs.ValidateRefSegment(baseBranch); err != nil {
		return nil, err
	}
	if err := gitfs.ValidateRefSegment(candidateID); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	baseCommitSHA, err := gitfs.RunGit(ctx, c.workbenchRoot, "rev-parse", "refs/heads/"+baseBranch)
	if err != nil {
		return nil, fmt.Errorf("resolving base branch %s SHA: %w", baseBranch, err)
	}

	sandboxDirectory, err := c.allocateSandboxDirLocked(candidateID)
	if err != nil {
		return nil, fmt.Errorf("creating temp sandbox dir: %w", err)
	}

	candidateBranch := fmt.Sprintf("candidate/%s", candidateID)

	if _, err := gitfs.RunGit(ctx, c.workbenchRoot, "worktree", "add", "-B", candidateBranch, sandboxDirectory, baseBranch); err != nil {
		_ = os.RemoveAll(sandboxDirectory)
		return nil, err
	}

	return &execSandbox{
		repoMu:            &c.mu,
		mainRepoDirectory: c.workbenchRoot,
		sandboxDirectory:  sandboxDirectory,
		scopedDirectory:   filepath.Join(sandboxDirectory, baseBranch),
		baseBranch:        baseBranch,
		baseCommitSHA:     baseCommitSHA,
		candidateID:       candidateID,
		sharedCodebase:    c.sharedCodebase,
	}, nil
}

func (c *GoExecEngine) PreviewCandidate(ctx context.Context, baseBranch string, candidateID string) error {
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	if err := gitfs.ValidateRefSegment(baseBranch); err != nil {
		return err
	}
	if err := gitfs.ValidateRefSegment(candidateID); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	candidateBranch := fmt.Sprintf("candidate/%s", candidateID)
	_, err := gitfs.RunGit(ctx, c.workbenchRoot, "switch", candidateBranch)
	return err
}

func (c *GoExecEngine) ReadCandidateDiff(ctx context.Context, baseBranch string, candidateID string) (string, error) {
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	if err := gitfs.ValidateRefSegment(baseBranch); err != nil {
		return "", err
	}
	if err := gitfs.ValidateRefSegment(candidateID); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	candidateBranch := fmt.Sprintf("candidate/%s", candidateID)

	if _, err := gitfs.RunGit(ctx, c.workbenchRoot, "show-ref", "--verify", "--quiet", "refs/heads/"+candidateBranch); err == nil {
		diff, err := gitfs.RunGit(ctx, c.workbenchRoot, "diff", baseBranch+"..."+candidateBranch)
		if err != nil {
			return "", fmt.Errorf("generating git diff: %w", err)
		}
		return diff, nil
	}

	tagName := fmt.Sprintf("proposal-%s", candidateID)
	if _, err := gitfs.RunGit(ctx, c.workbenchRoot, "show-ref", "--verify", "--quiet", "refs/tags/"+tagName); err == nil {
		diff, err := gitfs.RunGit(ctx, c.workbenchRoot, "diff", tagName+"^1.."+tagName)
		if err != nil {
			return "", fmt.Errorf("generating git diff from proposal tag %s: %w", tagName, err)
		}
		return diff, nil
	}

	return "", fmt.Errorf("candidate %s not found as active branch or proposal tag", candidateID)
}

func (c *GoExecEngine) Accept(ctx context.Context, baseBranch string, candidateID string, reason string) error {
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	if err := gitfs.ValidateRefSegment(baseBranch); err != nil {
		return err
	}
	if err := gitfs.ValidateRefSegment(candidateID); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	candidateBranch := fmt.Sprintf("candidate/%s", candidateID)
	tagName := fmt.Sprintf("proposal-%s", candidateID)
	tagMsg := fmt.Sprintf("ACCEPTED: %s", reason)

	if _, err := gitfs.RunGit(ctx, c.workbenchRoot, "switch", baseBranch); err != nil {
		return err
	}
	if _, err := gitfs.RunGit(ctx, c.workbenchRoot, "merge", "--ff-only", candidateBranch); err != nil {
		return err
	}
	if _, err := gitfs.RunGit(ctx, c.workbenchRoot, "tag", "-a", tagName, "-m", tagMsg, candidateBranch); err != nil {
		return err
	}
	_, err := gitfs.RunGit(ctx, c.workbenchRoot, "branch", "-d", candidateBranch)
	return err
}

func (c *GoExecEngine) Reject(ctx context.Context, baseBranch string, candidateID string, reason string) error {
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	if err := gitfs.ValidateRefSegment(baseBranch); err != nil {
		return err
	}
	if err := gitfs.ValidateRefSegment(candidateID); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	candidateBranch := fmt.Sprintf("candidate/%s", candidateID)
	tagName := fmt.Sprintf("proposal-%s", candidateID)
	tagMsg := fmt.Sprintf("REJECTED: %s", reason)

	if _, err := gitfs.RunGit(ctx, c.workbenchRoot, "switch", baseBranch); err != nil {
		return err
	}
	if _, err := gitfs.RunGit(ctx, c.workbenchRoot, "show-ref", "--verify", "--quiet", "refs/heads/"+candidateBranch); err != nil {
		return nil
	}
	if _, err := gitfs.RunGit(ctx, c.workbenchRoot, "tag", "-a", tagName, "-m", tagMsg, candidateBranch); err != nil {
		return err
	}
	_, err := gitfs.RunGit(ctx, c.workbenchRoot, "branch", "-D", candidateBranch)
	return err
}

type execSandbox struct {
	repoMu            *sync.Mutex
	mainRepoDirectory string
	sandboxDirectory  string
	scopedDirectory   string
	baseBranch        string
	baseCommitSHA     string
	candidateID       string
	sharedCodebase    bool
	delivered         bool
}

func (s *execSandbox) effectiveRootDir() string {
	if s.sharedCodebase {
		return s.sandboxDirectory
	}
	return s.scopedDirectory
}

func (s *execSandbox) resolveSafePath(targetPath string) (string, error) {
	if targetPath == "" {
		return "", fmt.Errorf("target path cannot be empty")
	}

	baseDir := s.effectiveRootDir()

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

	if slashPath == "." {
		return baseDir, nil
	}

	if _, err := workbench.SanitizeRelativePath(slashPath); err != nil {
		return "", err
	}

	fullPath := filepath.Join(baseDir, filepath.FromSlash(slashPath))
	rel, err := filepath.Rel(baseDir, fullPath)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes sandbox root", targetPath)
	}

	return fullPath, nil
}

func (s *execSandbox) ResolvePath(path string) string {
	fullPath, err := s.resolveSafePath(path)
	if err != nil {
		return ""
	}
	return fullPath
}

func (s *execSandbox) WriteFile(ctx context.Context, path string, data []byte) error {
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

func (s *execSandbox) RemoveFile(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.HasSuffix(path, "/") || strings.HasSuffix(path, string(filepath.Separator)) {
		return fmt.Errorf("target path %q appears to be a directory, cannot remove file", path)
	}
	fullPath, err := s.resolveSafePath(path)
	if err != nil {
		return err
	}
	if fullPath == s.effectiveRootDir() {
		return fmt.Errorf("cannot remove sandbox root")
	}
	if err := os.Remove(fullPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (s *execSandbox) ReadFile(ctx context.Context, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fullPath, err := s.resolveSafePath(path)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(fullPath)
}

func (s *execSandbox) ListTree(ctx context.Context) ([]workbench.TreeEntry, error) {
	return workbench.New(s.effectiveRootDir()).ListTree(ctx)
}

func (s *execSandbox) MkdirAll(ctx context.Context, relDir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fullDir, err := s.resolveSafePath(relDir)
	if err != nil {
		return err
	}
	return os.MkdirAll(fullDir, 0755)
}

func (s *execSandbox) ExecuteCommand(ctx context.Context, command string, args ...string) (string, error) {
	return s.ExecuteCommandInDir(ctx, ".", command, args...)
}

func (s *execSandbox) ExecuteCommandInDir(ctx context.Context, relDir string, command string, args ...string) (string, error) {
	targetDir, err := s.resolveSafePath(relDir)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Dir = targetDir

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		combined := workbench.FormatExecOutputs(stdout.String(), stderr.String())
		if combined != "" {
			return combined, fmt.Errorf("exec %s failed: %w - %s", command, err, combined)
		}
		return "", fmt.Errorf("exec %s failed: %w", command, err)
	}
	return strings.TrimSpace(stdout.String()), nil
}

// ApplyDraft commits staged changes onto the candidate branch as a single squashed commit
// parented directly at baseCommitSHA so archived proposal-<id>^1..proposal-<id> diffs retain all retry attempts.
func (s *execSandbox) ApplyDraft(ctx context.Context, message string) error {
	if _, err := gitfs.RunGit(ctx, s.sandboxDirectory, "add", "--all"); err != nil {
		return err
	}
	headSHA, err := gitfs.RunGit(ctx, s.sandboxDirectory, "rev-parse", "HEAD")
	if err == nil && s.baseCommitSHA != "" && headSHA != s.baseCommitSHA {
		_, err = gitfs.RunGit(ctx, s.sandboxDirectory, "commit", "--amend", "--allow-empty", "-m", message)
		return err
	}
	_, err = gitfs.RunGit(ctx, s.sandboxDirectory, "commit", "--allow-empty", "-m", message)
	return err
}

func (s *execSandbox) DeliverForReview(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.delivered = true
	return nil
}

func (s *execSandbox) TearDown(ctx context.Context) error {
	if s.repoMu != nil {
		s.repoMu.Lock()
		defer s.repoMu.Unlock()
	}
	cleanCtx := ctx
	if cleanCtx == nil || cleanCtx.Err() != nil {
		cleanCtx = context.Background()
	}
	var removeErr error
	if _, err := gitfs.RunGit(cleanCtx, s.mainRepoDirectory, "worktree", "remove", "--force", s.sandboxDirectory); err != nil {
		rmDirErr := os.RemoveAll(s.sandboxDirectory)
		_, _ = gitfs.RunGit(cleanCtx, s.mainRepoDirectory, "worktree", "prune")
		removeErr = errors.Join(err, rmDirErr)
	}
	// Parity with GoGitEngine: if DeliverForReview was never called (e.g. cancelled turn or ephemeral challenge sandbox),
	// remove the temporary worktree branch so undelivered branches never leak into ActiveCandidates.
	if !s.delivered && s.candidateID != "" {
		candidateBranch := fmt.Sprintf("candidate/%s", s.candidateID)
		_, _ = gitfs.RunGit(cleanCtx, s.mainRepoDirectory, "branch", "-D", candidateBranch)
	}
	return removeErr
}
