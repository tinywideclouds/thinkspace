package plugin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	pb "github.com/tinywideclouds.com/thinkspace/api/plugin/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/plugin/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// SpaceWorkbenchBackend groups the local filesystem and VCS implementations for a single space
// inside a containerized workbench daemon (such as ts-workbenchd).
type SpaceWorkbenchBackend struct {
	FS        workbench.WorkspaceFS
	Versioner workbench.Versioner
	Inspector workbench.Inspector
	Cloner    workbench.RepoCloner
	RootDir   string
}

// SpaceBackendResolver resolves or lazily initializes the SpaceWorkbenchBackend for spaceID.
type SpaceBackendResolver func(spaceID string) (*SpaceWorkbenchBackend, error)

// WorkbenchServer implements pb.WorkbenchFSServiceServer and pb.WorkbenchControlServiceServer.
type WorkbenchServer struct {
	pb.UnimplementedWorkbenchFSServiceServer
	pb.UnimplementedWorkbenchControlServiceServer

	resolver  SpaceBackendResolver
	mu        sync.RWMutex
	sandboxes map[string]workbench.CandidateSandbox
}

func NewWorkbenchServer(resolver SpaceBackendResolver) *WorkbenchServer {
	return &WorkbenchServer{
		resolver:  resolver,
		sandboxes: make(map[string]workbench.CandidateSandbox),
	}
}

func (s *WorkbenchServer) Register(registrar grpc.ServiceRegistrar) {
	pb.RegisterWorkbenchFSServiceServer(registrar, s)
	pb.RegisterWorkbenchControlServiceServer(registrar, s)
}

func sandboxKey(spaceID, sandboxID string) string {
	return strings.TrimSpace(spaceID) + ":" + strings.TrimSpace(sandboxID)
}

func validateMountName(name string) (string, error) {
	clean := strings.TrimSpace(name)
	if clean == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, ".") || strings.ContainsAny(clean, `/\`) {
		return "", status.Errorf(codes.InvalidArgument, "invalid repository mount name %q", name)
	}
	return clean, nil
}

func mapFSErrorToStatus(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return status.Error(codes.NotFound, err.Error())
	}
	if errors.Is(err, context.Canceled) {
		return status.Error(codes.Canceled, err.Error())
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return status.Error(codes.DeadlineExceeded, err.Error())
	}
	return status.Error(codes.InvalidArgument, err.Error())
}

func (s *WorkbenchServer) resolveBackend(spaceID string) (*SpaceWorkbenchBackend, error) {
	if s.resolver == nil {
		return nil, status.Error(codes.Internal, "space backend resolver is not configured")
	}
	b, err := s.resolver(strings.TrimSpace(spaceID))
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	if b == nil {
		return nil, status.Errorf(codes.NotFound, "space %q backend not found", spaceID)
	}
	return b, nil
}

func (s *WorkbenchServer) getSandbox(spaceID, sandboxID string) (workbench.CandidateSandbox, error) {
	s.mu.RLock()
	sb, ok := s.sandboxes[sandboxKey(spaceID, sandboxID)]
	s.mu.RUnlock()
	if !ok || sb == nil {
		return nil, status.Errorf(codes.NotFound, "sandbox %q not found in space %q", sandboxID, spaceID)
	}
	return sb, nil
}

// Sandbox resolves an active CandidateSandbox for co-located ThinkStateServer instances.
func (s *WorkbenchServer) Sandbox(spaceID, sandboxID string) (workbench.CandidateSandbox, error) {
	return s.getSandbox(spaceID, sandboxID)
}

// --- WorkbenchFSService ---

func (s *WorkbenchServer) ReadFile(ctx context.Context, req *pb.ReadFileRequest) (*pb.ReadFileResponse, error) {
	if strings.TrimSpace(req.GetSandboxId()) != "" {
		sb, err := s.getSandbox(req.GetSpaceId(), req.GetSandboxId())
		if err != nil {
			return nil, err
		}
		data, readErr := sb.ReadFile(ctx, req.GetPath())
		if readErr != nil {
			return nil, mapFSErrorToStatus(readErr)
		}
		return &pb.ReadFileResponse{Content: data}, nil
	}

	b, err := s.resolveBackend(req.GetSpaceId())
	if err != nil {
		return nil, err
	}
	if b.FS == nil {
		return nil, status.Error(codes.FailedPrecondition, "workspace filesystem is not configured")
	}
	data, readErr := b.FS.ReadFile(ctx, req.GetPath())
	if readErr != nil {
		return nil, mapFSErrorToStatus(readErr)
	}
	return &pb.ReadFileResponse{Content: data}, nil
}

func (s *WorkbenchServer) WriteFile(ctx context.Context, req *pb.WriteFileRequest) (*pb.WriteFileResponse, error) {
	if strings.TrimSpace(req.GetSandboxId()) != "" {
		sb, err := s.getSandbox(req.GetSpaceId(), req.GetSandboxId())
		if err != nil {
			return nil, err
		}
		if writeErr := sb.WriteFile(ctx, req.GetPath(), req.GetContent()); writeErr != nil {
			return nil, mapFSErrorToStatus(writeErr)
		}
		return &pb.WriteFileResponse{}, nil
	}

	b, err := s.resolveBackend(req.GetSpaceId())
	if err != nil {
		return nil, err
	}
	if b.FS == nil {
		return nil, status.Error(codes.FailedPrecondition, "workspace filesystem is not configured")
	}
	if writeErr := b.FS.WriteFile(ctx, req.GetPath(), req.GetContent()); writeErr != nil {
		return nil, mapFSErrorToStatus(writeErr)
	}
	return &pb.WriteFileResponse{}, nil
}

func (s *WorkbenchServer) RemoveFile(ctx context.Context, req *pb.RemoveFileRequest) (*pb.RemoveFileResponse, error) {
	if strings.TrimSpace(req.GetSandboxId()) != "" {
		sb, err := s.getSandbox(req.GetSpaceId(), req.GetSandboxId())
		if err != nil {
			return nil, err
		}
		if rmErr := sb.RemoveFile(ctx, req.GetPath()); rmErr != nil {
			return nil, mapFSErrorToStatus(rmErr)
		}
		return &pb.RemoveFileResponse{}, nil
	}

	b, err := s.resolveBackend(req.GetSpaceId())
	if err != nil {
		return nil, err
	}
	if b.FS == nil {
		return nil, status.Error(codes.FailedPrecondition, "workspace filesystem is not configured")
	}
	if rmErr := b.FS.RemoveFile(ctx, req.GetPath()); rmErr != nil {
		return nil, mapFSErrorToStatus(rmErr)
	}
	return &pb.RemoveFileResponse{}, nil
}

func (s *WorkbenchServer) MkdirAll(ctx context.Context, req *pb.MkdirAllRequest) (*pb.MkdirAllResponse, error) {
	if strings.TrimSpace(req.GetSandboxId()) != "" {
		sb, err := s.getSandbox(req.GetSpaceId(), req.GetSandboxId())
		if err != nil {
			return nil, err
		}
		if ws, ok := sb.(interface {
			MkdirAll(ctx context.Context, path string) error
		}); ok {
			if mkErr := ws.MkdirAll(ctx, req.GetPath()); mkErr != nil {
				return nil, mapFSErrorToStatus(mkErr)
			}
			return &pb.MkdirAllResponse{}, nil
		}
		return nil, status.Error(codes.Unimplemented, "sandbox does not support MkdirAll")
	}

	b, err := s.resolveBackend(req.GetSpaceId())
	if err != nil {
		return nil, err
	}
	if b.FS == nil {
		return nil, status.Error(codes.FailedPrecondition, "workspace filesystem is not configured")
	}
	if mkErr := b.FS.MkdirAll(ctx, req.GetPath()); mkErr != nil {
		return nil, mapFSErrorToStatus(mkErr)
	}
	return &pb.MkdirAllResponse{}, nil
}

func (s *WorkbenchServer) ListTree(ctx context.Context, req *pb.ListTreeRequest) (*pb.ListTreeResponse, error) {
	if strings.TrimSpace(req.GetSandboxId()) != "" {
		sb, err := s.getSandbox(req.GetSpaceId(), req.GetSandboxId())
		if err != nil {
			return nil, err
		}
		lister, ok := sb.(workbench.TreeLister)
		if !ok {
			return &pb.ListTreeResponse{}, nil
		}
		entries, listErr := lister.ListTree(ctx)
		if listErr != nil {
			return nil, mapFSErrorToStatus(listErr)
		}
		return &pb.ListTreeResponse{Entries: facade.MapTreeEntriesToProto(entries)}, nil
	}

	b, err := s.resolveBackend(req.GetSpaceId())
	if err != nil {
		return nil, err
	}
	if b.FS == nil {
		return &pb.ListTreeResponse{}, nil
	}
	entries, listErr := b.FS.ListTree(ctx)
	if listErr != nil {
		return nil, mapFSErrorToStatus(listErr)
	}
	return &pb.ListTreeResponse{Entries: facade.MapTreeEntriesToProto(entries)}, nil
}

func (s *WorkbenchServer) ExecuteCommand(ctx context.Context, req *pb.ExecuteCommandRequest) (*pb.ExecuteCommandResponse, error) {
	execCtx := ctx
	var cancel context.CancelFunc
	if req.GetTimeoutSeconds() > 0 {
		execCtx, cancel = context.WithTimeout(ctx, time.Duration(req.GetTimeoutSeconds())*time.Second)
		defer cancel()
	}

	relDir := strings.TrimSpace(req.GetRelDir())
	if relDir == "" {
		relDir = "."
	} else if relDir != "." {
		cleanDir, sanErr := workbench.SanitizeRelativePath(relDir)
		if sanErr != nil {
			return nil, status.Error(codes.InvalidArgument, sanErr.Error())
		}
		relDir = cleanDir
	}

	var output string
	var runErr error

	if strings.TrimSpace(req.GetSandboxId()) != "" {
		sb, err := s.getSandbox(req.GetSpaceId(), req.GetSandboxId())
		if err != nil {
			return nil, err
		}
		if scoped, ok := sb.(workbench.ScopedCommandRunner); ok && relDir != "." {
			output, runErr = scoped.ExecuteCommandInDir(execCtx, relDir, req.GetCommand(), req.GetArgs()...)
		} else {
			output, runErr = sb.ExecuteCommand(execCtx, req.GetCommand(), req.GetArgs()...)
		}
	} else {
		b, err := s.resolveBackend(req.GetSpaceId())
		if err != nil {
			return nil, err
		}
		scoped, ok := b.FS.(workbench.ScopedCommandRunner)
		if !ok {
			return nil, status.Error(codes.FailedPrecondition, "workspace filesystem does not support command execution")
		}
		output, runErr = scoped.ExecuteCommandInDir(execCtx, relDir, req.GetCommand(), req.GetArgs()...)
	}

	if runErr != nil {
		if errors.Is(runErr, context.DeadlineExceeded) || errors.Is(execCtx.Err(), context.DeadlineExceeded) {
			return nil, status.Error(codes.DeadlineExceeded, runErr.Error())
		}
		return &pb.ExecuteCommandResponse{
			Output:   output,
			ExitCode: 1,
			Error:    runErr.Error(),
		}, nil
	}

	return &pb.ExecuteCommandResponse{
		Output:   output,
		ExitCode: 0,
	}, nil
}

// --- WorkbenchControlService ---

func (s *WorkbenchServer) InitWorkbench(ctx context.Context, req *pb.InitWorkbenchRequest) (*pb.InitWorkbenchResponse, error) {
	b, err := s.resolveBackend(req.GetSpaceId())
	if err != nil {
		return nil, err
	}
	if b.Versioner == nil {
		return nil, status.Error(codes.FailedPrecondition, "versioner is not configured")
	}
	if initErr := b.Versioner.InitWorkbench(ctx, req.GetBaseBranch()); initErr != nil {
		return nil, status.Error(codes.Internal, initErr.Error())
	}
	return &pb.InitWorkbenchResponse{}, nil
}

func (s *WorkbenchServer) Snapshot(ctx context.Context, req *pb.SnapshotRequest) (*pb.SnapshotResponse, error) {
	b, err := s.resolveBackend(req.GetSpaceId())
	if err != nil {
		return nil, err
	}
	if b.Versioner == nil {
		return nil, status.Error(codes.FailedPrecondition, "versioner is not configured")
	}
	sha, snapErr := b.Versioner.Snapshot(ctx, req.GetBaseBranch(), req.GetMessage())
	if snapErr != nil {
		return nil, status.Error(codes.Internal, snapErr.Error())
	}
	return &pb.SnapshotResponse{CommitSha: sha}, nil
}

func (s *WorkbenchServer) SpawnCandidateSandbox(ctx context.Context, req *pb.SpawnSandboxRequest) (*pb.SpawnSandboxResponse, error) {
	b, err := s.resolveBackend(req.GetSpaceId())
	if err != nil {
		return nil, err
	}
	if b.Versioner == nil {
		return nil, status.Error(codes.FailedPrecondition, "versioner is not configured")
	}

	candID := strings.TrimSpace(req.GetCandidateId())
	sb, spawnErr := b.Versioner.SpawnCandidateSandbox(ctx, req.GetBaseBranch(), candID)
	if spawnErr != nil {
		return nil, status.Error(codes.Internal, spawnErr.Error())
	}

	s.mu.Lock()
	s.sandboxes[sandboxKey(req.GetSpaceId(), candID)] = sb
	s.mu.Unlock()

	return &pb.SpawnSandboxResponse{SandboxId: candID}, nil
}

func (s *WorkbenchServer) ApplyDraft(ctx context.Context, req *pb.ApplyDraftRequest) (*pb.ApplyDraftResponse, error) {
	sb, err := s.getSandbox(req.GetSpaceId(), req.GetSandboxId())
	if err != nil {
		return nil, err
	}
	if applyErr := sb.ApplyDraft(ctx, req.GetMessage()); applyErr != nil {
		return nil, status.Error(codes.Internal, applyErr.Error())
	}
	return &pb.ApplyDraftResponse{}, nil
}

func (s *WorkbenchServer) DeliverForReview(ctx context.Context, req *pb.DeliverSandboxRequest) (*pb.DeliverSandboxResponse, error) {
	sb, err := s.getSandbox(req.GetSpaceId(), req.GetSandboxId())
	if err != nil {
		return nil, err
	}
	if delErr := sb.DeliverForReview(ctx); delErr != nil {
		return nil, status.Error(codes.Internal, delErr.Error())
	}
	return &pb.DeliverSandboxResponse{}, nil
}

func (s *WorkbenchServer) TearDownSandbox(ctx context.Context, req *pb.TearDownSandboxRequest) (*pb.TearDownSandboxResponse, error) {
	key := sandboxKey(req.GetSpaceId(), req.GetSandboxId())
	s.mu.Lock()
	sb, exists := s.sandboxes[key]
	delete(s.sandboxes, key)
	s.mu.Unlock()

	if !exists || sb == nil {
		return &pb.TearDownSandboxResponse{}, nil
	}
	if tdErr := sb.TearDown(ctx); tdErr != nil {
		return nil, status.Error(codes.Internal, tdErr.Error())
	}
	return &pb.TearDownSandboxResponse{}, nil
}

func (s *WorkbenchServer) PreviewCandidate(ctx context.Context, req *pb.PreviewCandidateRequest) (*pb.PreviewCandidateResponse, error) {
	b, err := s.resolveBackend(req.GetSpaceId())
	if err != nil {
		return nil, err
	}
	if b.Versioner == nil {
		return nil, status.Error(codes.FailedPrecondition, "versioner is not configured")
	}
	if prevErr := b.Versioner.PreviewCandidate(ctx, req.GetBaseBranch(), req.GetCandidateId()); prevErr != nil {
		return nil, status.Error(codes.Internal, prevErr.Error())
	}
	return &pb.PreviewCandidateResponse{}, nil
}

func (s *WorkbenchServer) ReadCandidateDiff(ctx context.Context, req *pb.ReadCandidateDiffRequest) (*pb.ReadCandidateDiffResponse, error) {
	b, err := s.resolveBackend(req.GetSpaceId())
	if err != nil {
		return nil, err
	}
	if b.Versioner == nil {
		return nil, status.Error(codes.FailedPrecondition, "versioner is not configured")
	}
	diff, diffErr := b.Versioner.ReadCandidateDiff(ctx, req.GetBaseBranch(), req.GetCandidateId())
	if diffErr != nil {
		return nil, status.Error(codes.NotFound, diffErr.Error())
	}
	return &pb.ReadCandidateDiffResponse{Diff: diff}, nil
}

func (s *WorkbenchServer) Accept(ctx context.Context, req *pb.ResolveCandidateRequest) (*pb.ResolveCandidateResponse, error) {
	b, err := s.resolveBackend(req.GetSpaceId())
	if err != nil {
		return nil, err
	}
	if b.Versioner == nil {
		return nil, status.Error(codes.FailedPrecondition, "versioner is not configured")
	}
	if accErr := b.Versioner.Accept(ctx, req.GetBaseBranch(), req.GetCandidateId(), req.GetReason()); accErr != nil {
		return nil, status.Error(codes.Internal, accErr.Error())
	}
	return &pb.ResolveCandidateResponse{}, nil
}

func (s *WorkbenchServer) Reject(ctx context.Context, req *pb.ResolveCandidateRequest) (*pb.ResolveCandidateResponse, error) {
	b, err := s.resolveBackend(req.GetSpaceId())
	if err != nil {
		return nil, err
	}
	if b.Versioner == nil {
		return nil, status.Error(codes.FailedPrecondition, "versioner is not configured")
	}
	if rejErr := b.Versioner.Reject(ctx, req.GetBaseBranch(), req.GetCandidateId(), req.GetReason()); rejErr != nil {
		return nil, status.Error(codes.Internal, rejErr.Error())
	}
	return &pb.ResolveCandidateResponse{}, nil
}

func (s *WorkbenchServer) Heads(ctx context.Context, req *pb.HeadsRequest) (*pb.HeadsResponse, error) {
	b, err := s.resolveBackend(req.GetSpaceId())
	if err != nil {
		return nil, err
	}
	if b.Versioner == nil {
		return &pb.HeadsResponse{}, nil
	}
	if multi, ok := b.Versioner.(workbench.MultiHeadInspector); ok {
		heads, hErr := multi.Heads(ctx)
		if hErr != nil {
			return nil, status.Error(codes.Internal, hErr.Error())
		}
		return &pb.HeadsResponse{Heads: heads}, nil
	}
	if single, ok := b.Versioner.(workbench.HeadInspector); ok {
		sha, hErr := single.Head(ctx)
		if hErr != nil {
			return nil, status.Error(codes.Internal, hErr.Error())
		}
		if sha != "" {
			return &pb.HeadsResponse{Heads: map[string]string{"workbench": sha}}, nil
		}
	}
	return &pb.HeadsResponse{}, nil
}

func (s *WorkbenchServer) MountRepo(ctx context.Context, req *pb.MountRepoRequest) (*pb.MountRepoResponse, error) {
	b, err := s.resolveBackend(req.GetSpaceId())
	if err != nil {
		return nil, err
	}
	mount := facade.MapRepoMountFromProto(req.GetMount())
	cleanName, nameErr := validateMountName(mount.Name)
	if nameErr != nil {
		return nil, nameErr
	}
	mount.Name = cleanName

	if b.Cloner != nil && b.RootDir != "" && mount.RepoURL != "" {
		dest := filepath.Join(b.RootDir, cleanName)
		if _, statErr := os.Stat(filepath.Join(dest, ".git")); errors.Is(statErr, os.ErrNotExist) {
			if cloneErr := b.Cloner(ctx, mount.RepoURL, mount.DefaultBranch, dest); cloneErr != nil {
				return nil, status.Error(codes.Internal, cloneErr.Error())
			}
		}
	}
	mounter, ok := b.Versioner.(workbench.RepoMounter)
	if !ok {
		return nil, status.Error(codes.Unimplemented, "versioner does not support multi-repo mounting")
	}
	if mErr := mounter.MountRepo(ctx, mount); mErr != nil {
		return nil, status.Error(codes.Internal, mErr.Error())
	}
	return &pb.MountRepoResponse{}, nil
}

func (s *WorkbenchServer) InspectWorkbench(ctx context.Context, req *pb.InspectWorkbenchRequest) (*pb.InspectWorkbenchResponse, error) {
	b, err := s.resolveBackend(req.GetSpaceId())
	if err != nil {
		return nil, err
	}
	if b.Inspector == nil {
		return &pb.InspectWorkbenchResponse{
			Status: facade.MapWorkbenchStatusToProto(workbench.Status{
				BaseBranch: req.GetBaseBranch(),
				CurrentRef: req.GetBaseBranch(),
			}),
		}, nil
	}
	st, inspErr := b.Inspector.InspectWorkbench(ctx, req.GetBaseBranch())
	if inspErr != nil {
		return nil, status.Error(codes.Internal, inspErr.Error())
	}
	return &pb.InspectWorkbenchResponse{Status: facade.MapWorkbenchStatusToProto(st)}, nil
}

func (s *WorkbenchServer) ReadFileAtRef(ctx context.Context, req *pb.ReadFileAtRefRequest) (*pb.ReadFileAtRefResponse, error) {
	b, err := s.resolveBackend(req.GetSpaceId())
	if err != nil {
		return nil, err
	}
	if b.Inspector == nil {
		return nil, status.Error(codes.FailedPrecondition, "inspector is not configured")
	}
	data, readErr := b.Inspector.ReadFileAtRef(ctx, req.GetBaseBranch(), req.GetRef(), req.GetPath())
	if readErr != nil {
		return nil, status.Error(codes.NotFound, readErr.Error())
	}
	return &pb.ReadFileAtRefResponse{Content: data}, nil
}

func (s *WorkbenchServer) ListTreeAtRef(ctx context.Context, req *pb.ListTreeAtRefRequest) (*pb.ListTreeAtRefResponse, error) {
	b, err := s.resolveBackend(req.GetSpaceId())
	if err != nil {
		return nil, err
	}
	if b.Inspector == nil {
		return nil, status.Error(codes.FailedPrecondition, "inspector is not configured")
	}
	entries, listErr := b.Inspector.ListTreeAtRef(ctx, req.GetBaseBranch(), req.GetRef())
	if listErr != nil {
		return nil, status.Error(codes.NotFound, listErr.Error())
	}
	return &pb.ListTreeAtRefResponse{Entries: facade.MapTreeEntriesToProto(entries)}, nil
}
