package thinkstate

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
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	domainthinkstate "github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/generic"
	domainwb "github.com/tinywideclouds.com/thinkspace/internal/workbench"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Builder func(cfg domainthinkstate.Config) domainthinkstate.ThinkState

type DocumentCodec interface {
	DecodeDocument(ctx context.Context, slashPath string, raw []byte) (virtualText string, transformed bool, err error)
}

type WorkbenchTargetResolver struct {
	ResolveFS      func(spaceID string) (domainwb.WorkspaceFS, error)
	ResolveSandbox func(spaceID string, sandboxID string) (domainwb.CandidateSandbox, error)
}

type Server struct {
	pb.UnimplementedThinkStatePluginServiceServer

	build        Builder
	capabilities Capabilities
	targets      WorkbenchTargetResolver
}

func NewServer(
	build Builder,
	capabilities Capabilities,
	targets WorkbenchTargetResolver,
) *Server {
	return &Server{
		build:        build,
		capabilities: capabilities,
		targets:      targets,
	}
}

func (s *Server) Register(registrar grpc.ServiceRegistrar) {
	pb.RegisterThinkStatePluginServiceServer(registrar, s)
}

func (s *Server) buildSpace(name string, rawOpts map[string]string) (domainthinkstate.ThinkState, error) {
	if s.build == nil {
		return nil, status.Error(codes.Internal, "thinkstate builder is not configured")
	}
	cfg := domainthinkstate.Config{
		Name:    strings.TrimSpace(name),
		Options: OptionsFromStringMap(rawOpts),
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

func (s *Server) GetCapabilities(ctx context.Context, req *pb.GetCapabilitiesRequest) (*pb.GetCapabilitiesResponse, error) {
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
		Capabilities: MapCapabilitiesToProto(caps),
	}, nil
}

func (s *Server) Initialize(ctx context.Context, req *pb.InitializeRequest) (*pb.InitializeResponse, error) {
	cfg := domainthinkstate.Config{
		Name:                strings.TrimSpace(req.GetThinkState()),
		ScaffoldDirectories: req.GetScaffoldDirectories(),
		Options:             OptionsFromStringMap(req.GetOptions()),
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

	recorder := newMemoryWorkspaceFS(mapTreeEntriesFromProto(req.GetExistingTree()), nil)
	if initErr := ts.Initialize(ctx, recorder); initErr != nil {
		return nil, status.Error(codes.Internal, initErr.Error())
	}

	return &pb.InitializeResponse{
		DirectoriesToCreate: recorder.CreatedDirs(),
		FilesToWrite:        MapFileMutationsToProto(recorder.Mutations()),
	}, nil
}

func (s *Server) GenerateMapbook(ctx context.Context, req *pb.GenerateMapbookRequest) (*pb.GenerateMapbookResponse, error) {
	rawOpts := req.GetOptions()
	requestedTier := domainthinkstate.NormalizeMapbookTier(domainthinkstate.MapbookTier(rawOpts[OptionKeyMapbookTier]))
	if requestedTier == domainthinkstate.MapbookTierNone {
		return &pb.GenerateMapbookResponse{}, nil
	}
	if requestedTier == domainthinkstate.MapbookTierUnspecified {
		requestedTier = domainthinkstate.MapbookTierFull
	}

	ts, err := s.buildSpace(req.GetThinkState(), rawOpts)
	if err != nil {
		return nil, err
	}
	if ts.Mapbook() == nil {
		return &pb.GenerateMapbookResponse{}, nil
	}

	var wsFS domainwb.WorkspaceFS
	if spaceID := strings.TrimSpace(req.GetSpaceId()); spaceID != "" && s.targets.ResolveFS != nil {
		if resolved, resErr := s.targets.ResolveFS(spaceID); resErr == nil && resolved != nil {
			wsFS = resolved
		}
	}
	if wsFS == nil {
		wsFS = newMemoryWorkspaceFS(
			mapTreeEntriesFromProto(req.GetTree()),
			MapByteFilesFromProto(req.GetFiles()),
		)
	}

	layers, mbErr := domainthinkstate.GenerateMapbookLayers(ctx, ts.Mapbook(), wsFS, requestedTier)
	if mbErr != nil {
		return nil, status.Error(codes.Internal, mbErr.Error())
	}
	return &pb.GenerateMapbookResponse{
		Layers: MapMapbookLayersToProto(layers),
	}, nil
}

func (s *Server) EnrichBundle(ctx context.Context, req *pb.EnrichBundleRequest) (*pb.EnrichBundleResponse, error) {
	ts, err := s.buildSpace(req.GetThinkState(), req.GetOptions())
	if err != nil {
		return nil, err
	}

	existingItems := MapWorkbenchItemsFromProto(req.GetExistingWorkbench())
	bundle := &cognition.ThinkBundle{
		Workbench: append([]cognition.WorkbenchItem(nil), existingItems...),
	}
	focus := thinkgraph.AttentionFocus{
		PrimaryFocus:   req.GetPrimaryFocus(),
		RelatedContext: req.GetRelatedContext(),
		DormantLenses:  req.GetDormantLenses(),
	}

	var wsFS domainwb.WorkspaceFS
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
		memWS = newMemoryWorkspaceFS(mapTreeEntriesFromProto(req.GetTree()), seedFiles)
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
		AddedWorkbench: MapWorkbenchItemsToProto(added),
	}, nil
}

func (s *Server) DecodeDocument(ctx context.Context, req *pb.DecodeDocumentRequest) (*pb.DecodeDocumentResponse, error) {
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

func (s *Server) ApplyPatch(ctx context.Context, req *pb.ApplyPatchRequest) (*pb.ApplyPatchResponse, error) {
	cfg := domainthinkstate.Config{
		Name:    strings.TrimSpace(req.GetThinkState()),
		Options: OptionsFromStringMap(req.GetOptions()),
		Roles: domainthinkstate.RolesConfig{
			Worker: domainthinkstate.WorkerConfig{
				Model:       strings.TrimSpace(req.GetWorkerModel()),
				PatchFormat: strings.TrimSpace(req.GetPatchFormat()),
			},
		},
		Challenge: domainthinkstate.ChallengeConfig{
			Enabled: req.GetChallengeMode() || len(req.GetLockedChallengePaths()) > 0 || s.capabilities.SupportsChallenge,
		},
	}
	cfg.ApplyDefaults()

	if s.build == nil {
		return nil, status.Error(codes.Internal, "thinkstate builder is not configured")
	}
	ts := s.build(cfg)

	var patcher domainwb.Patcher
	if req.GetChallengeMode() {
		chal := domainthinkstate.ResolveChallenger(ts)
		if chal == nil {
			return nil, status.Error(codes.FailedPrecondition, "thinkstate does not support challenge patching")
		}
		patcher = chal.ChallengePatcher(req.GetWorkerModel())
	} else if len(req.GetLockedChallengePaths()) > 0 {
		if chal := domainthinkstate.ResolveChallenger(ts); chal != nil {
			patcher = chal.LockedRepairPatcher(req.GetWorkerModel(), req.GetLockedChallengePaths())
		}
	}
	if patcher == nil {
		patcher = domainthinkstate.ResolvePatcher(ts, req.GetWorkerModel())
	}
	if patcher == nil {
		return nil, status.Error(codes.FailedPrecondition, "patcher is not configured")
	}

	var backingSandbox domainwb.CandidateSandbox
	if strings.TrimSpace(req.GetSpaceId()) != "" && strings.TrimSpace(req.GetSandboxId()) != "" && s.targets.ResolveSandbox != nil {
		if sb, sbErr := s.targets.ResolveSandbox(req.GetSpaceId(), req.GetSandboxId()); sbErr == nil {
			backingSandbox = sb
		}
	}

	overlay := newOverlayPatchWorkspace(backingSandbox, MapByteFilesFromProto(req.GetBaseFiles()))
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
		Mutations: MapFileMutationsToProto(mutations),
	}, nil
}

func (s *Server) ProjectCandidate(ctx context.Context, req *pb.ProjectCandidateRequest) (*pb.ProjectCandidateResponse, error) {
	ts, err := s.buildSpace(req.GetThinkState(), req.GetOptions())
	if err != nil {
		return nil, err
	}
	projector, ok := ts.(domainthinkstate.CandidateProjector)
	if !ok {
		return nil, status.Error(codes.Unimplemented, "thinkstate does not implement CandidateProjector")
	}
	proj, projErr := projector.ProjectCandidate(ctx, domainthinkstate.CandidateSnapshot{
		Files:      MapStringFilesFromProto(req.GetFiles()),
		RawPayload: req.GetRawPayload(),
		Diff:       req.GetDiff(),
	})
	if projErr != nil {
		return nil, status.Error(codes.Internal, projErr.Error())
	}
	return &pb.ProjectCandidateResponse{Projection: proj}, nil
}

func (s *Server) ExtractPublicSurface(ctx context.Context, req *pb.ExtractPublicSurfaceRequest) (*pb.ExtractPublicSurfaceResponse, error) {
	ts, err := s.buildSpace(req.GetThinkState(), req.GetOptions())
	if err != nil {
		return nil, err
	}
	chal := domainthinkstate.ResolveChallenger(ts)
	if chal == nil {
		return nil, status.Error(codes.Unimplemented, "thinkstate does not implement Challenger")
	}

	reader := newMemoryWorkspaceFS(nil, MapByteFilesFromProto(req.GetFiles()))
	surface, surfErr := chal.ExtractPublicSurface(ctx, reader, req.GetTargetPaths())
	if surfErr != nil {
		return nil, status.Error(codes.Internal, surfErr.Error())
	}
	return &pb.ExtractPublicSurfaceResponse{PublicSurface: surface}, nil
}

func (s *Server) Verify(ctx context.Context, req *pb.VerifyRequest) (*pb.VerifyResponse, error) {
	if s.targets.ResolveSandbox == nil && s.targets.ResolveFS == nil {
		return nil, status.Error(codes.FailedPrecondition, "ThinkStateServer has no attached workbench target resolver for Verify")
	}

	var runner domainwb.CommandRunner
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
		cr, ok := wsFS.(domainwb.CommandRunner)
		if !ok {
			return nil, status.Error(codes.FailedPrecondition, "workspace filesystem does not implement CommandRunner")
		}
		runner = cr
	}

	timeout := time.Duration(req.GetTimeoutSeconds()) * time.Second
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	preCmds := domainthinkstate.CommandsFromStrings(req.GetPreVerify())
	verCmds := domainthinkstate.CommandsFromStrings(req.GetVerify())

	cfg := domainthinkstate.Config{
		Name:    strings.TrimSpace(req.GetThinkState()),
		Options: OptionsFromStringMap(req.GetOptions()),
		Toolchain: domainthinkstate.ToolchainConfig{
			MarkerFiles: req.GetMarkerFiles(),
			PreVerify:   preCmds,
			Verify:      verCmds,
		},
		Timeouts: domainthinkstate.TimeoutsConfig{
			VerifySeconds: int(timeout.Seconds()),
		},
		Challenge: domainthinkstate.ChallengeConfig{
			Enabled:        req.GetChallengeMode(),
			Verify:         verCmds,
			TimeoutSeconds: int(timeout.Seconds()),
		},
	}
	cfg.ApplyDefaults()

	var verifier domainthinkstate.Verifier
	if s.build != nil {
		ts := s.build(cfg)
		if req.GetChallengeMode() {
			if chal := domainthinkstate.ResolveChallenger(ts); chal != nil {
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

func (s *Server) CheckRequirements(
	ctx context.Context,
	req *pb.CheckRequirementsRequest,
) (*pb.CheckRequirementsResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}

	reqs := MapRequirementsFromProto(req.GetRequirements())
	if len(reqs) == 0 {
		return &pb.CheckRequirementsResponse{}, nil
	}

	perCheckTimeout := time.Duration(req.GetTimeoutSeconds()) * time.Second
	if perCheckTimeout <= 0 {
		perCheckTimeout = domainthinkstate.DefaultRequirementProbeTimeout
	}

	var runner domainwb.CommandRunner
	var workDir string
	if spaceID := strings.TrimSpace(req.GetSpaceId()); spaceID != "" && s.targets.ResolveFS != nil {
		if wsFS, err := s.targets.ResolveFS(spaceID); err == nil && wsFS != nil {
			if dir := wsFS.ResolvePath("."); dir != "" {
				workDir = dir
			} else if cr, ok := wsFS.(domainwb.CommandRunner); ok {
				runner = cr
			}
		}
	}

	var results []domainthinkstate.RequirementCheckResult
	if runner != nil {
		results = domainthinkstate.ProbeRequirementsWithRunner(ctx, runner, reqs, perCheckTimeout)
	} else {
		results = domainthinkstate.ProbeLocalRequirements(ctx, workDir, reqs, perCheckTimeout)
	}

	return &pb.CheckRequirementsResponse{
		Results: MapRequirementResultsToProto(results),
	}, nil
}

type memoryWorkspaceFS struct {
	tree         []domainwb.TreeEntry
	files        map[string][]byte
	mutations    map[string]FileMutation
	createdDirs  []string
	missingReads map[string]bool
}

func newMemoryWorkspaceFS(tree []domainwb.TreeEntry, seedFiles map[string][]byte) *memoryWorkspaceFS {
	files := make(map[string][]byte, len(seedFiles))
	for k, v := range seedFiles {
		clean, err := domainwb.SanitizeRelativePath(k)
		if err == nil {
			files[clean] = bytes.Clone(v)
		}
	}
	return &memoryWorkspaceFS{
		tree:         tree,
		files:        files,
		mutations:    make(map[string]FileMutation),
		missingReads: make(map[string]bool),
	}
}

func (m *memoryWorkspaceFS) ResolvePath(_ string) string { return "" }

func (m *memoryWorkspaceFS) ReadFile(ctx context.Context, p string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	clean, err := domainwb.SanitizeRelativePath(p)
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
			if clean, err := domainwb.SanitizeRelativePath(entry.Path); err == nil {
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
	clean, err := domainwb.SanitizeRelativePath(p)
	if err != nil {
		return err
	}
	cloned := bytes.Clone(data)
	m.files[clean] = cloned
	m.mutations[clean] = FileMutation{Path: clean, Content: cloned}
	return nil
}

func (m *memoryWorkspaceFS) RemoveFile(ctx context.Context, p string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	clean, err := domainwb.SanitizeRelativePath(p)
	if err != nil {
		return err
	}
	delete(m.files, clean)
	m.mutations[clean] = FileMutation{Path: clean, Deleted: true}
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
	clean, err := domainwb.SanitizeRelativePath(trimmed)
	if err != nil {
		return err
	}
	m.createdDirs = append(m.createdDirs, clean)
	return nil
}

func (m *memoryWorkspaceFS) ListTree(ctx context.Context) ([]domainwb.TreeEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(m.tree) > 0 {
		return m.tree, nil
	}
	seenDirs := make(map[string]bool)
	var entries []domainwb.TreeEntry
	for p, b := range m.files {
		d := path.Dir(p)
		for d != "." && d != "/" && d != "" {
			if !seenDirs[d] {
				seenDirs[d] = true
				entries = append(entries, domainwb.TreeEntry{
					Path:  d,
					Name:  path.Base(d),
					IsDir: true,
				})
			}
			d = path.Dir(d)
		}
		entries = append(entries, domainwb.TreeEntry{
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

func (m *memoryWorkspaceFS) Mutations() []FileMutation {
	keys := make([]string, 0, len(m.mutations))
	for k := range m.mutations {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]FileMutation, 0, len(keys))
	for _, k := range keys {
		out = append(out, m.mutations[k])
	}
	return out
}

type overlayPatchWorkspace struct {
	backing   domainwb.FileWorkspace
	seedFiles map[string][]byte
	staged    map[string][]byte
	deleted   map[string]bool
	mutations map[string]FileMutation
}

func newOverlayPatchWorkspace(backing domainwb.FileWorkspace, seedFiles map[string][]byte) *overlayPatchWorkspace {
	seeds := make(map[string][]byte, len(seedFiles))
	for k, v := range seedFiles {
		if clean, err := domainwb.SanitizeRelativePath(k); err == nil {
			seeds[clean] = bytes.Clone(v)
		}
	}
	return &overlayPatchWorkspace{
		backing:   backing,
		seedFiles: seeds,
		staged:    make(map[string][]byte),
		deleted:   make(map[string]bool),
		mutations: make(map[string]FileMutation),
	}
}

func (o *overlayPatchWorkspace) ResolvePath(p string) string {
	if o.backing != nil {
		return o.backing.ResolvePath(p)
	}
	return filepath.ToSlash(filepath.Clean(strings.TrimSpace(p)))
}

func (o *overlayPatchWorkspace) ReadFile(ctx context.Context, p string) ([]byte, error) {
	clean, err := domainwb.SanitizeRelativePath(p)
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
	clean, err := domainwb.SanitizeRelativePath(p)
	if err != nil {
		return err
	}
	cloned := bytes.Clone(data)
	delete(o.deleted, clean)
	o.staged[clean] = cloned
	o.mutations[clean] = FileMutation{
		Path:    clean,
		Content: cloned,
	}
	return nil
}

func (o *overlayPatchWorkspace) RemoveFile(_ context.Context, p string) error {
	clean, err := domainwb.SanitizeRelativePath(p)
	if err != nil {
		return err
	}
	delete(o.staged, clean)
	o.deleted[clean] = true
	o.mutations[clean] = FileMutation{
		Path:    clean,
		Deleted: true,
	}
	return nil
}

func (o *overlayPatchWorkspace) Mutations() []FileMutation {
	keys := make([]string, 0, len(o.mutations))
	for k := range o.mutations {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]FileMutation, 0, len(keys))
	for _, k := range keys {
		out = append(out, o.mutations[k])
	}
	return out
}