package workbench

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	domainwb "github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

var (
	_ domainwb.WorkspaceFS         = (*Router)(nil)
	_ domainwb.ScopedCommandRunner = (*Router)(nil)
	_ domainwb.Versioner           = (*Router)(nil)
	_ domainwb.MultiHeadInspector  = (*Router)(nil)
	_ domainwb.HeadInspector       = (*Router)(nil)
	_ domainwb.RepoMounter         = (*Router)(nil)
	_ domainwb.Inspector           = (*Router)(nil)
)

// RemoteResolver returns a connected *Client when the space currently
// requires a containerized workbench, or (nil, nil) when operating in local host mode.
type RemoteResolver func(ctx context.Context) (*Client, error)

func isIgnoredHydrationPath(rawPath string) bool {
	clean := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(rawPath)), "./")
	if clean == "" || clean == "." {
		return true
	}
	for _, seg := range strings.Split(clean, "/") {
		switch seg {
		case "", ".git", ".nx", ".angular", "chats", "node_modules", "dist", "coverage", "vendor":
			return true
		}
		if strings.HasPrefix(seg, ".") && seg != ".browserslistrc" {
			return true
		}
	}
	return false
}

// Router dynamically delegates WorkspaceFS, Versioner, Inspector, HeadInspector,
// MultiHeadInspector, and RepoMounter calls to either a containerized *Client or
// local host backends, enabling zero-Docker startup in `intake`/`concept`/Safe Local mode
// and hydration into the container volume when promoted to `runtime: container`.
type Router struct {
	localFS        domainwb.WorkspaceFS
	localVersioner domainwb.Versioner
	localInspector domainwb.Inspector
	resolveRemote  RemoteResolver

	mu             sync.Mutex
	initedBranches map[string]bool
}

func NewRouter(
	localFS domainwb.WorkspaceFS,
	localVersioner domainwb.Versioner,
	localInspector domainwb.Inspector,
	resolveRemote RemoteResolver,
) *Router {
	return &Router{
		localFS:        localFS,
		localVersioner: localVersioner,
		localInspector: localInspector,
		resolveRemote:  resolveRemote,
		initedBranches: make(map[string]bool),
	}
}

func (r *Router) remote(ctx context.Context) (*Client, error) {
	if r == nil || r.resolveRemote == nil {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return r.resolveRemote(ctx)
}

func hasVisibleFiles(entries []domainwb.TreeEntry) bool {
	for _, entry := range entries {
		if !entry.IsDir && !isIgnoredHydrationPath(entry.Path) {
			return true
		}
	}
	return false
}

func (r *Router) hydrateRemoteFromLocalIfEmpty(
	ctx context.Context,
	cli *Client,
	branch string,
) error {
	if r.localFS == nil {
		return nil
	}
	remoteEntries, err := cli.ListTree(ctx)
	if err == nil && hasVisibleFiles(remoteEntries) {
		return nil
	}

	localEntries, localErr := r.localFS.ListTree(ctx)
	if localErr != nil || !hasVisibleFiles(localEntries) {
		return nil
	}

	copied := 0
	for _, entry := range localEntries {
		if entry.IsDir || isIgnoredHydrationPath(entry.Path) {
			continue
		}
		data, readErr := r.localFS.ReadFile(ctx, entry.Path)
		if readErr != nil {
			continue
		}
		if writeErr := cli.WriteFile(ctx, entry.Path, data); writeErr != nil {
			return fmt.Errorf("hydrating local file %q into container workbench: %w", entry.Path, writeErr)
		}
		copied++
	}
	if copied > 0 {
		if _, snapErr := cli.Snapshot(ctx, branch, "chore: sync local workbench to container"); snapErr != nil {
			return fmt.Errorf("snapshotting hydrated container workbench: %w", snapErr)
		}
	}
	return nil
}

func (r *Router) ensureRemoteBranch(ctx context.Context, cli *Client, baseBranch string) error {
	branch := baseBranch
	if branch == "" {
		branch = "main"
	}
	r.mu.Lock()
	if r.initedBranches[branch] {
		r.mu.Unlock()
		return nil
	}
	r.mu.Unlock()

	if err := cli.InitWorkbench(ctx, branch); err != nil {
		return err
	}
	if err := r.hydrateRemoteFromLocalIfEmpty(ctx, cli, branch); err != nil {
		return err
	}

	r.mu.Lock()
	r.initedBranches[branch] = true
	r.mu.Unlock()
	return nil
}

// SpaceID returns the remote container space identifier ONLY when container mode is active,
// returning "" in local mode so ThinkState clients know whether /workspace is mounted.
func (r *Router) SpaceID() string {
	cli, err := r.remote(context.Background())
	if err != nil || cli == nil {
		return ""
	}
	return cli.SpaceID()
}

// --- domainwb.WorkspaceFS ---

func (r *Router) ResolvePath(path string) string {
	if cli, err := r.remote(context.Background()); err == nil && cli != nil {
		return ""
	}
	if r.localFS == nil {
		return ""
	}
	return r.localFS.ResolvePath(path)
}

func (r *Router) ReadFile(ctx context.Context, path string) ([]byte, error) {
	cli, err := r.remote(ctx)
	if err != nil {
		return nil, err
	}
	if cli != nil {
		if initErr := r.ensureRemoteBranch(ctx, cli, "main"); initErr != nil {
			return nil, initErr
		}
		return cli.ReadFile(ctx, path)
	}
	if r.localFS == nil {
		return nil, fmt.Errorf("local workspace filesystem is nil")
	}
	return r.localFS.ReadFile(ctx, path)
}

func (r *Router) WriteFile(ctx context.Context, path string, data []byte) error {
	cli, err := r.remote(ctx)
	if err != nil {
		return err
	}
	if cli != nil {
		if initErr := r.ensureRemoteBranch(ctx, cli, "main"); initErr != nil {
			return initErr
		}
		return cli.WriteFile(ctx, path, data)
	}
	if r.localFS == nil {
		return fmt.Errorf("local workspace filesystem is nil")
	}
	return r.localFS.WriteFile(ctx, path, data)
}

func (r *Router) RemoveFile(ctx context.Context, path string) error {
	cli, err := r.remote(ctx)
	if err != nil {
		return err
	}
	if cli != nil {
		if initErr := r.ensureRemoteBranch(ctx, cli, "main"); initErr != nil {
			return initErr
		}
		return cli.RemoveFile(ctx, path)
	}
	if r.localFS == nil {
		return fmt.Errorf("local workspace filesystem is nil")
	}
	return r.localFS.RemoveFile(ctx, path)
}

func (r *Router) MkdirAll(ctx context.Context, path string) error {
	cli, err := r.remote(ctx)
	if err != nil {
		return err
	}
	if cli != nil {
		if initErr := r.ensureRemoteBranch(ctx, cli, "main"); initErr != nil {
			return initErr
		}
		return cli.MkdirAll(ctx, path)
	}
	if r.localFS == nil {
		return fmt.Errorf("local workspace filesystem is nil")
	}
	return r.localFS.MkdirAll(ctx, path)
}

func (r *Router) ListTree(ctx context.Context) ([]domainwb.TreeEntry, error) {
	cli, err := r.remote(ctx)
	if err != nil {
		return nil, err
	}
	if cli != nil {
		if initErr := r.ensureRemoteBranch(ctx, cli, "main"); initErr != nil {
			return nil, initErr
		}
		return cli.ListTree(ctx)
	}
	if r.localFS == nil {
		return []domainwb.TreeEntry{}, nil
	}
	return r.localFS.ListTree(ctx)
}

// --- domainwb.ScopedCommandRunner & CommandRunner ---

func (r *Router) ExecuteCommand(ctx context.Context, command string, args ...string) (string, error) {
	return r.ExecuteCommandInDir(ctx, ".", command, args...)
}

func (r *Router) ExecuteCommandInDir(ctx context.Context, relDir string, command string, args ...string) (string, error) {
	cli, err := r.remote(ctx)
	if err != nil {
		return "", err
	}
	if cli != nil {
		if initErr := r.ensureRemoteBranch(ctx, cli, "main"); initErr != nil {
			return "", initErr
		}
		return cli.ExecuteCommandInDir(ctx, relDir, command, args...)
	}
	if scoped, ok := r.localFS.(domainwb.ScopedCommandRunner); ok {
		return scoped.ExecuteCommandInDir(ctx, relDir, command, args...)
	}
	if runner, ok := r.localFS.(domainwb.CommandRunner); ok && (relDir == "" || relDir == ".") {
		return runner.ExecuteCommand(ctx, command, args...)
	}
	return "", fmt.Errorf("local workspace filesystem does not implement ScopedCommandRunner")
}

// --- domainwb.Versioner, MultiHeadInspector, HeadInspector & RepoMounter ---

func (r *Router) InitWorkbench(ctx context.Context, baseBranch string) error {
	cli, err := r.remote(ctx)
	if err != nil {
		return err
	}
	if cli != nil {
		return r.ensureRemoteBranch(ctx, cli, baseBranch)
	}
	if r.localVersioner == nil {
		return fmt.Errorf("local workbench versioner is nil")
	}
	return r.localVersioner.InitWorkbench(ctx, baseBranch)
}

func (r *Router) Snapshot(ctx context.Context, baseBranch string, message string) (string, error) {
	cli, err := r.remote(ctx)
	if err != nil {
		return "", err
	}
	if cli != nil {
		if initErr := r.ensureRemoteBranch(ctx, cli, baseBranch); initErr != nil {
			return "", initErr
		}
		return cli.Snapshot(ctx, baseBranch, message)
	}
	if r.localVersioner == nil {
		return "", fmt.Errorf("local workbench versioner is nil")
	}
	return r.localVersioner.Snapshot(ctx, baseBranch, message)
}

func (r *Router) SpawnCandidateSandbox(ctx context.Context, baseBranch string, candidateID string) (domainwb.CandidateSandbox, error) {
	cli, err := r.remote(ctx)
	if err != nil {
		return nil, err
	}
	if cli != nil {
		if initErr := r.ensureRemoteBranch(ctx, cli, baseBranch); initErr != nil {
			return nil, initErr
		}
		return cli.SpawnCandidateSandbox(ctx, baseBranch, candidateID)
	}
	if r.localVersioner == nil {
		return nil, fmt.Errorf("local workbench versioner is nil")
	}
	return r.localVersioner.SpawnCandidateSandbox(ctx, baseBranch, candidateID)
}

func (r *Router) PreviewCandidate(ctx context.Context, baseBranch string, candidateID string) error {
	cli, err := r.remote(ctx)
	if err != nil {
		return err
	}
	if cli != nil {
		return cli.PreviewCandidate(ctx, baseBranch, candidateID)
	}
	if r.localVersioner == nil {
		return fmt.Errorf("local workbench versioner is nil")
	}
	return r.localVersioner.PreviewCandidate(ctx, baseBranch, candidateID)
}

func (r *Router) Accept(ctx context.Context, baseBranch string, candidateID string, reason string) error {
	cli, err := r.remote(ctx)
	if err != nil {
		return err
	}
	if cli != nil {
		return cli.Accept(ctx, baseBranch, candidateID, reason)
	}
	if r.localVersioner == nil {
		return fmt.Errorf("local workbench versioner is nil")
	}
	return r.localVersioner.Accept(ctx, baseBranch, candidateID, reason)
}

func (r *Router) Reject(ctx context.Context, baseBranch string, candidateID string, reason string) error {
	cli, err := r.remote(ctx)
	if err != nil {
		return err
	}
	if cli != nil {
		return cli.Reject(ctx, baseBranch, candidateID, reason)
	}
	if r.localVersioner == nil {
		return fmt.Errorf("local workbench versioner is nil")
	}
	return r.localVersioner.Reject(ctx, baseBranch, candidateID, reason)
}

func (r *Router) ReadCandidateDiff(ctx context.Context, baseBranch string, candidateID string) (string, error) {
	cli, err := r.remote(ctx)
	if err != nil {
		return "", err
	}
	if cli != nil {
		return cli.ReadCandidateDiff(ctx, baseBranch, candidateID)
	}
	if r.localVersioner == nil {
		return "", fmt.Errorf("local workbench versioner is nil")
	}
	return r.localVersioner.ReadCandidateDiff(ctx, baseBranch, candidateID)
}

func (r *Router) Heads(ctx context.Context) (map[string]string, error) {
	cli, err := r.remote(ctx)
	if err != nil {
		return nil, err
	}
	if cli != nil {
		if initErr := r.ensureRemoteBranch(ctx, cli, "main"); initErr != nil {
			return nil, initErr
		}
		return cli.Heads(ctx)
	}
	if multi, ok := r.localVersioner.(domainwb.MultiHeadInspector); ok {
		return multi.Heads(ctx)
	}
	if hi, ok := r.localVersioner.(domainwb.HeadInspector); ok {
		sha, hErr := hi.Head(ctx)
		if hErr != nil || sha == "" {
			return nil, hErr
		}
		return map[string]string{"workbench": sha}, nil
	}
	return nil, nil
}

func (r *Router) Head(ctx context.Context) (string, error) {
	cli, err := r.remote(ctx)
	if err != nil {
		return "", err
	}
	if cli != nil {
		if initErr := r.ensureRemoteBranch(ctx, cli, "main"); initErr != nil {
			return "", initErr
		}
		return cli.Head(ctx)
	}
	if hi, ok := r.localVersioner.(domainwb.HeadInspector); ok {
		return hi.Head(ctx)
	}
	return "", nil
}

func (r *Router) MountRepo(ctx context.Context, mount domainwb.RepoMount) error {
	cli, err := r.remote(ctx)
	if err != nil {
		return err
	}
	if cli != nil {
		return cli.MountRepo(ctx, mount)
	}
	if mounter, ok := r.localVersioner.(domainwb.RepoMounter); ok {
		return mounter.MountRepo(ctx, mount)
	}
	return nil
}

// --- domainwb.Inspector ---

func (r *Router) InspectWorkbench(ctx context.Context, baseBranch string) (domainwb.Status, error) {
	cli, err := r.remote(ctx)
	if err != nil {
		return domainwb.Status{}, err
	}
	if cli != nil {
		if initErr := r.ensureRemoteBranch(ctx, cli, baseBranch); initErr != nil {
			return domainwb.Status{}, initErr
		}
		return cli.InspectWorkbench(ctx, baseBranch)
	}
	if r.localInspector == nil {
		return domainwb.Status{BaseBranch: baseBranch, CurrentRef: baseBranch}, nil
	}
	return r.localInspector.InspectWorkbench(ctx, baseBranch)
}

func (r *Router) ReadFileAtRef(ctx context.Context, baseBranch string, ref string, path string) ([]byte, error) {
	cli, err := r.remote(ctx)
	if err != nil {
		return nil, err
	}
	if cli != nil {
		if initErr := r.ensureRemoteBranch(ctx, cli, baseBranch); initErr != nil {
			return nil, initErr
		}
		return cli.ReadFileAtRef(ctx, baseBranch, ref, path)
	}
	if r.localInspector == nil {
		return nil, fmt.Errorf("local workbench inspector is nil")
	}
	return r.localInspector.ReadFileAtRef(ctx, baseBranch, ref, path)
}

func (r *Router) ListTreeAtRef(ctx context.Context, baseBranch string, ref string) ([]domainwb.TreeEntry, error) {
	cli, err := r.remote(ctx)
	if err != nil {
		return nil, err
	}
	if cli != nil {
		if initErr := r.ensureRemoteBranch(ctx, cli, baseBranch); initErr != nil {
			return nil, initErr
		}
		return cli.ListTreeAtRef(ctx, baseBranch, ref)
	}
	if r.localInspector == nil {
		return []domainwb.TreeEntry{}, nil
	}
	return r.localInspector.ListTreeAtRef(ctx, baseBranch, ref)
}