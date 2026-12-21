package plugin

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	pb "github.com/tinywideclouds.com/thinkspace/api/plugin/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/plugin/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var (
	_ workbench.WorkspaceFS         = (*WorkbenchClient)(nil)
	_ workbench.ScopedCommandRunner = (*WorkbenchClient)(nil)
	_ workbench.Versioner           = (*WorkbenchClient)(nil)
	_ workbench.MultiHeadInspector  = (*WorkbenchClient)(nil)
	_ workbench.HeadInspector       = (*WorkbenchClient)(nil)
	_ workbench.RepoMounter         = (*WorkbenchClient)(nil)
	_ workbench.Inspector           = (*WorkbenchClient)(nil)
)

// WorkbenchClient implements WorkspaceFS, Versioner, and Inspector for a single space
// over a gRPC connection to a containerized workbench daemon.
type WorkbenchClient struct {
	spaceID string
	fs      pb.WorkbenchFSServiceClient
	ctrl    pb.WorkbenchControlServiceClient
}

func NewWorkbenchClient(spaceID string, cc grpc.ClientConnInterface) *WorkbenchClient {
	return &WorkbenchClient{
		spaceID: strings.TrimSpace(spaceID),
		fs:      pb.NewWorkbenchFSServiceClient(cc),
		ctrl:    pb.NewWorkbenchControlServiceClient(cc),
	}
}

func (c *WorkbenchClient) SpaceID() string {
	if c == nil {
		return ""
	}
	return c.spaceID
}

func unwrapRPCError(err error) error {
	if err == nil {
		return nil
	}
	st, ok := status.FromError(err)
	if !ok {
		return err
	}
	switch st.Code() {
	case codes.NotFound:
		return fmt.Errorf("%w: %s", os.ErrNotExist, st.Message())
	case codes.Canceled:
		return context.Canceled
	case codes.DeadlineExceeded:
		return context.DeadlineExceeded
	default:
		return fmt.Errorf("%s", st.Message())
	}
}

// ResolvePath intentionally returns empty string on remote container workbenches so callers
// never treat container paths as host filesystem paths.
func (c *WorkbenchClient) ResolvePath(_ string) string {
	return ""
}

func (c *WorkbenchClient) ReadFile(ctx context.Context, path string) ([]byte, error) {
	if _, err := workbench.SanitizeRelativePath(path); err != nil {
		return nil, err
	}
	resp, err := c.fs.ReadFile(ctx, &pb.ReadFileRequest{
		SpaceId: c.spaceID,
		Path:    path,
	})
	if err != nil {
		return nil, unwrapRPCError(err)
	}
	return resp.GetContent(), nil
}

func (c *WorkbenchClient) WriteFile(ctx context.Context, path string, data []byte) error {
	if strings.HasSuffix(path, "/") {
		return fmt.Errorf("target path %q appears to be a directory, cannot write file", path)
	}
	if _, err := workbench.SanitizeRelativePath(path); err != nil {
		return err
	}
	_, err := c.fs.WriteFile(ctx, &pb.WriteFileRequest{
		SpaceId: c.spaceID,
		Path:    path,
		Content: data,
	})
	return unwrapRPCError(err)
}

func (c *WorkbenchClient) RemoveFile(ctx context.Context, path string) error {
	if strings.HasSuffix(path, "/") {
		return fmt.Errorf("target path %q appears to be a directory, cannot remove file", path)
	}
	if _, err := workbench.SanitizeRelativePath(path); err != nil {
		return err
	}
	_, err := c.fs.RemoveFile(ctx, &pb.RemoveFileRequest{
		SpaceId: c.spaceID,
		Path:    path,
	})
	return unwrapRPCError(err)
}

func (c *WorkbenchClient) MkdirAll(ctx context.Context, path string) error {
	trimmed := strings.TrimSpace(path)
	if trimmed != "" && trimmed != "." {
		if _, err := workbench.SanitizeRelativePath(trimmed); err != nil {
			return err
		}
	}
	_, err := c.fs.MkdirAll(ctx, &pb.MkdirAllRequest{
		SpaceId: c.spaceID,
		Path:    trimmed,
	})
	return unwrapRPCError(err)
}

func (c *WorkbenchClient) ListTree(ctx context.Context) ([]workbench.TreeEntry, error) {
	resp, err := c.fs.ListTree(ctx, &pb.ListTreeRequest{
		SpaceId: c.spaceID,
	})
	if err != nil {
		return nil, unwrapRPCError(err)
	}
	return facade.MapTreeEntriesFromProto(resp.GetEntries()), nil
}

func (c *WorkbenchClient) ExecuteCommand(ctx context.Context, command string, args ...string) (string, error) {
	return c.ExecuteCommandInDir(ctx, ".", command, args...)
}

func (c *WorkbenchClient) ExecuteCommandInDir(ctx context.Context, relDir string, command string, args ...string) (string, error) {
	resp, err := c.fs.ExecuteCommand(ctx, &pb.ExecuteCommandRequest{
		SpaceId: c.spaceID,
		RelDir:  relDir,
		Command: command,
		Args:    args,
	})
	if err != nil {
		return "", unwrapRPCError(err)
	}
	if resp.GetExitCode() != 0 || resp.GetError() != "" {
		return resp.GetOutput(), fmt.Errorf("%s", resp.GetError())
	}
	return resp.GetOutput(), nil
}

// --- Versioner & Head/Mount Extensions ---

func (c *WorkbenchClient) InitWorkbench(ctx context.Context, baseBranch string) error {
	_, err := c.ctrl.InitWorkbench(ctx, &pb.InitWorkbenchRequest{
		SpaceId:    c.spaceID,
		BaseBranch: baseBranch,
	})
	return unwrapRPCError(err)
}

func (c *WorkbenchClient) Snapshot(ctx context.Context, baseBranch string, message string) (string, error) {
	resp, err := c.ctrl.Snapshot(ctx, &pb.SnapshotRequest{
		SpaceId:    c.spaceID,
		BaseBranch: baseBranch,
		Message:    message,
	})
	if err != nil {
		return "", unwrapRPCError(err)
	}
	return resp.GetCommitSha(), nil
}

func (c *WorkbenchClient) SpawnCandidateSandbox(ctx context.Context, baseBranch string, candidateID string) (workbench.CandidateSandbox, error) {
	resp, err := c.ctrl.SpawnCandidateSandbox(ctx, &pb.SpawnSandboxRequest{
		SpaceId:     c.spaceID,
		BaseBranch:  baseBranch,
		CandidateId: candidateID,
	})
	if err != nil {
		return nil, unwrapRPCError(err)
	}
	return &remoteSandbox{
		spaceID:   c.spaceID,
		sandboxID: resp.GetSandboxId(),
		fs:        c.fs,
		ctrl:      c.ctrl,
	}, nil
}

func (c *WorkbenchClient) PreviewCandidate(ctx context.Context, baseBranch string, candidateID string) error {
	_, err := c.ctrl.PreviewCandidate(ctx, &pb.PreviewCandidateRequest{
		SpaceId:     c.spaceID,
		BaseBranch:  baseBranch,
		CandidateId: candidateID,
	})
	return unwrapRPCError(err)
}

func (c *WorkbenchClient) ReadCandidateDiff(ctx context.Context, baseBranch string, candidateID string) (string, error) {
	resp, err := c.ctrl.ReadCandidateDiff(ctx, &pb.ReadCandidateDiffRequest{
		SpaceId:     c.spaceID,
		BaseBranch:  baseBranch,
		CandidateId: candidateID,
	})
	if err != nil {
		return "", unwrapRPCError(err)
	}
	return resp.GetDiff(), nil
}

func (c *WorkbenchClient) Accept(ctx context.Context, baseBranch string, candidateID string, reason string) error {
	_, err := c.ctrl.Accept(ctx, &pb.ResolveCandidateRequest{
		SpaceId:     c.spaceID,
		BaseBranch:  baseBranch,
		CandidateId: candidateID,
		Reason:      reason,
	})
	return unwrapRPCError(err)
}

func (c *WorkbenchClient) Reject(ctx context.Context, baseBranch string, candidateID string, reason string) error {
	_, err := c.ctrl.Reject(ctx, &pb.ResolveCandidateRequest{
		SpaceId:     c.spaceID,
		BaseBranch:  baseBranch,
		CandidateId: candidateID,
		Reason:      reason,
	})
	return unwrapRPCError(err)
}

func (c *WorkbenchClient) Heads(ctx context.Context) (map[string]string, error) {
	resp, err := c.ctrl.Heads(ctx, &pb.HeadsRequest{SpaceId: c.spaceID})
	if err != nil {
		return nil, unwrapRPCError(err)
	}
	return resp.GetHeads(), nil
}

func (c *WorkbenchClient) Head(ctx context.Context) (string, error) {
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
	for k := range heads {
		names = append(names, k)
	}
	sort.Strings(names)
	pairs := make([]string, 0, len(names))
	for _, k := range names {
		pairs = append(pairs, fmt.Sprintf("%s=%s", k, heads[k]))
	}
	return strings.Join(pairs, "\n"), nil
}

func (c *WorkbenchClient) MountRepo(ctx context.Context, mount workbench.RepoMount) error {
	_, err := c.ctrl.MountRepo(ctx, &pb.MountRepoRequest{
		SpaceId: c.spaceID,
		Mount:   facade.MapRepoMountToProto(mount),
	})
	return unwrapRPCError(err)
}

// --- Inspector ---

func (c *WorkbenchClient) InspectWorkbench(ctx context.Context, baseBranch string) (workbench.Status, error) {
	resp, err := c.ctrl.InspectWorkbench(ctx, &pb.InspectWorkbenchRequest{
		SpaceId:    c.spaceID,
		BaseBranch: baseBranch,
	})
	if err != nil {
		return workbench.Status{}, unwrapRPCError(err)
	}
	return facade.MapWorkbenchStatusFromProto(resp.GetStatus()), nil
}

func (c *WorkbenchClient) ReadFileAtRef(ctx context.Context, baseBranch string, ref string, filePath string) ([]byte, error) {
	resp, err := c.ctrl.ReadFileAtRef(ctx, &pb.ReadFileAtRefRequest{
		SpaceId:    c.spaceID,
		BaseBranch: baseBranch,
		Ref:        ref,
		Path:       filePath,
	})
	if err != nil {
		return nil, unwrapRPCError(err)
	}
	return resp.GetContent(), nil
}

func (c *WorkbenchClient) ListTreeAtRef(ctx context.Context, baseBranch string, ref string) ([]workbench.TreeEntry, error) {
	resp, err := c.ctrl.ListTreeAtRef(ctx, &pb.ListTreeAtRefRequest{
		SpaceId:    c.spaceID,
		BaseBranch: baseBranch,
		Ref:        ref,
	})
	if err != nil {
		return nil, unwrapRPCError(err)
	}
	return facade.MapTreeEntriesFromProto(resp.GetEntries()), nil
}

// --- Remote CandidateSandbox ---

type remoteSandbox struct {
	spaceID   string
	sandboxID string
	fs        pb.WorkbenchFSServiceClient
	ctrl      pb.WorkbenchControlServiceClient
}

var (
	_ workbench.CandidateSandbox    = (*remoteSandbox)(nil)
	_ workbench.TreeLister          = (*remoteSandbox)(nil)
	_ workbench.ScopedCommandRunner = (*remoteSandbox)(nil)
)

// SandboxID exposes the remote sandbox handle so containerized ThinkState plugins sharing
// the workbench volume can run Verify directly inside the active sandbox directory.
func (s *remoteSandbox) SandboxID() string {
	return s.sandboxID
}

func (s *remoteSandbox) SpaceID() string {
	return s.spaceID
}

func (s *remoteSandbox) ResolvePath(_ string) string {
	return ""
}

func (s *remoteSandbox) ReadFile(ctx context.Context, path string) ([]byte, error) {
	if _, err := workbench.SanitizeRelativePath(path); err != nil {
		return nil, err
	}
	resp, err := s.fs.ReadFile(ctx, &pb.ReadFileRequest{
		SpaceId:   s.spaceID,
		SandboxId: s.sandboxID,
		Path:      path,
	})
	if err != nil {
		return nil, unwrapRPCError(err)
	}
	return resp.GetContent(), nil
}

func (s *remoteSandbox) WriteFile(ctx context.Context, path string, data []byte) error {
	if strings.HasSuffix(path, "/") {
		return fmt.Errorf("target path %q appears to be a directory, cannot write file", path)
	}
	if _, err := workbench.SanitizeRelativePath(path); err != nil {
		return err
	}
	_, err := s.fs.WriteFile(ctx, &pb.WriteFileRequest{
		SpaceId:   s.spaceID,
		SandboxId: s.sandboxID,
		Path:      path,
		Content:   data,
	})
	return unwrapRPCError(err)
}

func (s *remoteSandbox) RemoveFile(ctx context.Context, path string) error {
	if strings.HasSuffix(path, "/") {
		return fmt.Errorf("target path %q appears to be a directory, cannot remove file", path)
	}
	if _, err := workbench.SanitizeRelativePath(path); err != nil {
		return err
	}
	_, err := s.fs.RemoveFile(ctx, &pb.RemoveFileRequest{
		SpaceId:   s.spaceID,
		SandboxId: s.sandboxID,
		Path:      path,
	})
	return unwrapRPCError(err)
}

func (s *remoteSandbox) ListTree(ctx context.Context) ([]workbench.TreeEntry, error) {
	resp, err := s.fs.ListTree(ctx, &pb.ListTreeRequest{
		SpaceId:   s.spaceID,
		SandboxId: s.sandboxID,
	})
	if err != nil {
		return nil, unwrapRPCError(err)
	}
	return facade.MapTreeEntriesFromProto(resp.GetEntries()), nil
}

func (s *remoteSandbox) ExecuteCommand(ctx context.Context, command string, args ...string) (string, error) {
	return s.ExecuteCommandInDir(ctx, ".", command, args...)
}

func (s *remoteSandbox) ExecuteCommandInDir(ctx context.Context, relDir string, command string, args ...string) (string, error) {
	resp, err := s.fs.ExecuteCommand(ctx, &pb.ExecuteCommandRequest{
		SpaceId:   s.spaceID,
		SandboxId: s.sandboxID,
		RelDir:    relDir,
		Command:   command,
		Args:      args,
	})
	if err != nil {
		return "", unwrapRPCError(err)
	}
	if resp.GetExitCode() != 0 || resp.GetError() != "" {
		return resp.GetOutput(), fmt.Errorf("%s", resp.GetError())
	}
	return resp.GetOutput(), nil
}

func (s *remoteSandbox) ApplyDraft(ctx context.Context, message string) error {
	_, err := s.ctrl.ApplyDraft(ctx, &pb.ApplyDraftRequest{
		SpaceId:   s.spaceID,
		SandboxId: s.sandboxID,
		Message:   message,
	})
	return unwrapRPCError(err)
}

func (s *remoteSandbox) DeliverForReview(ctx context.Context) error {
	_, err := s.ctrl.DeliverForReview(ctx, &pb.DeliverSandboxRequest{
		SpaceId:   s.spaceID,
		SandboxId: s.sandboxID,
	})
	return unwrapRPCError(err)
}

func (s *remoteSandbox) TearDown(ctx context.Context) error {
	_, err := s.ctrl.TearDownSandbox(ctx, &pb.TearDownSandboxRequest{
		SpaceId:   s.spaceID,
		SandboxId: s.sandboxID,
	})
	return unwrapRPCError(err)
}
