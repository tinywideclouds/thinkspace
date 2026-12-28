package thinkstate_test

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pb "github.com/tinywideclouds.com/thinkspace/api/plugin/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/runtime/rpc"
	rtthinkstate "github.com/tinywideclouds.com/thinkspace/internal/runtime/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	domainthinkstate "github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
	domainwb "github.com/tinywideclouds.com/thinkspace/internal/workbench"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

type countingSandbox struct {
	files      map[string][]byte
	writeCount int
}

func (s *countingSandbox) ResolvePath(p string) string { return p }
func (s *countingSandbox) ReadFile(_ context.Context, p string) ([]byte, error) {
	b, ok := s.files[p]
	if !ok {
		return nil, os.ErrNotExist
	}
	return append([]byte(nil), b...), nil
}
func (s *countingSandbox) WriteFile(_ context.Context, p string, data []byte) error {
	s.writeCount++
	if s.files == nil {
		s.files = make(map[string][]byte)
	}
	s.files[p] = append([]byte(nil), data...)
	return nil
}
func (s *countingSandbox) RemoveFile(_ context.Context, p string) error {
	delete(s.files, p)
	return nil
}
func (s *countingSandbox) ExecuteCommand(context.Context, string, ...string) (string, error) {
	return "", nil
}
func (s *countingSandbox) ApplyDraft(context.Context, string) error { return nil }
func (s *countingSandbox) DeliverForReview(context.Context) error   { return nil }
func (s *countingSandbox) TearDown(context.Context) error           { return nil }

type recordingMapbookPluginServer struct {
	pb.UnimplementedThinkStatePluginServiceServer
	receivedFiles       []*pb.FileSnapshot
	receivedOpts        map[string]string
	receivedEnrichFiles []*pb.FileSnapshot
	receivedEnrichTree  []*pb.TreeEntry
}

func (s *recordingMapbookPluginServer) GenerateMapbook(_ context.Context, req *pb.GenerateMapbookRequest) (*pb.GenerateMapbookResponse, error) {
	s.receivedFiles = req.GetFiles()
	s.receivedOpts = req.GetOptions()
	return &pb.GenerateMapbookResponse{
		Layers: map[string]string{"Structural": "Workspace (" + req.GetOptions()[rtthinkstate.OptionKeyMapbookTier] + ")"},
	}, nil
}

func (s *recordingMapbookPluginServer) EnrichBundle(_ context.Context, req *pb.EnrichBundleRequest) (*pb.EnrichBundleResponse, error) {
	s.receivedEnrichFiles = req.GetExistingWorkbench()
	s.receivedEnrichTree = req.GetTree()
	return &pb.EnrichBundleResponse{RequestedPaths: []string{"tsconfig.json"}}, nil
}

func TestServer_StatelessRPCContractCheckRequirementsAndTieredClientMapbook(t *testing.T) {
	ctx := context.Background()

	caps := rtthinkstate.Capabilities{
		Name:                     "golang",
		Extensions:               []string{".go", ".mod"},
		MarkerFiles:              []string{"go.mod"},
		DefaultPatchFormat:       domainthinkstate.PatchFormatASTJSON,
		ChallengeFileSuffix:      "_adversarial_test.go",
		SupportsInitialize:       true,
		SupportsMapbook:          true,
		SupportsEnrichBundle:     true,
		SupportsApplyPatch:       true,
		SupportsProjectCandidate: true,
		SupportsPublicSurface:    true,
		SupportsVerify:           true,
		SupportsChallenge:        true,
	}

	srv := rtthinkstate.NewServer(
		func(cfg domainthinkstate.Config) domainthinkstate.ThinkState {
			return golang.New(cfg)
		},
		caps,
		rtthinkstate.WorkbenchTargetResolver{},
	)

	reqResp, err := srv.CheckRequirements(ctx, &pb.CheckRequirementsRequest{
		ThinkState: "golang",
		Requirements: []*pb.ToolchainRequirement{
			{Id: "go", Name: "Go Toolchain", CheckCmd: "go version", RequiredFor: "safe"},
			{Id: "missing", Name: "Missing Tool", CheckCmd: "nonexistent-binary-xyz --version", RequiredFor: "full", InstallHint: "install xyz"},
		},
		TimeoutSeconds: 3,
	})
	if err != nil || len(reqResp.GetResults()) != 2 || !reqResp.GetResults()[0].GetSatisfied() || reqResp.GetResults()[1].GetSatisfied() {
		t.Fatalf("CheckRequirements RPC failed: resp=%+v err=%v", reqResp, err)
	}

	patchPayload, _ := json.Marshal(map[string]any{
		"patches": []map[string]string{{
			"file":   "src/vault/open.go",
			"action": "full_replace",
			"code":   "package vault\n\nfunc Ready() bool { return true }\n",
		}},
	})

	sharedSB := &countingSandbox{}
	sharedSrv := rtthinkstate.NewServer(
		func(cfg domainthinkstate.Config) domainthinkstate.ThinkState {
			return golang.New(cfg)
		},
		caps,
		rtthinkstate.WorkbenchTargetResolver{
			ResolveSandbox: func(spaceID, sandboxID string) (domainwb.CandidateSandbox, error) {
				if spaceID == "go-space" && sandboxID == "cand-1" {
					return sharedSB, nil
				}
				return nil, os.ErrNotExist
			},
		},
	)
	sharedPatchResp, err := sharedSrv.ApplyPatch(ctx, &pb.ApplyPatchRequest{
		SpaceId:     "go-space",
		SandboxId:   "cand-1",
		ThinkState:  "golang",
		PatchFormat: domainthinkstate.PatchFormatASTJSON,
		LlmOutput:   string(patchPayload),
		Options:     map[string]string{"format_imports": "false"},
	})
	if err != nil || len(sharedPatchResp.GetMutations()) != 0 || sharedSB.writeCount != 1 {
		t.Fatalf("shared-volume ApplyPatch failed: muts=%d writes=%d err=%v", len(sharedPatchResp.GetMutations()), sharedSB.writeCount, err)
	}

	// Verify Client tiered mapbook + EnrichBundle over bufconn
	lis := bufconn.Listen(1 << 20)
	grpcServer := grpc.NewServer(rpc.DefaultServerOptions()...)
	recSrv := &recordingMapbookPluginServer{}
	pb.RegisterThinkStatePluginServiceServer(grpcServer, recSrv)
	go func() { _ = grpcServer.Serve(lis) }()
	t.Cleanup(grpcServer.Stop)

	conn, err := grpc.NewClient(
		"passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		rpc.DefaultDialCallOptions(),
	)
	if err != nil {
		t.Fatalf("grpc.NewClient failed: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	localDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(localDir, "tsconfig.json"), []byte(`{"compilerOptions":{}}`), 0644)
	_ = os.MkdirAll(filepath.Join(localDir, "src"), 0755)
	_ = os.WriteFile(filepath.Join(localDir, "src", "heavy.ts"), []byte(`export const x = 1;`), 0644)
	ws := domainwb.New(localDir)

	cfg := domainthinkstate.Config{Name: "typescript", Driver: "plugin"}
	cfg.ApplyDefaults()
	cli := rtthinkstate.NewClient(cfg, conn)

	compactLayers, err := domainthinkstate.GenerateMapbookLayers(ctx, cli.Mapbook(), ws, domainthinkstate.MapbookTierCompact)
	if err != nil || !strings.Contains(compactLayers[domainthinkstate.LayerStructural], "(compact)") {
		t.Fatalf("GenerateMapbookLayers(compact) failed: %+v (err=%v)", compactLayers, err)
	}
	for _, snap := range recSrv.receivedFiles {
		if strings.HasSuffix(snap.GetPath(), ".ts") {
			t.Errorf("expected compact mapbook not to snapshot .ts files, got %q", snap.GetPath())
		}
	}

	bundle := &cognition.ThinkBundle{}
	if err := cli.EnrichBundle(ctx, bundle, thinkgraph.AttentionFocus{PrimaryFocus: []string{"#dependencies"}}, ws); err != nil {
		t.Fatalf("EnrichBundle failed: %v", err)
	}
	if len(bundle.Workbench) != 1 || bundle.Workbench[0].Path != "tsconfig.json" {
		t.Errorf("expected tsconfig.json materialized into bundle.Workbench, got %+v", bundle.Workbench)
	}
}