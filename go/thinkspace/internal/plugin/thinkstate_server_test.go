package plugin_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	pb "github.com/tinywideclouds.com/thinkspace/api/plugin/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/plugin"
	"github.com/tinywideclouds.com/thinkspace/internal/plugin/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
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

func TestThinkStateServer_StatelessRPCContractAndCheckRequirements(t *testing.T) {
	ctx := context.Background()

	caps := facade.PluginCapabilities{
		Name:                     "golang",
		Extensions:               []string{".go", ".mod"},
		MarkerFiles:              []string{"go.mod"},
		DefaultPatchFormat:       thinkstate.PatchFormatASTJSON,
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

	srv := plugin.NewThinkStateServer(
		func(cfg thinkstate.Config) thinkstate.ThinkState {
			return golang.New(cfg)
		},
		caps,
		plugin.WorkbenchTargetResolver{},
	)

	capsResp, err := srv.GetCapabilities(ctx, &pb.GetCapabilitiesRequest{ThinkState: "golang"})
	if err != nil ||
		capsResp.GetCapabilities().GetChallengeFileSuffix() != "_adversarial_test.go" ||
		!capsResp.GetCapabilities().GetSupportsCheckRequirements() {
		t.Fatalf("GetCapabilities failed: resp=%+v err=%v", capsResp, err)
	}

	// Verify CheckRequirements RPC probes real present binary (`go version`) and missing binary (`nonexistent-ts-binary-xyz`).
	reqResp, err := srv.CheckRequirements(ctx, &pb.CheckRequirementsRequest{
		ThinkState: "golang",
		Requirements: []*pb.ToolchainRequirement{
			{Id: "go", Name: "Go Toolchain", CheckCmd: "go version", RequiredFor: "safe"},
			{Id: "missing", Name: "Missing Tool", CheckCmd: "nonexistent-ts-binary-xyz --version", RequiredFor: "full", InstallHint: "install xyz"},
		},
		TimeoutSeconds: 3,
	})
	if err != nil || len(reqResp.GetResults()) != 2 {
		t.Fatalf("CheckRequirements RPC failed: resp=%+v err=%v", reqResp, err)
	}
	if !reqResp.GetResults()[0].GetSatisfied() || !strings.Contains(reqResp.GetResults()[0].GetDetail(), "go version") {
		t.Errorf("expected 'go version' requirement satisfied over gRPC, got %+v", reqResp.GetResults()[0])
	}
	if reqResp.GetResults()[1].GetSatisfied() || reqResp.GetResults()[1].GetInstallHint() != "install xyz" {
		t.Errorf("expected missing requirement to report Satisfied=false with install hint, got %+v", reqResp.GetResults()[1])
	}

	mbResp, err := srv.GenerateMapbook(ctx, &pb.GenerateMapbookRequest{
		ThinkState: "golang",
		Tree: []*pb.TreeEntry{
			{Path: "src", Name: "src", IsDir: true},
			{Path: "src/go.mod", Name: "go.mod", IsDir: false},
			{Path: "src/api/server.go", Name: "server.go", IsDir: false},
		},
	})
	if err != nil || !strings.Contains(mbResp.GetLayers()["Structural"], "src/api/server.go") {
		t.Fatalf("GenerateMapbook failed: layers=%+v err=%v", mbResp, err)
	}

	surfResp, err := srv.ExtractPublicSurface(ctx, &pb.ExtractPublicSurfaceRequest{
		ThinkState:  "golang",
		TargetPaths: []string{"src/go.mod", "src/vault/vault.go"},
		Files: []*pb.FileSnapshot{
			{Path: "src/go.mod", Content: []byte("module example.com/vault\n\ngo 1.27\n")},
			{Path: "src/vault/vault.go", Content: []byte("package vault\n\nconst secretKey = \"HIDDEN\"\n\nfunc Open(id string) error { return nil }\n")},
		},
	})
	if err != nil {
		t.Fatalf("ExtractPublicSurface failed: %v", err)
	}
	if !strings.Contains(surfResp.GetPublicSurface(), "func Open(id string) error") || strings.Contains(surfResp.GetPublicSurface(), "HIDDEN") {
		t.Errorf("unexpected public surface output:\n%s", surfResp.GetPublicSurface())
	}

	patchPayload, _ := json.Marshal(map[string]any{
		"patches": []map[string]string{{
			"file":   "src/vault/open.go",
			"action": "full_replace",
			"code":   "package vault\n\nfunc Ready() bool { return true }\n",
		}},
	})

	// 1. Stateless mode (no ResolveSandbox): ApplyPatch returns FileMutations for client to write.
	statelessPatchResp, err := srv.ApplyPatch(ctx, &pb.ApplyPatchRequest{
		ThinkState:  "golang",
		PatchFormat: thinkstate.PatchFormatASTJSON,
		LlmOutput:   string(patchPayload),
		Options:     map[string]string{"format_imports": "false"},
	})
	if err != nil {
		t.Fatalf("stateless ApplyPatch failed: %v", err)
	}
	if len(statelessPatchResp.GetMutations()) != 1 || statelessPatchResp.GetMutations()[0].GetPath() != "src/vault/open.go" {
		t.Fatalf("expected 1 returned FileMutation in stateless mode, got %+v", statelessPatchResp.GetMutations())
	}

	// 2. Shared-volume mode (ResolveSandbox present): writes once to backing sandbox and returns 0 echoed Mutations.
	sharedSB := &countingSandbox{}
	sharedSrv := plugin.NewThinkStateServer(
		func(cfg thinkstate.Config) thinkstate.ThinkState {
			return golang.New(cfg)
		},
		caps,
		plugin.WorkbenchTargetResolver{
			ResolveSandbox: func(spaceID, sandboxID string) (workbench.CandidateSandbox, error) {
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
		PatchFormat: thinkstate.PatchFormatASTJSON,
		LlmOutput:   string(patchPayload),
		Options:     map[string]string{"format_imports": "false"},
	})
	if err != nil {
		t.Fatalf("shared-volume ApplyPatch failed: %v", err)
	}
	if len(sharedPatchResp.GetMutations()) != 0 {
		t.Errorf("expected 0 echoed FileMutations when backingSandbox wrote directly to shared volume, got %d", len(sharedPatchResp.GetMutations()))
	}
	if sharedSB.writeCount != 1 || !strings.Contains(string(sharedSB.files["src/vault/open.go"]), "func Ready()") {
		t.Errorf("expected exactly 1 write to shared sandbox, got writeCount=%d content=%q", sharedSB.writeCount, string(sharedSB.files["src/vault/open.go"]))
	}
}