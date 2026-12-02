package plugin_test

import (
	"context"
	"strings"
	"testing"

	pb "github.com/tinywideclouds.com/thinkspace/api/plugin/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/plugin"
	"github.com/tinywideclouds.com/thinkspace/internal/plugin/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
)

func TestThinkStateServer_StatelessRPCContract(t *testing.T) {
	ctx := context.Background()

	srv := plugin.NewThinkStateServer(
		func(cfg thinkstate.Config) thinkstate.ThinkState {
			return golang.New(cfg)
		},
		facade.PluginCapabilities{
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
		},
		plugin.WorkbenchTargetResolver{},
	)

	capsResp, err := srv.GetCapabilities(ctx, &pb.GetCapabilitiesRequest{ThinkState: "golang"})
	if err != nil || capsResp.GetCapabilities().GetChallengeFileSuffix() != "_adversarial_test.go" {
		t.Fatalf("GetCapabilities failed: resp=%+v err=%v", capsResp, err)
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
		t.Fatalf("GenerateMapbook failed: layers=%+v err=%v", mbResp.GetLayers(), err)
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
}
