package gitfs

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

	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

// CompositeVersioner implements workspace.ChatVersioner across one or more external Git
// repositories mounted under <spaceID>/workbench/<repoName>/.
// When no repositories are explicitly mounted, it delegates seamlessly to defaultEngine
// rooted at <spaceID>/workbench/ for single-repository backwards compatibility.
type CompositeVersioner struct {
	mu               sync.Mutex
	workbenchRoot    string
	engineFactory    workspace.EngineFactory
	defaultEngine    workspace.ChatVersioner
	repos            map[string]workspace.ChatVersioner
	initializedChats map[string]bool
}

func NewCompositeVersioner(workbenchRoot string, engineFactory workspace.EngineFactory) *CompositeVersioner {
	var defaultEngine workspace.ChatVersioner
	if engineFactory != nil {
		defaultEngine = engineFactory(workbenchRoot)
	}
	return &CompositeVersioner{
		workbenchRoot:    workbenchRoot,
		engineFactory:    engineFactory,
		defaultEngine:    defaultEngine,
		repos:            make(map[string]workspace.ChatVersioner),
		initializedChats: make(map[string]bool),
	}
}

// MountRepo registers an external repository mounted at <workbenchRoot>/<mount.Name>/
// and initializes any already-active chat branches on it.
func (c *CompositeVersioner) MountRepo(ctx context.Context, mount workspace.RepoMount) error {
	name := strings.TrimSpace(mount.Name)
	if err := validateRefSegment(name); err != nil {
		return err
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
	c.repos[name] = engine

	chatIDs := make([]string, 0, len(c.initializedChats))
	for chatID := range c.initializedChats {
		chatIDs = append(chatIDs, chatID)
	}
	sort.Strings(chatIDs)
	c.mu.Unlock()

	for _, chatID := range chatIDs {
		if err := engine.InitChat(ctx, chatID); err != nil {
			return fmt.Errorf("initializing chat %s on newly mounted repo %s: %w", chatID, name, err)
		}
	}
	return nil
}

func (c *CompositeVersioner) snapshotRepos() ([]string, map[string]workspace.ChatVersioner) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if len(c.repos) == 0 {
		return nil, nil
	}
	names := make([]string, 0, len(c.repos))
	copied := make(map[string]workspace.ChatVersioner, len(c.repos))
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
		if inspector, ok := c.defaultEngine.(workspace.HeadInspector); ok {
			sha, err := inspector.Head(ctx)
			if err != nil {
				return nil, err
			}
			if sha != "" {
				return map[string]string{workspace.WorkbenchLocation: sha}, nil
			}
		}
		return nil, nil
	}

	heads := make(map[string]string, len(names))
	for _, name := range names {
		if inspector, ok := repos[name].(workspace.HeadInspector); ok {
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
		if sha, ok := heads[workspace.WorkbenchLocation]; ok {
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

func (c *CompositeVersioner) InitChat(ctx context.Context, chatID string) error {
	c.mu.Lock()
	c.initializedChats[chatID] = true
	c.mu.Unlock()

	names, repos := c.snapshotRepos()
	if len(names) == 0 {
		if c.defaultEngine == nil {
			return fmt.Errorf("default chat versioner is nil")
		}
		return c.defaultEngine.InitChat(ctx, chatID)
	}

	for _, name := range names {
		if err := repos[name].InitChat(ctx, chatID); err != nil {
			return fmt.Errorf("initializing chat %s in repo %s: %w", chatID, name, err)
		}
	}
	return nil
}

func (c *CompositeVersioner) Snapshot(ctx context.Context, chatID string, message string) (string, error) {
	names, repos := c.snapshotRepos()
	if len(names) == 0 {
		if c.defaultEngine == nil {
			return "", fmt.Errorf("default chat versioner is nil")
		}
		return c.defaultEngine.Snapshot(ctx, chatID, message)
	}

	var results []string
	for _, name := range names {
		sha, err := repos[name].Snapshot(ctx, chatID, message)
		if err != nil {
			return "", fmt.Errorf("snapshotting repo %s: %w", name, err)
		}
		results = append(results, fmt.Sprintf("%s=%s", name, sha))
	}
	return strings.Join(results, ", "), nil
}

func (c *CompositeVersioner) SpawnCandidateSandbox(ctx context.Context, chatID string, candidateID string) (workspace.CandidateSandbox, error) {
	names, repos := c.snapshotRepos()
	if len(names) == 0 {
		if c.defaultEngine == nil {
			return nil, fmt.Errorf("default chat versioner is nil")
		}
		return c.defaultEngine.SpawnCandidateSandbox(ctx, chatID, candidateID)
	}

	stagingDir, err := os.MkdirTemp("", fmt.Sprintf("composite-sandbox-%s-*", candidateID))
	if err != nil {
		return nil, fmt.Errorf("creating composite sandbox staging dir: %w", err)
	}

	return &compositeSandbox{
		workbenchRoot: c.workbenchRoot,
		stagingDir:    stagingDir,
		chatID:        chatID,
		candidateID:   candidateID,
		repoNames:     names,
		repos:         repos,
		subSandboxes:  make(map[string]workspace.CandidateSandbox),
	}, nil
}

func (c *CompositeVersioner) PreviewCandidate(ctx context.Context, chatID string, candidateID string) error {
	names, repos := c.snapshotRepos()
	if len(names) == 0 {
		if c.defaultEngine == nil {
			return fmt.Errorf("default chat versioner is nil")
		}
		return c.defaultEngine.PreviewCandidate(ctx, chatID, candidateID)
	}

	touchedCount := 0
	for _, name := range names {
		if _, diffErr := repos[name].ReadCandidateDiff(ctx, chatID, candidateID); diffErr == nil {
			touchedCount++
			if err := repos[name].PreviewCandidate(ctx, chatID, candidateID); err != nil {
				return fmt.Errorf("previewing candidate %s in repo %s: %w", candidateID, name, err)
			}
		} else {
			if err := repos[name].InitChat(ctx, chatID); err != nil {
				return fmt.Errorf("resetting untouched repo %s to chat %s: %w", name, chatID, err)
			}
		}
	}
	if touchedCount == 0 {
		return fmt.Errorf("candidate %s not found in any mounted repository", candidateID)
	}
	return nil
}

func (c *CompositeVersioner) ReadCandidateDiff(ctx context.Context, chatID string, candidateID string) (string, error) {
	names, repos := c.snapshotRepos()
	if len(names) == 0 {
		if c.defaultEngine == nil {
			return "", fmt.Errorf("default chat versioner is nil")
		}
		return c.defaultEngine.ReadCandidateDiff(ctx, chatID, candidateID)
	}

	var sections []string
	for _, name := range names {
		diff, err := repos[name].ReadCandidateDiff(ctx, chatID, candidateID)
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

func (c *CompositeVersioner) Accept(ctx context.Context, chatID string, candidateID string, reason string) error {
	names, repos := c.snapshotRepos()
	if len(names) == 0 {
		if c.defaultEngine == nil {
			return fmt.Errorf("default chat versioner is nil")
		}
		return c.defaultEngine.Accept(ctx, chatID, candidateID, reason)
	}

	acceptedAny := false
	for _, name := range names {
		if _, diffErr := repos[name].ReadCandidateDiff(ctx, chatID, candidateID); diffErr != nil {
			continue
		}
		acceptedAny = true
		if err := repos[name].Accept(ctx, chatID, candidateID, reason); err != nil {
			return fmt.Errorf("accepting candidate %s in repo %s: %w", candidateID, name, err)
		}
	}
	if !acceptedAny {
		return fmt.Errorf("candidate %s not found in any mounted repository to accept", candidateID)
	}
	return nil
}

func (c *CompositeVersioner) Reject(ctx context.Context, chatID string, candidateID string, reason string) error {
	names, repos := c.snapshotRepos()
	if len(names) == 0 {
		if c.defaultEngine == nil {
			return fmt.Errorf("default chat versioner is nil")
		}
		return c.defaultEngine.Reject(ctx, chatID, candidateID, reason)
	}

	var errs []error
	for _, name := range names {
		if err := repos[name].Reject(ctx, chatID, candidateID, reason); err != nil {
			errs = append(errs, fmt.Errorf("rejecting candidate %s in repo %s: %w", candidateID, name, err))
		}
	}
	return errors.Join(errs...)
}

type compositeSandbox struct {
	mu            sync.Mutex
	workbenchRoot string
	stagingDir    string
	chatID        string
	candidateID   string
	repoNames     []string
	repos         map[string]workspace.ChatVersioner
	subSandboxes  map[string]workspace.CandidateSandbox
}

// routeRepoPath splits a workspace-relative path such as "go-server/src/main.go" into
// the mounted repository name ("go-server") and the repo-relative path ("src/main.go").
func (s *compositeSandbox) routeRepoPath(targetPath string) (repoName string, relPath string, err error) {
	if targetPath == "" {
		return "", "", fmt.Errorf("target path cannot be empty")
	}

	cleaned := filepath.Clean(targetPath)
	slash := filepath.ToSlash(cleaned)
	if filepath.IsAbs(cleaned) || strings.HasPrefix(slash, "/") || slash == "." || slash == ".." || strings.HasPrefix(slash, "../") {
		return "", "", fmt.Errorf("path %q escapes composite sandbox root", targetPath)
	}

	parts := strings.SplitN(slash, "/", 2)
	candidateRepo := parts[0]
	if _, ok := s.repos[candidateRepo]; !ok {
		return "", "", fmt.Errorf("path %q does not target a mounted repository (available: %s)", targetPath, strings.Join(s.repoNames, ", "))
	}

	if len(parts) == 1 {
		return candidateRepo, ".", nil
	}
	return candidateRepo, parts[1], nil
}

func (s *compositeSandbox) getOrSpawnSubSandbox(ctx context.Context, repoName string) (workspace.CandidateSandbox, error) {
	s.mu.Lock()
	if sb, ok := s.subSandboxes[repoName]; ok {
		s.mu.Unlock()
		return sb, nil
	}
	engine := s.repos[repoName]
	s.mu.Unlock()

	sb, err := engine.SpawnCandidateSandbox(ctx, s.chatID, s.candidateID)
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

	repoBase := filepath.Join(s.workbenchRoot, repoName)
	fullPath := filepath.Join(repoBase, filepath.FromSlash(relPath))
	rel, relErr := filepath.Rel(repoBase, fullPath)
	if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return fullPath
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

	repoBase := filepath.Join(s.workbenchRoot, repoName)
	fullPath := filepath.Join(repoBase, filepath.FromSlash(relPath))
	rel, relErr := filepath.Rel(repoBase, fullPath)
	if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("path %q escapes repository %s", targetPath, repoName)
	}
	return os.ReadFile(fullPath)
}

func (s *compositeSandbox) ExecuteCommand(ctx context.Context, command string, args ...string) (string, error) {
	s.mu.Lock()
	touched := make([]string, 0, len(s.subSandboxes))
	sandboxes := make(map[string]workspace.CandidateSandbox, len(s.subSandboxes))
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
				return "", fmt.Errorf("[%s] %w", name, err)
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
		return "", fmt.Errorf("exec %s failed: %w - %s", command, err, stderr.String())
	}
	return strings.TrimSpace(stdout.String()), nil
}

func (s *compositeSandbox) ApplyDraft(ctx context.Context, message string) error {
	s.mu.Lock()
	touched := make([]string, 0, len(s.subSandboxes))
	sandboxes := make(map[string]workspace.CandidateSandbox, len(s.subSandboxes))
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
	sandboxes := make(map[string]workspace.CandidateSandbox, len(s.subSandboxes))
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
	sandboxes := make(map[string]workspace.CandidateSandbox, len(s.subSandboxes))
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
