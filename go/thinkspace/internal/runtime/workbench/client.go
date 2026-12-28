package workbench

import (
	"context"
	"fmt"
	"sort"
	"strings"

	pb "github.com/tinywideclouds.com/thinkspace/api/plugin/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/runtime/rpc"
	domainwb "github.com/tinywideclouds.com/thinkspace/internal/workbench"
	"google.golang.org/grpc"
)

var (
	_ domainwb.WorkspaceFS         = (*Client)(nil)
	_ domainwb.ScopedCommandRunner = (*Client)(nil)
	_ domainwb.Versioner           = (*Client)(nil)
	_ domainwb.MultiHeadInspector  = (*Client)(nil)
	_ domainwb.HeadInspector       = (*Client)(nil)
	_ domainwb.RepoMounter         = (*Client)(nil)
	_ domainwb.Inspector           = (*Client)(nil)
)

// Client implements WorkspaceFS, Versioner, and Inspector for a single space
// over a gRPC connection to a containerized workbench daemon.
type Client struct {
	spaceID string
	fs      pb.WorkbenchFSServiceClient
	ctrl    pb.WorkbenchControlServiceClient
}

func NewClient(spaceID string, cc grpc.ClientConnInterface) *Client {
	return &Client{
		spaceID: strings.TrimSpace(spaceID),
		fs:      pb.NewWorkbenchFSServiceClient(cc),
		ctrl:    pb.NewWorkbenchControlServiceClient(cc),
	}
}

func (c *Client) SpaceID() string {
	if c == nil {
		return ""
	}
	return c.spaceID
}

// ResolvePath intentionally returns empty string on remote container workbenches so callers
// do not treat container paths as host filesystem paths.
func (c *Client) ResolvePath(_ string) string {
	return ""
}

func (c *Client) ReadFile(ctx context.Context, path string) ([]byte, error) {
	if _, err := domainwb.SanitizeRelativePath(path); err != nil {
		return nil, err
	}
	resp, err := c.fs.ReadFile(ctx, &pb.ReadFileRequest{
		SpaceId: c.spaceID,
		Path:    path,
	})
	if err != nil {
		return nil, rpc.UnwrapRPCError(err)
	}
	return resp.GetContent(), nil
}

func (c *Client) WriteFile(ctx context.Context, path string, data []byte) error {
	if strings.HasSuffix(path, "/") {
		return fmt.Errorf("target path %q appears to be a directory, cannot write file", path)
	}
	if _, err := domainwb.SanitizeRelativePath(path); err != nil {
		return err
	}
	_, err := c.fs.WriteFile(ctx, &pb.WriteFileRequest{
		SpaceId: c.spaceID,
		Path:    path,
		Content: data,
	})
	return rpc.UnwrapRPCError(err)
}

func (c *Client) RemoveFile(ctx context.Context, path string) error {
	if strings.HasSuffix(path, "/") {
		return fmt.Errorf("target path %q appears to be a directory, cannot remove file", path)
	}
	if _, err := domainwb.SanitizeRelativePath(path); err != nil {
		return err
	}
	_, err := c.fs.RemoveFile(ctx, &pb.RemoveFileRequest{
		SpaceId: c.spaceID,
		Path:    path,
	})
	return rpc.UnwrapRPCError(err)
}

func (c *Client) MkdirAll(ctx context.Context, path string) error {
	trimmed := strings.TrimSpace(path)
	if trimmed != "" && trimmed != "." {
		if _, err := domainwb.SanitizeRelativePath(trimmed); err != nil {
			return err
		}
	}
	_, err := c.fs.MkdirAll(ctx, &pb.MkdirAllRequest{
		SpaceId: c.spaceID,
		Path:    trimmed,
	})
	return rpc.UnwrapRPCError(err)
}

func (c *Client) ListTree(ctx context.Context) ([]domainwb.TreeEntry, error) {
	resp, err := c.fs.ListTree(ctx, &pb.ListTreeRequest{
		SpaceId: c.spaceID,
	})
	if err != nil {
		return nil, rpc.UnwrapRPCError(err)
	}
	return mapTreeEntriesFromProto(resp.GetEntries()), nil
}

func (c *Client) ExecuteCommand(ctx context.Context, command string, args ...string) (string, error) {
	return c.ExecuteCommandInDir(ctx, ".", command, args...)
}

func (c *Client) ExecuteCommandInDir(ctx context.Context, relDir string, command string, args ...string) (string, error) {
	resp, err := c.fs.ExecuteCommand(ctx, &pb.ExecuteCommandRequest{
		SpaceId: c.spaceID,
		RelDir:  relDir,
		Command: command,
		Args:    args,
	})
	if err != nil {
		return "", rpc.UnwrapRPCError(err)
	}
	if resp.GetExitCode() != 0 || resp.GetError() != "" {
		return resp.GetOutput(), fmt.Errorf("%s", resp.GetError())
	}
	return resp.GetOutput(), nil
}

// --- Versioner & Head/Mount Extensions ---

func (c *Client) InitWorkbench(ctx context.Context, baseBranch string) error {
	_, err := c.ctrl.InitWorkbench(ctx, &pb.InitWorkbenchRequest{
		SpaceId:    c.spaceID,
		BaseBranch: baseBranch,
	})
	return rpc.UnwrapRPCError(err)
}

func (c *Client) Snapshot(ctx context.Context, baseBranch string, message string) (string, error) {
	resp, err := c.ctrl.Snapshot(ctx, &pb.SnapshotRequest{
		SpaceId:    c.spaceID,
		BaseBranch: baseBranch,
		Message:    message,
	})
	if err != nil {
		return "", rpc.UnwrapRPCError(err)
	}
	return resp.GetCommitSha(), nil
}

func (c *Client) SpawnCandidateSandbox(ctx context.Context, baseBranch string, candidateID string) (domainwb.CandidateSandbox, error) {
	resp, err := c.ctrl.SpawnCandidateSandbox(ctx, &pb.SpawnSandboxRequest{
		SpaceId:     c.spaceID,
		BaseBranch:  baseBranch,
		CandidateId: candidateID,
	})
	if err != nil {
		return nil, rpc.UnwrapRPCError(err)
	}
	return &remoteSandbox{
		spaceID:   c.spaceID,
		sandboxID: resp.GetSandboxId(),
		fs:        c.fs,
		ctrl:      c.ctrl,
	}, nil
}

func (c *Client) PreviewCandidate(ctx context.Context, baseBranch string, candidateID string) error {
	_, err := c.ctrl.PreviewCandidate(ctx, &pb.PreviewCandidateRequest{
		SpaceId:     c.spaceID,
		BaseBranch:  baseBranch,
		CandidateId: candidateID,
	})
	return rpc.UnwrapRPCError(err)
}

func (c *Client) ReadCandidateDiff(ctx context.Context, baseBranch string, candidateID string) (string, error) {
	resp, err := c.ctrl.ReadCandidateDiff(ctx, &pb.ReadCandidateDiffRequest{
		SpaceId:     c.spaceID,
		BaseBranch:  baseBranch,
		CandidateId: candidateID,
	})
	if err != nil {
		return "", rpc.UnwrapRPCError(err)
	}
	return resp.GetDiff(), nil
}

func (c *Client) Accept(ctx context.Context, baseBranch string, candidateID string, reason string) error {
	_, err := c.ctrl.Accept(ctx, &pb.ResolveCandidateRequest{
		SpaceId:     c.spaceID,
		BaseBranch:  baseBranch,
		CandidateId: candidateID,
		Reason:      reason,
	})
	return rpc.UnwrapRPCError(err)
}

func (c *Client) Reject(ctx context.Context, baseBranch string, candidateID string, reason string) error {
	_, err := c.ctrl.Reject(ctx, &pb.ResolveCandidateRequest{
		SpaceId:     c.spaceID,
		BaseBranch:  baseBranch,
		CandidateId: candidateID,
		Reason:      reason,
	})
	return rpc.UnwrapRPCError(err)
}

func (c *Client) Heads(ctx context.Context) (map[string]string, error) {
	resp, err := c.ctrl.Heads(ctx, &pb.HeadsRequest{SpaceId: c.spaceID})
	if err != nil {
		return nil, rpc.UnwrapRPCError(err)
	}
	return resp.GetHeads(), nil
}

func (c *Client) Head(ctx context.Context) (string, error) {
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

func (c *Client) MountRepo(ctx context.Context, mount domainwb.RepoMount) error {
	_, err := c.ctrl.MountRepo(ctx, &pb.MountRepoRequest{
		SpaceId: c.spaceID,
		Mount:   mapRepoMountToProto(mount),
	})
	return rpc.UnwrapRPCError(err)
}

// --- Inspector ---

func (c *Client) InspectWorkbench(ctx context.Context, baseBranch string) (domainwb.Status, error) {
	resp, err := c.ctrl.InspectWorkbench(ctx, &pb.InspectWorkbenchRequest{
		SpaceId:    c.spaceID,
		BaseBranch: baseBranch,
	})
	if err != nil {
		return domainwb.Status{}, rpc.UnwrapRPCError(err)
	}
	return mapWorkbenchStatusFromProto(resp.GetStatus()), nil
}

func (c *Client) ReadFileAtRef(ctx context.Context, baseBranch string, ref string, filePath string) ([]byte, error) {
	resp, err := c.ctrl.ReadFileAtRef(ctx, &pb.ReadFileAtRefRequest{
		SpaceId:    c.spaceID,
		BaseBranch: baseBranch,
		Ref:        ref,
		Path:       filePath,
	})
	if err != nil {
		return nil, rpc.UnwrapRPCError(err)
	}
	return resp.GetContent(), nil
}

func (c *Client) ListTreeAtRef(ctx context.Context, baseBranch string, ref string) ([]domainwb.TreeEntry, error) {
	resp, err := c.ctrl.ListTreeAtRef(ctx, &pb.ListTreeAtRefRequest{
		SpaceId:    c.spaceID,
		BaseBranch: baseBranch,
		Ref:        ref,
	})
	if err != nil {
		return nil, rpc.UnwrapRPCError(err)
	}
	return mapTreeEntriesFromProto(resp.GetEntries()), nil
}

// --- Remote CandidateSandbox ---

type remoteSandbox struct {
	spaceID   string
	sandboxID string
	fs        pb.WorkbenchFSServiceClient
	ctrl      pb.WorkbenchControlServiceClient
}

var (
	_ domainwb.CandidateSandbox    = (*remoteSandbox)(nil)
	_ domainwb.TreeLister          = (*remoteSandbox)(nil)
	_ domainwb.ScopedCommandRunner = (*remoteSandbox)(nil)
)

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
	if _, err := domainwb.SanitizeRelativePath(path); err != nil {
		return nil, err
	}
	resp, err := s.fs.ReadFile(ctx, &pb.ReadFileRequest{
		SpaceId:   s.spaceID,
		SandboxId: s.sandboxID,
		Path:      path,
	})
	if err != nil {
		return nil, rpc.UnwrapRPCError(err)
	}
	return resp.GetContent(), nil
}

func (s *remoteSandbox) WriteFile(ctx context.Context, path string, data []byte) error {
	if strings.HasSuffix(path, "/") {
		return fmt.Errorf("target path %q appears to be a directory, cannot write file", path)
	}
	if _, err := domainwb.SanitizeRelativePath(path); err != nil {
		return err
	}
	_, err := s.fs.WriteFile(ctx, &pb.WriteFileRequest{
		SpaceId:   s.spaceID,
		SandboxId: s.sandboxID,
		Path:      path,
		Content:   data,
	})
	return rpc.UnwrapRPCError(err)
}

func (s *remoteSandbox) RemoveFile(ctx context.Context, path string) error {
	if strings.HasSuffix(path, "/") {
		return fmt.Errorf("target path %q appears to be a directory, cannot remove file", path)
	}
	if _, err := domainwb.SanitizeRelativePath(path); err != nil {
		return err
	}
	_, err := s.fs.RemoveFile(ctx, &pb.RemoveFileRequest{
		SpaceId:   s.spaceID,
		SandboxId: s.sandboxID,
		Path:      path,
	})
	return rpc.UnwrapRPCError(err)
}

func (s *remoteSandbox) ListTree(ctx context.Context) ([]domainwb.TreeEntry, error) {
	resp, err := s.fs.ListTree(ctx, &pb.ListTreeRequest{
		SpaceId:   s.spaceID,
		SandboxId: s.sandboxID,
	})
	if err != nil {
		return nil, rpc.UnwrapRPCError(err)
	}
	return mapTreeEntriesFromProto(resp.GetEntries()), nil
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
		return "", rpc.UnwrapRPCError(err)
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
	return rpc.UnwrapRPCError(err)
}

func (s *remoteSandbox) DeliverForReview(ctx context.Context) error {
	_, err := s.ctrl.DeliverForReview(ctx, &pb.DeliverSandboxRequest{
		SpaceId:   s.spaceID,
		SandboxId: s.sandboxID,
	})
	return rpc.UnwrapRPCError(err)
}

func (s *remoteSandbox) TearDown(ctx context.Context) error {
	_, err := s.ctrl.TearDownSandbox(ctx, &pb.TearDownSandboxRequest{
		SpaceId:   s.spaceID,
		SandboxId: s.sandboxID,
	})
	return rpc.UnwrapRPCError(err)
}