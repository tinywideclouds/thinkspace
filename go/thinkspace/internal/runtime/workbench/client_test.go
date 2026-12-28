package workbench_test

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/runtime/rpc"
	rtworkbench "github.com/tinywideclouds.com/thinkspace/internal/runtime/workbench"
	domainwb "github.com/tinywideclouds.com/thinkspace/internal/workbench"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

func setupBufconnWorkbench(t *testing.T) (*rtworkbench.Client, string) {
	t.Helper()
	volumeRoot := t.TempDir()

	lis := bufconn.Listen(1 << 20)
	grpcServer := grpc.NewServer(rpc.DefaultServerOptions()...)

	backends := make(map[string]*rtworkbench.SpaceBackend)
	wbServer := rtworkbench.NewServer(func(spaceID string) (*rtworkbench.SpaceBackend, error) {
		if b, ok := backends[spaceID]; ok {
			return b, nil
		}
		spaceDir := filepath.Join(volumeRoot, spaceID)
		if err := os.MkdirAll(spaceDir, 0755); err != nil {
			return nil, err
		}
		b := &rtworkbench.SpaceBackend{
			FS:        domainwb.New(spaceDir),
			Versioner: gitwb.NewGoGitEngine(spaceDir, true),
			Inspector: gitwb.NewGoGitInspector(spaceDir),
			RootDir:   spaceDir,
		}
		backends[spaceID] = b
		return b, nil
	})
	wbServer.Register(grpcServer)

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
		rpc.DefaultDialCallOptions(),
	)
	if err != nil {
		t.Fatalf("grpc.NewClient failed: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	return rtworkbench.NewClient("golang-space", conn), volumeRoot
}

func TestClient_FullRemoteGitSandboxLifecycleAndLargePayloads(t *testing.T) {
	ctx := context.Background()
	client, volumeRoot := setupBufconnWorkbench(t)

	if got := client.ResolvePath("src/main.go"); got != "" {
		t.Fatalf("expected remote ResolvePath to return empty string, got %q", got)
	}

	if err := client.InitWorkbench(ctx, "main"); err != nil {
		t.Fatalf("InitWorkbench failed: %v", err)
	}

	if _, err := client.ReadFile(ctx, "src/missing.go"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist on missing remote file, got: %v", err)
	}

	// Verify >4MB lockfile transfer over rpc.DefaultServerOptions() + rpc.DefaultDialCallOptions()
	largeLock := bytes.Repeat([]byte(`{"name":"@angular/core"}`+"\n"), 220000)
	if err := client.WriteFile(ctx, "package-lock.json", largeLock); err != nil {
		t.Fatalf("WriteFile(>5MB package-lock.json) failed: %v", err)
	}
	if readBack, err := client.ReadFile(ctx, "package-lock.json"); err != nil || len(readBack) != len(largeLock) {
		t.Fatalf("ReadFile(>5MB package-lock.json) failed: len=%d err=%v", len(readBack), err)
	}
	_ = client.RemoveFile(ctx, "package-lock.json")

	if err := client.MountRepo(ctx, domainwb.RepoMount{Name: "../escape", RepoURL: "https://example.com/x.git"}); err == nil {
		t.Errorf("expected MountRepo to reject '../escape' traversal mount name")
	}

	if err := client.MkdirAll(ctx, "src"); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := client.WriteFile(ctx, "src/go.mod", []byte("module remoteapp\n\ngo 1.24\n")); err != nil {
		t.Fatalf("WriteFile(go.mod) failed: %v", err)
	}
	sha, err := client.Snapshot(ctx, "main", "chore: seed go.mod")
	if err != nil || sha == "" {
		t.Fatalf("Snapshot failed: sha=%q err=%v", sha, err)
	}

	sb, err := client.SpawnCandidateSandbox(ctx, "main", "cand-remote-1")
	if err != nil {
		t.Fatalf("SpawnCandidateSandbox failed: %v", err)
	}

	if err := sb.WriteFile(ctx, "src/add.go", []byte("package add\n\nfunc Add(a, b int) int { return a + b }\n")); err != nil {
		t.Fatalf("sandbox WriteFile failed: %v", err)
	}
	if err := sb.WriteFile(ctx, "src/scratch.go", []byte("package add\n")); err != nil {
		t.Fatalf("sandbox WriteFile(scratch) failed: %v", err)
	}
	if err := sb.RemoveFile(ctx, "src/scratch.go"); err != nil {
		t.Fatalf("sandbox RemoveFile failed: %v", err)
	}

	scoped, ok := sb.(domainwb.ScopedCommandRunner)
	if !ok {
		t.Fatalf("expected remote sandbox to implement ScopedCommandRunner")
	}
	if out, cmdErr := scoped.ExecuteCommandInDir(ctx, "src", "go", "build", "./..."); cmdErr != nil {
		t.Fatalf("remote sandbox 'go build ./...' failed: %v (%s)", cmdErr, out)
	}

	if err := sb.ApplyDraft(ctx, "feat: add package"); err != nil {
		t.Fatalf("ApplyDraft failed: %v", err)
	}
	if err := sb.DeliverForReview(ctx); err != nil {
		t.Fatalf("DeliverForReview failed: %v", err)
	}
	if err := sb.TearDown(ctx); err != nil {
		t.Fatalf("TearDown failed: %v", err)
	}

	diff, err := client.ReadCandidateDiff(ctx, "main", "cand-remote-1")
	if err != nil || !strings.Contains(diff, "func Add(a, b int) int") || strings.Contains(diff, "scratch.go") {
		t.Fatalf("unexpected candidate diff:\n%s\n(err=%v)", diff, err)
	}

	exp := domainwb.NewExplorer(client, client, client)
	refPreview, err := exp.InspectFile(ctx, "main", "candidate/cand-remote-1", "src/add.go")
	if err != nil || !strings.Contains(refPreview.Content, "func Add") {
		t.Fatalf("Explorer.InspectFile over gRPC failed: %+v (err=%v)", refPreview, err)
	}

	if err := client.Accept(ctx, "main", "cand-remote-1", "ship remote candidate"); err != nil {
		t.Fatalf("Accept failed: %v", err)
	}

	tree, err := client.ListTree(ctx)
	if err != nil || len(tree) != 3 {
		t.Fatalf("expected [src, src/add.go, src/go.mod] in live remote tree, got %+v (err=%v)", tree, err)
	}

	onVolume := filepath.Join(volumeRoot, "golang-space", "src", "add.go")
	if _, statErr := os.Stat(onVolume); statErr != nil {
		t.Errorf("expected accepted file materialized inside remote volume root: %v", statErr)
	}
}