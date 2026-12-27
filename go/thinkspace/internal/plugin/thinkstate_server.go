package plugin

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	pb "github.com/tinywideclouds.com/thinkspace/api/plugin/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/plugin/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/generic"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type ThinkStateBuilder func(cfg thinkstate.Config) thinkstate.ThinkState

type DocumentCodec interface {
	DecodeDocument(ctx context.Context, slashPath string, raw []byte) (virtualText string, transformed bool, err error)
}

type WorkbenchTargetResolver struct {
	ResolveFS      func(spaceID string) (workbench.WorkspaceFS, error)
	ResolveSandbox func(spaceID string, sandboxID string) (workbench.CandidateSandbox, error)
}

type ThinkStateServer struct {
	pb.UnimplementedThinkStatePluginServiceServer

	build        ThinkStateBuilder
	capabilities facade.PluginCapabilities
	targets      WorkbenchTargetResolver
}

func NewThinkStateServer(
	build ThinkStateBuilder,
	capabilities facade.PluginCapabilities,
	targets WorkbenchTargetResolver,
) *ThinkStateServer {
	return &ThinkStateServer{
		build:        build,
		capabilities: capabilities,
		targets:      targets,
	}
}

func (s *ThinkStateServer) Register(registrar grpc.ServiceRegistrar) {
	pb.RegisterThinkStatePluginServiceServer(registrar, s)
}

func (s *ThinkStateServer) buildSpace(name string, rawOpts map[string]string) (thinkstate.ThinkState, error) {
	if s.build == nil {
		return nil, status.Error(codes.Internal, "thinkstate builder is not configured")
	}
	cfg := thinkstate.Config{
		Name:    strings.TrimSpace(name),
		Options: facade.OptionsFromStringMap(rawOpts),
	}
	if s.capabilities.SupportsChallenge {
		cfg.Challenge.Enabled = true
	}
	cfg.ApplyDefaults()

	ts := s.build(cfg)
	if ts == nil {
		return nil, status.Errorf(codes.NotFound, "thinkstate %q could not be constructed", name)
	}
	return ts, nil
}

func (s *ThinkStateServer) GetCapabilities(ctx context.Context, req *pb.GetCapabilitiesRequest) (*pb.GetCapabilitiesResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	caps := s.capabilities
	if caps.Name == "" {
		caps.Name = strings.TrimSpace(req.GetThinkState())
	}
	if s.targets.ResolveFS != nil || s.targets.ResolveSandbox != nil {
		caps.SharedVolumeMounted = true
	}
	caps.SupportsCheckRequirements = true
	return &pb.GetCapabilitiesResponse{
		Capabilities: facade.MapCapabilitiesToProto(caps),
	}, nil
}

func (s *ThinkStateServer) Initialize(ctx context.Context, req *pb.InitializeRequest) (*pb.InitializeResponse, error) {
	cfg := thinkstate.Config{
		Name:                strings.TrimSpace(req.GetThinkState()),
		ScaffoldDirectories: req.GetScaffoldDirectories(),
		Options:             facade.OptionsFromStringMap(req.GetOptions()),
	}
	cfg.ApplyDefaults()

	if s.build == nil {
		return nil, status.Error(codes.Internal, "thinkstate builder is not configured")
	}
	ts := s.build(cfg)

	if spaceID := strings.TrimSpace(req.GetSpaceId()); spaceID != "" && s.targets.ResolveFS != nil {
		if sharedFS, err := s.targets.ResolveFS(spaceID); err == nil && sharedFS != nil {
			if initErr := ts.Initialize(ctx, sharedFS); initErr != nil {
				return nil, status.Error(codes.Internal, initErr.Error())
			}
			return &pb.InitializeResponse{}, nil
		}
	}

	recorder := newMemoryWorkspaceFS(facade.MapTreeEntriesFromProto(req.GetExistingTree()), nil)
	if initErr := ts.Initialize(ctx, recorder); initErr != nil {
		return nil, status.Error(codes.Internal, initErr.Error())
	}

	return &pb.InitializeResponse{
		DirectoriesToCreate: recorder.CreatedDirs(),
		FilesToWrite:        facade.MapFileMutationsToProto(recorder.Mutations()),
	}, nil
}

func (s *ThinkStateServer) GenerateMapbook(ctx context.Context, req *pb.GenerateMapbookRequest) (*pb.GenerateMapbookResponse, error) {
	rawOpts := req.GetOptions()
	requestedTier := thinkstate.NormalizeMapbookTier(thinkstate.MapbookTier(rawOpts[OptionKeyMapbookTier]))
	if requestedTier == thinkstate.MapbookTierNone {
		return &pb.GenerateMapbookResponse{}, nil
	}
	if requestedTier == thinkstate.MapbookTierUnspecified {
		requestedTier = thinkstate.MapbookTierFull
	}

	ts, err := s.buildSpace(req.GetThinkState(), rawOpts)
	if err != nil {
		return nil, err
	}
	if ts.Mapbook() == nil {
		return &pb.GenerateMapbookResponse{}, nil
	}

	var wsFS workbench.WorkspaceFS
	if spaceID := strings.TrimSpace(req.GetSpaceId()); spaceID != "" && s.targets.ResolveFS != nil {
		if resolved, resErr := s.targets.ResolveFS(spaceID); resErr == nil && resolved != nil {
			wsFS = resolved
		}
	}
	if wsFS == nil {
		wsFS = newMemoryWorkspaceFS(
			facade.MapTreeEntriesFromProto(req.GetTree()),
			facade.MapByteFilesFromProto(req.GetFiles()),
		)
	}

	layers, mbErr := thinkstate.GenerateMapbookLayers(ctx, ts.Mapbook(), wsFS, requestedTier)
	if mbErr != nil {
		return nil, status.Error(codes.Internal, mbErr.Error())
	}
	return &pb.GenerateMapbookResponse{
		Layers: facade.MapMapbookLayersToProto(layers),
	}, nil
}

func (s *ThinkStateServer) EnrichBundle(ctx context.Context, req *pb.EnrichBundleRequest) (*pb.EnrichBundleResponse, error) {
	ts, err := s.buildSpace(req.GetThinkState(), req.GetOptions())
	if err != nil {
		return nil, err
	}

	existingItems := facade.MapWorkbenchItemsFromProto(req.GetExistingWorkbench())
	bundle := &cognition.ThinkBundle{
		Workbench: append([]cognition.WorkbenchItem(nil), existingItems...),
	}
	focus := thinkgraph.AttentionFocus{
		PrimaryFocus:   req.GetPrimaryFocus(),
		RelatedContext: req.GetRelatedContext(),
		DormantLenses:  req.GetDormantLenses(),
	}

	var wsFS workbench.WorkspaceFS
	var memWS *memoryWorkspaceFS
	if spaceID := strings.TrimSpace(req.GetSpaceId()); spaceID != "" && s.targets.ResolveFS != nil {
		if resolved, resErr := s.targets.ResolveFS(spaceID); resErr == nil && resolved != nil {
			wsFS = resolved
		}
	}
	if wsFS == nil {
		seedFiles := make(map[string][]byte, len(existingItems))
		for _, item := range existingItems {
			seedFiles[item.Path] = []byte(item.Content)
		}
		memWS = newMemoryWorkspaceFS(facade.MapTreeEntriesFromProto(req.GetTree()), seedFiles)
		wsFS = memWS
	}

	prevCount := len(bundle.Workbench)
	if enrichErr := ts.EnrichBundle(ctx, bundle, focus, wsFS); enrichErr != nil {
		return nil, status.Error(codes.Internal, enrichErr.Error())
	}

	var added []cognition.WorkbenchItem
	if len(bundle.Workbench) > prevCount {
		added = bundle.Workbench[prevCount:]
	}
	var requestedPaths []string
	if memWS != nil {
		requestedPaths = memWS.MissingReadPathsInTree()
	}
	return &pb.EnrichBundleResponse{
		RequestedPaths: requestedPaths,
		AddedWorkbench: facade.MapWorkbenchItemsToProto(added),
	}, nil
}

func (s *ThinkStateServer) DecodeDocument(ctx context.Context, req *pb.DecodeDocumentRequest) (*pb.DecodeDocumentResponse, error) {
	ts, err := s.buildSpace(req.GetThinkState(), req.GetOptions())
	if err != nil {
		return nil, err
	}
	codec, ok := ts.(DocumentCodec)
	if !ok {
		return &pb.DecodeDocumentResponse{Transformed: false}, nil
	}
	virtualText, transformed, decErr := codec.DecodeDocument(ctx, req.GetPath(), req.GetRawContent())
	if decErr != nil {
		return nil, status.Error(codes.InvalidArgument, decErr.Error())
	}
	return &pb.DecodeDocumentResponse{
		VirtualText: virtualText,
		Transformed: transformed,
	}, nil
}

func (s *ThinkStateServer) ApplyPatch(ctx context.Context, req *pb.ApplyPatchRequest) (*pb.ApplyPatchResponse, error) {
	cfg := thinkstate.Config{
		Name:    strings.TrimSpace(req.GetThinkState()),
		Options: facade.OptionsFromStringMap(req.GetOptions()),
		Roles: thinkstate.RolesConfig{
			Worker: thinkstate.WorkerConfig{
				Model:       strings.TrimSpace(req.GetWorkerModel()),
				PatchFormat: strings.TrimSpace(req.GetPatchFormat()),
			},
		},
		Challenge: thinkstate.ChallengeConfig{
			Enabled: req.GetChallengeMode() || len(req.GetLockedChallengePaths()) > 0 || s.capabilities.SupportsChallenge,
		},
	}
	cfg.ApplyDefaults()

	if s.build == nil {
		return nil, status.Error(codes.Internal, "thinkstate builder is not configured")
	}
	ts := s.build(cfg)

	var patcher workbench.Patcher
	if req.GetChallengeMode() {
		chal := thinkstate.ResolveChallenger(ts)
		if chal == nil {
			return nil, status.Error(codes.FailedPrecondition, "thinkstate does not support challenge patching")
		}
		patcher = chal.ChallengePatcher(req.GetWorkerModel())
	} else if len(req.GetLockedChallengePaths()) > 0 {
		if chal := thinkstate.ResolveChallenger(ts); chal != nil {
			patcher = chal.LockedRepairPatcher(req.GetWorkerModel(), req.GetLockedChallengePaths())
		}
	}
	if patcher == nil {
		patcher = thinkstate.ResolvePatcher(ts, req.GetWorkerModel())
	}
	if patcher == nil {
		return nil, status.Error(codes.FailedPrecondition, "patcher is not configured")
	}

	var backingSandbox workbench.CandidateSandbox
	if strings.TrimSpace(req.GetSpaceId()) != "" && strings.TrimSpace(req.GetSandboxId()) != "" && s.targets.ResolveSandbox != nil {
		if sb, sbErr := s.targets.ResolveSandbox(req.GetSpaceId(), req.GetSandboxId()); sbErr == nil {
			backingSandbox = sb
		}
	}

	overlay := newOverlayPatchWorkspace(backingSandbox, facade.MapByteFilesFromProto(req.GetBaseFiles()))
	if applyErr := patcher.Apply(ctx, overlay, req.GetLlmOutput()); applyErr != nil {
		return nil, status.Error(codes.InvalidArgument, applyErr.Error())
	}

	mutations := overlay.Mutations()
	if backingSandbox != nil {
		for _, m := range mutations {
			if m.Deleted {
				if rmErr := backingSandbox.RemoveFile(ctx, m.Path); rmErr != nil {
					return nil, status.Error(codes.Internal, rmErr.Error())
				}
			} else {
				if wrErr := backingSandbox.WriteFile(ctx, m.Path, m.Content); wrErr != nil {
					return nil, status.Error(codes.Internal, wrErr.Error())
				}
			}
		}
		return &pb.ApplyPatchResponse{}, nil
	}

	return &pb.ApplyPatchResponse{
		Mutations: facade.MapFileMutationsToProto(mutations),
	}, nil
}

func (s *ThinkStateServer) ProjectCandidate(ctx context.Context, req *pb.ProjectCandidateRequest) (*pb.ProjectCandidateResponse, error) {
	ts, err := s.buildSpace(req.GetThinkState(), req.GetOptions())
	if err != nil {
		return nil, err
	}
	projector, ok := ts.(thinkstate.CandidateProjector)
	if !ok {
		return nil, status.Error(codes.Unimplemented, "thinkstate does not implement CandidateProjector")
	}
	proj, projErr := projector.ProjectCandidate(ctx, thinkstate.CandidateSnapshot{
		Files:      facade.MapStringFilesFromProto(req.GetFiles()),
		RawPayload: req.GetRawPayload(),
		Diff:       req.GetDiff(),
	})
	if projErr != nil {
		return nil, status.Error(codes.Internal, projErr.Error())
	}
	return &pb.ProjectCandidateResponse{Projection: proj}, nil
}

func (s *ThinkStateServer) ExtractPublicSurface(ctx context.Context, req *pb.ExtractPublicSurfaceRequest) (*pb.ExtractPublicSurfaceResponse, error) {
	ts, err := s.buildSpace(req.GetThinkState(), req.GetOptions())
	if err != nil {
		return nil, err
	}
	chal := thinkstate.ResolveChallenger(ts)
	if chal == nil {
		return nil, status.Error(codes.Unimplemented, "thinkstate does not implement Challenger")
	}

	reader := newMemoryWorkspaceFS(nil, facade.MapByteFilesFromProto(req.GetFiles()))
	surface, surfErr := chal.ExtractPublicSurface(ctx, reader, req.GetTargetPaths())
	if surfErr != nil {
		return nil, status.Error(codes.Internal, surfErr.Error())
	}
	return &pb.ExtractPublicSurfaceResponse{PublicSurface: surface}, nil
}

func (s *ThinkStateServer) Verify(ctx context.Context, req *pb.VerifyRequest) (*pb.VerifyResponse, error) {
	if s.targets.ResolveSandbox == nil && s.targets.ResolveFS == nil {
		return nil, status.Error(codes.FailedPrecondition, "ThinkStateServer has no attached workbench target resolver for Verify")
	}

	var runner workbench.CommandRunner
	if strings.TrimSpace(req.GetSandboxId()) != "" && s.targets.ResolveSandbox != nil {
		sb, err := s.targets.ResolveSandbox(req.GetSpaceId(), req.GetSandboxId())
		if err != nil {
			return nil, status.Error(codes.NotFound, err.Error())
		}
		runner = sb
	} else if s.targets.ResolveFS != nil {
		wsFS, err := s.targets.ResolveFS(req.GetSpaceId())
		if err != nil {
			return nil, status.Error(codes.NotFound, err.Error())
		}
		cr, ok := wsFS.(workbench.CommandRunner)
		if !ok {
			return nil, status.Error(codes.FailedPrecondition, "workspace filesystem does not implement CommandRunner")
		}
		runner = cr
	}

	timeout := time.Duration(req.GetTimeoutSeconds()) * time.Second
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	preCmds := thinkstate.CommandsFromStrings(req.GetPreVerify())
	verCmds := thinkstate.CommandsFromStrings(req.GetVerify())

	cfg := thinkstate.Config{
		Name:    strings.TrimSpace(req.GetThinkState()),
		Options: facade.OptionsFromStringMap(req.GetOptions()),
		Toolchain: thinkstate.ToolchainConfig{
			MarkerFiles: req.GetMarkerFiles(),
			PreVerify:   preCmds,
			Verify:      verCmds,
		},
		Timeouts: thinkstate.TimeoutsConfig{
			VerifySeconds: int(timeout.Seconds()),
		},
		Challenge: thinkstate.ChallengeConfig{
			Enabled:        req.GetChallengeMode(),
			Verify:         verCmds,
			TimeoutSeconds: int(timeout.Seconds()),
		},
	}
	cfg.ApplyDefaults()

	var verifier thinkstate.Verifier
	if s.build != nil {
		ts := s.build(cfg)
		if req.GetChallengeMode() {
			if chal := thinkstate.ResolveChallenger(ts); chal != nil {
				verifier = chal.ChallengeVerifier()
			}
		} else if ts != nil {
			verifier = ts.Verifier()
		}
	}
	if verifier == nil {
		verifier = generic.NewCIVerifier(cfg.Toolchain, timeout)
	}

	if verifyErr := verifier.Verify(ctx, runner); verifyErr != nil {
		return &pb.VerifyResponse{
			Passed: false,
			Trace:  verifyErr.Error(),
		}, nil
	}
	return &pb.VerifyResponse{Passed: true}, nil
}

// CheckRequirements validates ThinkState toolchain requirements inside the plugin process/container environment.
func (s *ThinkStateServer) CheckRequirements(
	ctx context.Context,
	req *pb.CheckRequirementsRequest,
) (*pb.CheckRequirementsResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}

	reqs := facade.MapRequirementsFromProto(req.GetRequirements())
	if len(reqs) == 0 {
		return &pb.CheckRequirementsResponse{}, nil
	}

	perCheckTimeout := time.Duration(req.GetTimeoutSeconds()) * time.Second
	if perCheckTimeout <= 0 {
		perCheckTimeout = thinkstate.DefaultRequirementProbeTimeout
	}

	var runner workbench.CommandRunner
	var workDir string
	if spaceID := strings.TrimSpace(req.GetSpaceId()); spaceID != "" && s.targets.ResolveFS != nil {
		if wsFS, err := s.targets.ResolveFS(spaceID); err == nil && wsFS != nil {
			if dir := wsFS.ResolvePath("."); dir != "" {
				workDir = dir
			} else if cr, ok := wsFS.(workbench.CommandRunner); ok {
				runner = cr
			}
		}
	}

	var results []thinkstate.RequirementCheckResult
	if runner != nil {
		results = thinkstate.ProbeRequirementsWithRunner(ctx, runner, reqs, perCheckTimeout)
	} else {
		results = thinkstate.ProbeLocalRequirements(ctx, workDir, reqs, perCheckTimeout)
	}

	return &pb.CheckRequirementsResponse{
		Results: facade.MapRequirementResultsToProto(results),
	}, nil
}

type memoryWorkspaceFS struct {
	tree         []workbench.TreeEntry
	files        map[string][]byte
	mutations    map[string]facade.FileMutation
	createdDirs  []string
	missingReads map[string]bool
}

func newMemoryWorkspaceFS(tree []workbench.TreeEntry, seedFiles map[string][]byte) *memoryWorkspaceFS {
	files := make(map[string][]byte, len(seedFiles))
	for k, v := range seedFiles {
		clean, err := workbench.SanitizeRelativePath(k)
		if err == nil {
			files[clean] = bytes.Clone(v)
		}
	}
	return &memoryWorkspaceFS{
		tree:         tree,
		files:        files,
		mutations:    make(map[string]facade.FileMutation),
		missingReads: make(map[string]bool),
	}
}

func (m *memoryWorkspaceFS) ResolvePath(_ string) string { return "" }

func (m *memoryWorkspaceFS) ReadFile(ctx context.Context, p string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	clean, err := workbench.SanitizeRelativePath(p)
	if err != nil {
		return nil, err
	}
	data, exists := m.files[clean]
	if !exists {
		if m.missingReads != nil {
			m.missingReads[clean] = true
		}
		return nil, os.ErrNotExist
	}
	return bytes.Clone(data), nil
}

func (m *memoryWorkspaceFS) MissingReadPathsInTree() []string {
	if len(m.missingReads) == 0 || len(m.tree) == 0 {
		return nil
	}
	inTree := make(map[string]bool, len(m.tree))
	for _, entry := range m.tree {
		if !entry.IsDir {
			if clean, err := workbench.SanitizeRelativePath(entry.Path); err == nil {
				inTree[clean] = true
			}
		}
	}
	var out []string
	for p := range m.missingReads {
		if inTree[p] {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

func (m *memoryWorkspaceFS) WriteFile(ctx context.Context, p string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	clean, err := workbench.SanitizeRelativePath(p)
	if err != nil {
		return err
	}
	cloned := bytes.Clone(data)
	m.files[clean] = cloned
	m.mutations[clean] = facade.FileMutation{Path: clean, Content: cloned}
	return nil
}

func (m *memoryWorkspaceFS) RemoveFile(ctx context.Context, p string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	clean, err := workbench.SanitizeRelativePath(p)
	if err != nil {
		return err
	}
	delete(m.files, clean)
	m.mutations[clean] = facade.FileMutation{Path: clean, Deleted: true}
	return nil
}

func (m *memoryWorkspaceFS) MkdirAll(ctx context.Context, dir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" || trimmed == "." {
		return nil
	}
	clean, err := workbench.SanitizeRelativePath(trimmed)
	if err != nil {
		return err
	}
	m.createdDirs = append(m.createdDirs, clean)
	return nil
}

func (m *memoryWorkspaceFS) ListTree(ctx context.Context) ([]workbench.TreeEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(m.tree) > 0 {
		return m.tree, nil
	}
	seenDirs := make(map[string]bool)
	var entries []workbench.TreeEntry
	for p, b := range m.files {
		d := path.Dir(p)
		for d != "." && d != "/" && d != "" {
			if !seenDirs[d] {
				seenDirs[d] = true
				entries = append(entries, workbench.TreeEntry{
					Path:  d,
					Name:  path.Base(d),
					IsDir: true,
				})
			}
			d = path.Dir(d)
		}
		entries = append(entries, workbench.TreeEntry{
			Path:      p,
			Name:      path.Base(p),
			IsDir:     false,
			SizeBytes: int64(len(b)),
		})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, nil
}

func (m *memoryWorkspaceFS) CreatedDirs() []string {
	return m.createdDirs
}

func (m *memoryWorkspaceFS) Mutations() []facade.FileMutation {
	keys := make([]string, 0, len(m.mutations))
	for k := range m.mutations {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]facade.FileMutation, 0, len(keys))
	for _, k := range keys {
		out = append(out, m.mutations[k])
	}
	return out
}

type overlayPatchWorkspace struct {
	backing   workbench.FileWorkspace
	seedFiles map[string][]byte
	staged    map[string][]byte
	deleted   map[string]bool
	mutations map[string]facade.FileMutation
}

func newOverlayPatchWorkspace(backing workbench.FileWorkspace, seedFiles map[string][]byte) *overlayPatchWorkspace {
	seeds := make(map[string][]byte, len(seedFiles))
	for k, v := range seedFiles {
		if clean, err := workbench.SanitizeRelativePath(k); err == nil {
			seeds[clean] = bytes.Clone(v)
		}
	}
	return &overlayPatchWorkspace{
		backing:   backing,
		seedFiles: seeds,
		staged:    make(map[string][]byte),
		deleted:   make(map[string]bool),
		mutations: make(map[string]facade.FileMutation),
	}
}

func (o *overlayPatchWorkspace) ResolvePath(p string) string {
	if o.backing != nil {
		return o.backing.ResolvePath(p)
	}
	clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(p)))
	return clean
}

func (o *overlayPatchWorkspace) ReadFile(ctx context.Context, p string) ([]byte, error) {
	clean, err := workbench.SanitizeRelativePath(p)
	if err != nil {
		return nil, err
	}
	if o.deleted[clean] {
		return nil, os.ErrNotExist
	}
	if b, ok := o.staged[clean]; ok {
		return bytes.Clone(b), nil
	}
	if b, ok := o.seedFiles[clean]; ok {
		return bytes.Clone(b), nil
	}
	if o.backing != nil {
		return o.backing.ReadFile(ctx, clean)
	}
	return nil, fmt.Errorf("%w: %s", os.ErrNotExist, clean)
}

func (o *overlayPatchWorkspace) WriteFile(_ context.Context, p string, data []byte) error {
	clean, err := workbench.SanitizeRelativePath(p)
	if err != nil {
		return err
	}
	cloned := bytes.Clone(data)
	delete(o.deleted, clean)
	o.staged[clean] = cloned
	o.mutations[clean] = facade.FileMutation{
		Path:    clean,
		Content: cloned,
	}
	return nil
}

func (o *overlayPatchWorkspace) RemoveFile(_ context.Context, p string) error {
	clean, err := workbench.SanitizeRelativePath(p)
	if err != nil {
		return err
	}
	delete(o.staged, clean)
	o.deleted[clean] = true
	o.mutations[clean] = facade.FileMutation{
		Path:    clean,
		Deleted: true,
	}
	return nil
}

func (o *overlayPatchWorkspace) Mutations() []facade.FileMutation {
	keys := make([]string, 0, len(o.mutations))
	for k := range o.mutations {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]facade.FileMutation, 0, len(keys))
	for _, k := range keys {
		out = append(out, o.mutations[k])
	}
	return out
}