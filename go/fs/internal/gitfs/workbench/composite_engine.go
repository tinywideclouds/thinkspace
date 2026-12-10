package workbench

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/tinywideclouds.com/thinkspace/internal/gitfs"
	wb "github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type EngineFactory func(repoRoot string) wb.Versioner

type sandboxRootConfigurable interface {
	SetSandboxRoot(dir string)
}

type existingSandboxOpener interface {
	OpenCandidateSandbox(baseBranch string, candidateID string) (wb.CandidateSandbox, error)
}

// CompositeVersioner implements workbench.Versioner across one or more external Git
// repositories mounted under <spaceID>/workbench/<repoName>/.
// When no repositories are explicitly mounted, it delegates seamlessly to defaultEngine
// rooted at <spaceID>/workbench/ for single-repository backwards compatibility.
type CompositeVersioner struct {
	mu                  sync.Mutex
	workbenchRoot       string
	sandboxRoot         string
	engineFactory       EngineFactory
	defaultEngine       wb.Versioner
	repos               map[string]wb.Versioner
	initializedBranches map[string]bool
}

func NewCompositeVersioner(workbenchRoot string, engineFactory EngineFactory) *CompositeVersioner {
	var defaultEngine wb.Versioner
	if engineFactory != nil {
		defaultEngine = engineFactory(workbenchRoot)
	}
	return &CompositeVersioner{
		workbenchRoot:       workbenchRoot,
		engineFactory:       engineFactory,
		defaultEngine:       defaultEngine,
		repos:               make(map[string]wb.Versioner),
		initializedBranches: make(map[string]bool),
	}
}

// SetSandboxRoot configures deterministic shared-volume sandbox paths across defaultEngine and all mounted repos.
func (c *CompositeVersioner) SetSandboxRoot(dir string) {
	trimmed := strings.TrimSpace(dir)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sandboxRoot = trimmed
	if cfg, ok := c.defaultEngine.(sandboxRootConfigurable); ok {
		cfg.SetSandboxRoot(trimmed)
	}
	for name, eng := range c.repos {
		if cfg, ok := eng.(sandboxRootConfigurable); ok {
			if trimmed == "" {
				cfg.SetSandboxRoot("")
			} else {
				cfg.SetSandboxRoot(filepath.Join(trimmed, name))
			}
		}
	}
}

// OpenCandidateSandbox attaches to an existing deterministic candidate sandbox across single-repo or multi-repo layouts.
func (c *CompositeVersioner) OpenCandidateSandbox(baseBranch string, candidateID string) (wb.CandidateSandbox, error) {
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	names, repos := c.snapshotRepos()
	if len(names) == 0 {
		opener, ok := c.defaultEngine.(existingSandboxOpener)
		if !ok {
			return nil, fmt.Errorf("default engine does not support OpenCandidateSandbox")
		}
		return opener.OpenCandidateSandbox(baseBranch, candidateID)
	}

	subSandboxes := make(map[string]wb.CandidateSandbox)
	for _, name := range names {
		if opener, ok := repos[name].(existingSandboxOpener); ok {
			if sb, err := opener.OpenCandidateSandbox(baseBranch, candidateID); err == nil {
				subSandboxes[name] = sb
			}
		}
	}
	return &compositeSandbox{
		workbenchRoot: c.workbenchRoot,
		baseBranch:    baseBranch,
		candidateID:   candidateID,
		repoNames:     names,
		repos:         repos,
		subSandboxes:  subSandboxes,
	}, nil
}

// MountRepo registers an external repository mounted at <workbenchRoot>/<mount.Name>/
// and initializes any already-active workbench branches on it.
func (c *CompositeVersioner) MountRepo(ctx context.Context, mount wb.RepoMount) error {
	name := strings.TrimSpace(mount.Name)
	if err := gitfs.ValidateRefSegment(name); err != nil {
		return err
	}
	if strings.Contains(name, "/") {
		return fmt.Errorf("mounted repository name %q must be a single directory segment", name)
	}

	c.mu.Lock()
	if _, exists := c.repos[name]; exists {
		c.mu.Unlock()
		return nil
	}

	repoDir := filepath.Join(c.workbenchRoot, name)
	if c.engineFactory == nil {
		c.mu.Unlock()
		return fmt.Errorf("engineFactory is nil")
	}
	engine := c.engineFactory(repoDir)
	if c.sandboxRoot != "" {
		if cfg, ok := engine.(sandboxRootConfigurable); ok {
			cfg.SetSandboxRoot(filepath.Join(c.sandboxRoot, name))
		}
	}
	c.repos[name] = engine

	branches := make([]string, 0, len(c.initializedBranches))
	for b := range c.initializedBranches {
		branches = append(branches, b)
	}
	sort.Strings(branches)
	c.mu.Unlock()

	for _, b := range branches {
		if err := engine.InitWorkbench(ctx, b); err != nil {
			return fmt.Errorf("initializing branch %s on newly mounted repo %s: %w", b, name, err)
		}
	}
	return nil
}

func (c *CompositeVersioner) snapshotRepos() ([]string, map[string]wb.Versioner) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if len(c.repos) == 0 {
		return nil, nil
	}
	names := make([]string, 0, len(c.repos))
	copied := make(map[string]wb.Versioner, len(c.repos))
	for name, eng := range c.repos {
		names = append(names, name)
		copied[name] = eng
	}
	sort.Strings(names)
	return names, copied
}

func (c *CompositeVersioner) Heads(ctx context.Context) (map[string]string, error) {
	names, repos := c.snapshotRepos()
	if len(names) == 0 {
		if inspector, ok := c.defaultEngine.(wb.HeadInspector); ok {
			sha, err := inspector.Head(ctx)
			if err != nil {
				return nil, err
			}
			if sha != "" {
				return map[string]string{"workbench": sha}, nil
			}
		}
		return nil, nil
	}

	heads := make(map[string]string, len(names))
	for _, name := range names {
		if inspector, ok := repos[name].(wb.HeadInspector); ok {
			sha, err := inspector.Head(ctx)
			if err != nil {
				return nil, fmt.Errorf("reading HEAD for repo %s: %w", name, err)
			}
			if sha != "" {
				heads[name] = sha
			}
		}
	}
	return heads, nil
}

func (c *CompositeVersioner) Head(ctx context.Context) (string, error) {
	heads, err := c.Heads(ctx)
	if err != nil || len(heads) == 0 {
		return "", err
	}
	if len(heads) == 1 {
		if sha, ok := heads["workbench"]; ok {
			return sha, nil
		}
	}
	names := make([]string, 0, len(heads))
	for name := range heads {
		names = append(names, name)
	}
	sort.Strings(names)
	pairs := make([]string, 0, len(names))
	for _, name := range names {
		pairs = append(pairs, fmt.Sprintf("%s=%s", name, heads[name]))
	}
	return strings.Join(pairs, "\n"), nil
}

func (c *CompositeVersioner) InitWorkbench(ctx context.Context, baseBranch string) error {
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	c.mu.Lock()
	c.initializedBranches[baseBranch] = true
	c.mu.Unlock()

	names, repos := c.snapshotRepos()
	if len(names) == 0 {
		if c.defaultEngine == nil {
			return fmt.Errorf("default workbench versioner is nil")
		}
		return c.defaultEngine.InitWorkbench(ctx, baseBranch)
	}

	for _, name := range names {
		if err := repos[name].InitWorkbench(ctx, baseBranch); err != nil {
			return fmt.Errorf("initializing branch %s in repo %s: %w", baseBranch, name, err)
		}
	}
	return nil
}

func (c *CompositeVersioner) Snapshot(ctx context.Context, baseBranch string, message string) (string, error) {
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	names, repos := c.snapshotRepos()
	if len(names) == 0 {
		if c.defaultEngine == nil {
			return "", fmt.Errorf("default workbench versioner is nil")
		}
		return c.defaultEngine.Snapshot(ctx, baseBranch, message)
	}

	var results []string
	for _, name := range names {
		sha, err := repos[name].Snapshot(ctx, baseBranch, message)
		if err != nil {
			return "", fmt.Errorf("snapshotting repo %s: %w", name, err)
		}
		results = append(results, fmt.Sprintf("%s=%s", name, sha))
	}
	return strings.Join(results, ", "), nil
}

func (c *CompositeVersioner) SpawnCandidateSandbox(ctx context.Context, baseBranch string, candidateID string) (wb.CandidateSandbox, error) {
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	names, repos := c.snapshotRepos()
	if len(names) == 0 {
		if c.defaultEngine == nil {
			return nil, fmt.Errorf("default workbench versioner is nil")
		}
		return c.defaultEngine.SpawnCandidateSandbox(ctx, baseBranch, candidateID)
	}

	var stagingDir string
	c.mu.Lock()
	sbRoot := c.sandboxRoot
	c.mu.Unlock()
	if sbRoot == "" {
		var err error
		stagingDir, err = os.MkdirTemp("", fmt.Sprintf("composite-sandbox-%s-*", candidateID))
		if err != nil {
			return nil, fmt.Errorf("creating composite sandbox staging dir: %w", err)
		}
	}

	return &compositeSandbox{
		workbenchRoot: c.workbenchRoot,
		stagingDir:    stagingDir,
		baseBranch:    baseBranch,
		candidateID:   candidateID,
		repoNames:     names,
		repos:         repos,
		subSandboxes:  make(map[string]wb.CandidateSandbox),
	}, nil
}

func (c *CompositeVersioner) PreviewCandidate(ctx context.Context, baseBranch string, candidateID string) error {
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	names, repos := c.snapshotRepos()
	if len(names) == 0 {
		if c.defaultEngine == nil {
			return fmt.Errorf("default workbench versioner is nil")
		}
		return c.defaultEngine.PreviewCandidate(ctx, baseBranch, candidateID)
	}

	touchedCount := 0
	for _, name := range names {
		if _, diffErr := repos[name].ReadCandidateDiff(ctx, baseBranch, candidateID); diffErr == nil {
			touchedCount++
			if err := repos[name].PreviewCandidate(ctx, baseBranch, candidateID); err != nil {
				return fmt.Errorf("previewing candidate %s in repo %s: %w", candidateID, name, err)
			}
		} else {
			if err := repos[name].InitWorkbench(ctx, baseBranch); err != nil {
				return fmt.Errorf("resetting untouched repo %s to branch %s: %w", name, baseBranch, err)
			}
		}
	}
	if touchedCount == 0 {
		return fmt.Errorf("candidate %s not found in any mounted repository", candidateID)
	}
	return nil
}

func (c *CompositeVersioner) ReadCandidateDiff(ctx context.Context, baseBranch string, candidateID string) (string, error) {
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	names, repos := c.snapshotRepos()
	if len(names) == 0 {
		if c.defaultEngine == nil {
			return "", fmt.Errorf("default workbench versioner is nil")
		}
		return c.defaultEngine.ReadCandidateDiff(ctx, baseBranch, candidateID)
	}

	var sections []string
	for _, name := range names {
		diff, err := repos[name].ReadCandidateDiff(ctx, baseBranch, candidateID)
		if err != nil {
			continue
		}
		trimmed := strings.TrimSpace(diff)
		if trimmed == "" {
			sections = append(sections, fmt.Sprintf("=== Repository: %s (no file diff) ===", name))
		} else {
			sections = append(sections, fmt.Sprintf("=== Repository: %s ===\n%s", name, trimmed))
		}
	}

	if len(sections) == 0 {
		return "", fmt.Errorf("candidate %s not found in any mounted repository", candidateID)
	}
	return strings.Join(sections, "\n\n"), nil
}

func (c *CompositeVersioner) Accept(ctx context.Context, baseBranch string, candidateID string, reason string) error {
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	names, repos := c.snapshotRepos()
	if len(names) == 0 {
		if c.defaultEngine == nil {
			return fmt.Errorf("default workbench versioner is nil")
		}
		return c.defaultEngine.Accept(ctx, baseBranch, candidateID, reason)
	}

	acceptedAny := false
	for _, name := range names {
		if _, diffErr := repos[name].ReadCandidateDiff(ctx, baseBranch, candidateID); diffErr != nil {
			continue
		}
		acceptedAny = true
		if err := repos[name].Accept(ctx, baseBranch, candidateID, reason); err != nil {
			return fmt.Errorf("accepting candidate %s in repo %s: %w", candidateID, name, err)
		}
	}
	if !acceptedAny {
		return fmt.Errorf("candidate %s not found in any mounted repository to accept", candidateID)
	}
	return nil
}

func (c *CompositeVersioner) Reject(ctx context.Context, baseBranch string, candidateID string, reason string) error {
	baseBranch = gitfs.NormalizeBaseBranch(baseBranch)
	names, repos := c.snapshotRepos()
	if len(names) == 0 {
		if c.defaultEngine == nil {
			return fmt.Errorf("default workbench versioner is nil")
		}
		return c.defaultEngine.Reject(ctx, baseBranch, candidateID, reason)
	}

	var errs []error
	for _, name := range names {
		if err := repos[name].Reject(ctx, baseBranch, candidateID, reason); err != nil {
			errs = append(errs, fmt.Errorf("rejecting candidate %s in repo %s: %w", candidateID, name, err))
		}
	}
	return errors.Join(errs...)
}

type compositeSandbox struct {
	mu            sync.Mutex
	workbenchRoot string
	stagingDir    string
	baseBranch    string
	candidateID   string
	repoNames     []string
	repos         map[string]wb.Versioner
	subSandboxes  map[string]wb.CandidateSandbox
}

// routeRepoPath splits a workbench-relative path such as "go-server/src/main.go" into
// the mounted repository name ("go-server") and the sanitized repo-relative path ("src/main.go").
func (s *compositeSandbox) routeRepoPath(targetPath string) (repoName string, relPath string, err error) {
	cleanSlash, sanitizeErr := wb.SanitizeRelativePath(targetPath)
	if sanitizeErr != nil {
		return "", "", fmt.Errorf("invalid composite sandbox path %q: %w", targetPath, sanitizeErr)
	}

	parts := strings.SplitN(cleanSlash, "/", 2)
	candidateRepo := parts[0]
	if _, ok := s.repos[candidateRepo]; !ok {
		return "", "", fmt.Errorf("path %q does not target a mounted repository (available: %s)", targetPath, strings.Join(s.repoNames, ", "))
	}

	if len(parts) == 1 {
		return candidateRepo, ".", nil
	}
	return candidateRepo, parts[1], nil
}

func (s *compositeSandbox) getOrSpawnSubSandbox(ctx context.Context, repoName string) (wb.CandidateSandbox, error) {
	s.mu.Lock()
	if sb, ok := s.subSandboxes[repoName]; ok {
		s.mu.Unlock()
		return sb, nil
	}
	engine := s.repos[repoName]
	s.mu.Unlock()

	sb, err := engine.SpawnCandidateSandbox(ctx, s.baseBranch, s.candidateID)
	if err != nil {
		return nil, fmt.Errorf("spawning sandbox for repo %s: %w", repoName, err)
	}

	s.mu.Lock()
	if existing, ok := s.subSandboxes[repoName]; ok {
		s.mu.Unlock()
		_ = sb.TearDown(ctx)
		return existing, nil
	}
	s.subSandboxes[repoName] = sb
	s.mu.Unlock()

	return sb, nil
}

func (s *compositeSandbox) ResolvePath(targetPath string) string {
	if strings.TrimSpace(targetPath) == "." {
		return s.workbenchRoot
	}
	repoName, relPath, err := s.routeRepoPath(targetPath)
	if err != nil {
		return ""
	}

	s.mu.Lock()
	sb, spawned := s.subSandboxes[repoName]
	s.mu.Unlock()

	if spawned {
		return sb.ResolvePath(relPath)
	}

	return wb.New(filepath.Join(s.workbenchRoot, repoName)).ResolvePath(relPath)
}

func (s *compositeSandbox) WriteFile(ctx context.Context, targetPath string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.HasSuffix(targetPath, "/") || strings.HasSuffix(targetPath, string(filepath.Separator)) {
		return fmt.Errorf("target path %q appears to be a directory, cannot write file", targetPath)
	}

	repoName, relPath, err := s.routeRepoPath(targetPath)
	if err != nil {
		return err
	}
	if relPath == "." {
		return fmt.Errorf("cannot write directly to repository root %q", targetPath)
	}

	sb, err := s.getOrSpawnSubSandbox(ctx, repoName)
	if err != nil {
		return err
	}
	return sb.WriteFile(ctx, relPath, data)
}

func (s *compositeSandbox) RemoveFile(ctx context.Context, targetPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.HasSuffix(targetPath, "/") || strings.HasSuffix(targetPath, string(filepath.Separator)) {
		return fmt.Errorf("target path %q appears to be a directory, cannot remove file", targetPath)
	}

	repoName, relPath, err := s.routeRepoPath(targetPath)
	if err != nil {
		return err
	}
	if relPath == "." {
		return fmt.Errorf("cannot remove repository root %q", targetPath)
	}

	sb, err := s.getOrSpawnSubSandbox(ctx, repoName)
	if err != nil {
		return err
	}
	return sb.RemoveFile(ctx, relPath)
}

func (s *compositeSandbox) ReadFile(ctx context.Context, targetPath string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	repoName, relPath, err := s.routeRepoPath(targetPath)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	sb, spawned := s.subSandboxes[repoName]
	s.mu.Unlock()

	if spawned {
		return sb.ReadFile(ctx, relPath)
	}

	return wb.New(filepath.Join(s.workbenchRoot, repoName)).ReadFile(ctx, relPath)
}

func (s *compositeSandbox) ListTree(ctx context.Context) ([]wb.TreeEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var combined []wb.TreeEntry
	for _, repoName := range s.repoNames {
		combined = append(combined, wb.TreeEntry{
			Path:  repoName,
			Name:  repoName,
			IsDir: true,
		})

		s.mu.Lock()
		sb, spawned := s.subSandboxes[repoName]
		s.mu.Unlock()

		var subEntries []wb.TreeEntry
		var listErr error
		if spawned {
			if lister, ok := sb.(wb.TreeLister); ok {
				subEntries, listErr = lister.ListTree(ctx)
			}
		} else {
			subEntries, listErr = wb.New(filepath.Join(s.workbenchRoot, repoName)).ListTree(ctx)
		}
		if listErr != nil {
			return nil, fmt.Errorf("listing tree for repo %s: %w", repoName, listErr)
		}
		for _, entry := range subEntries {
			entry.Path = repoName + "/" + entry.Path
			combined = append(combined, entry)
		}
	}

	sort.Slice(combined, func(i, j int) bool {
		return combined[i].Path < combined[j].Path
	})
	if combined == nil {
		return []wb.TreeEntry{}, nil
	}
	return combined, nil
}

func (s *compositeSandbox) ExecuteCommand(ctx context.Context, command string, args ...string) (string, error) {
	s.mu.Lock()
	touched := make([]string, 0, len(s.subSandboxes))
	sandboxes := make(map[string]wb.CandidateSandbox, len(s.subSandboxes))
	for name, sb := range s.subSandboxes {
		touched = append(touched, name)
		sandboxes[name] = sb
	}
	s.mu.Unlock()
	sort.Strings(touched)

	if len(touched) == 1 {
		return sandboxes[touched[0]].ExecuteCommand(ctx, command, args...)
	}

	if len(touched) > 1 {
		var outputs []string
		for _, name := range touched {
			out, err := sandboxes[name].ExecuteCommand(ctx, command, args...)
			if err != nil {
				return out, fmt.Errorf("[%s] %w", name, err)
			}
			if out != "" {
				outputs = append(outputs, fmt.Sprintf("[%s]\n%s", name, out))
			}
		}
		return strings.Join(outputs, "\n"), nil
	}

	dir := s.workbenchRoot
	if len(s.repoNames) == 1 {
		dir = filepath.Join(s.workbenchRoot, s.repoNames[0])
	}
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Dir = dir

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		combined := wb.FormatExecOutputs(stdout.String(), stderr.String())
		if combined != "" {
			return combined, fmt.Errorf("exec %s failed: %w - %s", command, err, combined)
		}
		return "", fmt.Errorf("exec %s failed: %w", command, err)
	}
	return strings.TrimSpace(stdout.String()), nil
}

func (s *compositeSandbox) ExecuteCommandInDir(ctx context.Context, relDir string, command string, args ...string) (string, error) {
	trimmed := strings.TrimSpace(relDir)
	if trimmed == "" || trimmed == "." {
		return s.ExecuteCommand(ctx, command, args...)
	}

	repoName, subRelDir, err := s.routeRepoPath(trimmed)
	if err != nil {
		return "", err
	}

	s.mu.Lock()
	sb, spawned := s.subSandboxes[repoName]
	s.mu.Unlock()

	if spawned {
		if scoped, ok := sb.(wb.ScopedCommandRunner); ok {
			return scoped.ExecuteCommandInDir(ctx, subRelDir, command, args...)
		}
		if subRelDir == "." {
			return sb.ExecuteCommand(ctx, command, args...)
		}
	}

	return wb.New(filepath.Join(s.workbenchRoot, repoName)).ExecuteCommandInDir(ctx, subRelDir, command, args...)
}

func (s *compositeSandbox) ApplyDraft(ctx context.Context, message string) error {
	s.mu.Lock()
	touched := make([]string, 0, len(s.subSandboxes))
	sandboxes := make(map[string]wb.CandidateSandbox, len(s.subSandboxes))
	for name, sb := range s.subSandboxes {
		touched = append(touched, name)
		sandboxes[name] = sb
	}
	s.mu.Unlock()
	sort.Strings(touched)

	for _, name := range touched {
		if err := sandboxes[name].ApplyDraft(ctx, message); err != nil {
			return fmt.Errorf("applying draft in repo %s: %w", name, err)
		}
	}
	return nil
}

func (s *compositeSandbox) DeliverForReview(ctx context.Context) error {
	s.mu.Lock()
	touched := make([]string, 0, len(s.subSandboxes))
	sandboxes := make(map[string]wb.CandidateSandbox, len(s.subSandboxes))
	for name, sb := range s.subSandboxes {
		touched = append(touched, name)
		sandboxes[name] = sb
	}
	s.mu.Unlock()
	sort.Strings(touched)

	for _, name := range touched {
		if err := sandboxes[name].DeliverForReview(ctx); err != nil {
			return fmt.Errorf("delivering candidate in repo %s: %w", name, err)
		}
	}
	return nil
}

func (s *compositeSandbox) TearDown(ctx context.Context) error {
	s.mu.Lock()
	touched := make([]string, 0, len(s.subSandboxes))
	sandboxes := make(map[string]wb.CandidateSandbox, len(s.subSandboxes))
	for name, sb := range s.subSandboxes {
		touched = append(touched, name)
		sandboxes[name] = sb
	}
	s.mu.Unlock()
	sort.Strings(touched)

	var errs []error
	for _, name := range touched {
		if err := sandboxes[name].TearDown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("tearing down sandbox for repo %s: %w", name, err))
		}
	}
	if s.stagingDir != "" {
		if rmErr := os.RemoveAll(s.stagingDir); rmErr != nil {
			errs = append(errs, rmErr)
		}
	}
	return errors.Join(errs...)
}
