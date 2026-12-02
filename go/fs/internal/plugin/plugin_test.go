package plugin_test

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/plugin"
	"github.com/tinywideclouds.com/thinkspace/internal/plugin/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

func setupContainerizedGolangStack(t *testing.T) (*plugin.WorkbenchClient, *plugin.ThinkStateClient) {
	t.Helper()
	volumeRoot := t.TempDir()

	lis := bufconn.Listen(1 << 20)
	grpcServer := grpc.NewServer()

	backends := make(map[string]*plugin.SpaceWorkbenchBackend)
	resolveBackend := func(spaceID string) (*plugin.SpaceWorkbenchBackend, error) {
		if b, ok := backends[spaceID]; ok {
			return b, nil
		}
		spaceDir := filepath.Join(volumeRoot, spaceID)
		if err := os.MkdirAll(spaceDir, 0755); err != nil {
			return nil, err
		}
		b := &plugin.SpaceWorkbenchBackend{
			FS:        workbench.New(spaceDir),
			Versioner: gitwb.NewGoGitEngine(spaceDir, true),
			Inspector: gitwb.NewGoGitInspector(spaceDir),
			RootDir:   spaceDir,
		}
		backends[spaceID] = b
		return b, nil
	}

	wbServer := plugin.NewWorkbenchServer(resolveBackend)
	wbServer.Register(grpcServer)

	tsServer := plugin.NewThinkStateServer(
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
		plugin.WorkbenchTargetResolver{
			ResolveFS: func(spaceID string) (workbench.WorkspaceFS, error) {
				b, err := resolveBackend(spaceID)
				if err != nil {
					return nil, err
				}
				return b.FS, nil
			},
			ResolveSandbox: wbServer.Sandbox,
		},
	)
	tsServer.Register(grpcServer)

	go func() {
		_ = grpcServer.Serve(lis)
	}()
	t.Cleanup(grpcServer.Stop)

	conn, err := grpc.NewClient(
		"passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("grpc.NewClient failed: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	cfg := thinkstate.Config{
		Name:    "golang",
		Driver:  "plugin",
		Runtime: thinkstate.RuntimeContainer,
		Options: map[string]any{"format_imports": true},
		Toolchain: thinkstate.ToolchainConfig{
			MarkerFiles: []string{"go.mod"},
			Verify:      []string{"go build ./...", "go test ./..."},
		},
		Roles: thinkstate.RolesConfig{
			Worker: thinkstate.WorkerConfig{
				Model:       "gemini-4-hydrogen",
				PatchFormat: thinkstate.PatchFormatASTJSON,
			},
		},
		Challenge: thinkstate.ChallengeConfig{
			Enabled:        true,
			Verify:         []string{"go test -count=1 ./..."},
			TimeoutSeconds: 15,
		},
	}
	cfg.ApplyDefaults()

	return plugin.NewWorkbenchClient("go-container-space", conn), plugin.NewThinkStateClient(cfg, conn)
}

func TestThinkStateClient_EndToEndContainerizedGolangWorkflow(t *testing.T) {
	ctx := context.Background()
	wbClient, tsClient := setupContainerizedGolangStack(t)

	if err := wbClient.InitWorkbench(ctx, "main"); err != nil {
		t.Fatalf("InitWorkbench failed: %v", err)
	}

	// 1. Initialize scaffolds src/go.mod inside the container volume
	if err := tsClient.Initialize(ctx, wbClient); err != nil {
		t.Fatalf("ThinkStateClient.Initialize failed: %v", err)
	}
	if _, err := wbClient.Snapshot(ctx, "main", "chore: init go module"); err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	// 2. EnrichBundle loads src/go.mod when #dependencies is in focus
	bundle := &cognition.ThinkBundle{}
	if err := tsClient.EnrichBundle(ctx, bundle, thinkgraph.AttentionFocus{PrimaryFocus: []string{"dependencies"}}, wbClient); err != nil {
		t.Fatalf("EnrichBundle failed: %v", err)
	}
	if len(bundle.Workbench) != 1 || bundle.Workbench[0].Path != "src/go.mod" {
		t.Fatalf("expected src/go.mod in enriched bundle, got %+v", bundle.Workbench)
	}

	// 3. Spawn remote sandbox, apply unformatted Go AST JSON patch (auto-injecting "fmt"), and Verify
	sb, err := wbClient.SpawnCandidateSandbox(ctx, "main", "cand-plugin-1")
	if err != nil {
		t.Fatalf("SpawnCandidateSandbox failed: %v", err)
	}
	defer func() { _ = sb.TearDown(ctx) }()

	patchJSON, _ := json.Marshal(map[string]any{
		"thought": "Implement Greet with fmt",
		"patches": []map[string]string{
			{
				"file":   "src/greet/greet.go",
				"action": "full_replace",
				"code":   "package greet\n\nconst internalSalt = \"PRIVATE\"\n\nfunc Greet(name string) string {\nreturn fmt.Sprintf(\"hi %s\", name)\n}\n",
			},
			{
				"file":   "src/greet/greet_test.go",
				"action": "full_replace",
				"code":   "package greet\n\nimport \"testing\"\n\nfunc TestGreet(t *testing.T) {\n\tif Greet(\"Ada\") != \"hi Ada\" {\n\t\tt.Fatal(\"mismatch\")\n\t}\n}\n",
			},
		},
	})

	if err := tsClient.Patcher().Apply(ctx, sb, string(patchJSON)); err != nil {
		t.Fatalf("Patcher.Apply over gRPC failed: %v", err)
	}

	formattedBytes, err := sb.ReadFile(ctx, "src/greet/greet.go")
	if err != nil || !strings.Contains(string(formattedBytes), `import "fmt"`) {
		t.Fatalf("expected remote goimports hook to inject \"fmt\" import, got:\n%s (err=%v)", string(formattedBytes), err)
	}

	if err := tsClient.Verifier().Verify(ctx, sb); err != nil {
		t.Fatalf("Verifier.Verify over gRPC failed: %v", err)
	}

	// 4. ProjectCandidate extracts Go AST symbols over gRPC
	proj, err := tsClient.ProjectCandidate(ctx, thinkstate.CandidateSnapshot{
		Files: map[string]string{"src/greet/greet.go": string(formattedBytes)},
	})
	if err != nil || !strings.Contains(proj, "`func Greet(name string) string`") {
		t.Fatalf("ProjectCandidate over gRPC failed: %q (err=%v)", proj, err)
	}

	// 5. Challenger blindfold + patch guard + ChallengeVerifier over gRPC
	chal := thinkstate.ResolveChallenger(tsClient)
	if chal == nil {
		t.Fatalf("expected ResolveChallenger(tsClient) to succeed when Challenge.Enabled=true")
	}
	surface, err := chal.ExtractPublicSurface(ctx, sb, []string{"src/go.mod", "src/greet/greet.go"})
	if err != nil {
		t.Fatalf("ExtractPublicSurface failed: %v", err)
	}
	if !strings.Contains(surface, "func Greet(name string) string") || strings.Contains(surface, "PRIVATE") {
		t.Errorf("unexpected Challenger public surface:\n%s", surface)
	}

	illegalProdEdit, _ := json.Marshal(map[string]any{
		"patches": []map[string]string{
			{"file": "src/greet/greet.go", "action": "full_replace", "code": "package greet\n"},
		},
	})
	if err := chal.ChallengePatcher("gemini-4-hydrogen").Apply(ctx, sb, string(illegalProdEdit)); err == nil {
		t.Fatalf("expected ChallengePatcher over gRPC to reject production file write")
	}

	validAdvPatch, _ := json.Marshal(map[string]any{
		"patches": []map[string]string{
			{
				"file":   "src/greet/greet_adversarial_test.go",
				"action": "full_replace",
				"code":   "package greet_test\n\nimport (\n\t\"testing\"\n\t\"thinkspace/app/greet\"\n)\n\nfunc TestEmptyName(t *testing.T) {\n\tif greet.Greet(\"\") != \"hi \" {\n\t\tt.Fatal(\"unexpected\")\n\t}\n}\n",
			},
		},
	})
	if err := chal.ChallengePatcher("gemini-4-hydrogen").Apply(ctx, sb, string(validAdvPatch)); err != nil {
		t.Fatalf("valid ChallengePatcher.Apply failed: %v", err)
	}
	if err := chal.ChallengeVerifier().Verify(ctx, sb); err != nil {
		t.Fatalf("ChallengeVerifier.Verify failed: %v", err)
	}

	// 6. Commit, Accept, and verify Mapbook over gRPC sees the new package
	if err := sb.ApplyDraft(ctx, "feat: greet"); err != nil {
		t.Fatalf("ApplyDraft failed: %v", err)
	}
	if err := sb.DeliverForReview(ctx); err != nil {
		t.Fatalf("DeliverForReview failed: %v", err)
	}
	if err := wbClient.Accept(ctx, "main", "cand-plugin-1", "ship greet"); err != nil {
		t.Fatalf("Accept failed: %v", err)
	}

	layers, err := tsClient.Mapbook().GenerateLayers(ctx, wbClient)
	if err != nil || !strings.Contains(layers[thinkstate.LayerStructural], "src/greet/greet.go") {
		t.Fatalf("Mapbook.GenerateLayers after Accept failed: %+v (err=%v)", layers, err)
	}
}
