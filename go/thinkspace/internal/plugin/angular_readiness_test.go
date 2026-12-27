package plugin_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/docker/docker/api/types/build"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/api/types/volume"
	"github.com/docker/go-connections/nat"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	pb "github.com/tinywideclouds.com/thinkspace/api/plugin/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/docker"
	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/plugin"
	"github.com/tinywideclouds.com/thinkspace/internal/plugin/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

const testAdvertisedAngularImage = "thinkspace/angular-plugin:latest"

type angularContainerMock struct {
	created        bool
	lastMountCount int
	lastEnv        []string
}

func (m *angularContainerMock) ImageInspectWithRaw(context.Context, string) (image.InspectResponse, []byte, error) {
	return image.InspectResponse{ID: "sha256:ng"}, nil, nil
}
func (m *angularContainerMock) ImagePull(context.Context, string, image.PullOptions) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("")), nil
}
func (m *angularContainerMock) ImageBuild(context.Context, io.Reader, build.ImageBuildOptions) (build.ImageBuildResponse, error) {
	return build.ImageBuildResponse{Body: io.NopCloser(strings.NewReader(""))}, nil
}
func (m *angularContainerMock) VolumeCreate(_ context.Context, opts volume.CreateOptions) (volume.Volume, error) {
	return volume.Volume{Name: opts.Name}, nil
}
func (m *angularContainerMock) VolumeInspect(_ context.Context, id string) (volume.Volume, error) {
	return volume.Volume{Name: id}, nil
}
func (m *angularContainerMock) ContainerCreate(_ context.Context, cfg *container.Config, hc *container.HostConfig, _ *network.NetworkingConfig, _ *ocispec.Platform, _ string) (container.CreateResponse, error) {
	m.created = true
	m.lastMountCount = len(hc.Mounts)
	m.lastEnv = cfg.Env
	return container.CreateResponse{ID: "cid-ng"}, nil
}
func (m *angularContainerMock) ContainerStart(context.Context, string, container.StartOptions) error {
	return nil
}
func (m *angularContainerMock) ContainerStop(context.Context, string, container.StopOptions) error {
	return nil
}
func (m *angularContainerMock) ContainerRemove(context.Context, string, container.RemoveOptions) error {
	return nil
}
func (m *angularContainerMock) ContainerInspect(_ context.Context, id string) (container.InspectResponse, error) {
	if !m.created || id != "cid-ng" {
		return container.InspectResponse{}, errors.New("not found")
	}
	return container.InspectResponse{
		ContainerJSONBase: &container.ContainerJSONBase{ID: "cid-ng", State: &container.State{Running: true}},
		Config:            &container.Config{Image: testAdvertisedAngularImage},
		NetworkSettings: &container.NetworkSettings{
			NetworkSettingsBase: container.NetworkSettingsBase{
				Ports: nat.PortMap{"50052/tcp": []nat.PortBinding{{HostIP: "127.0.0.1", HostPort: "55200"}}},
			},
		},
	}, nil
}
func (m *angularContainerMock) ContainerLogs(context.Context, string, container.LogsOptions) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("")), nil
}
func (m *angularContainerMock) ContainerList(context.Context, container.ListOptions) ([]container.Summary, error) {
	return nil, nil
}

type recordingMapbookPluginServer struct {
	pb.UnimplementedThinkStatePluginServiceServer
	receivedFiles       []*pb.FileSnapshot
	receivedOpts        map[string]string
	receivedEnrichFiles []*pb.FileSnapshot
	receivedEnrichTree  []*pb.TreeEntry
	receivedFmt         string
}

func (s *recordingMapbookPluginServer) GenerateMapbook(_ context.Context, req *pb.GenerateMapbookRequest) (*pb.GenerateMapbookResponse, error) {
	s.receivedFiles = req.GetFiles()
	s.receivedOpts = req.GetOptions()
	return &pb.GenerateMapbookResponse{
		Layers: map[string]string{"Structural": "Angular workspace (" + req.GetOptions()[plugin.OptionKeyMapbookTier] + ")"},
	}, nil
}

func (s *recordingMapbookPluginServer) EnrichBundle(_ context.Context, req *pb.EnrichBundleRequest) (*pb.EnrichBundleResponse, error) {
	s.receivedEnrichFiles = req.GetExistingWorkbench()
	s.receivedEnrichTree = req.GetTree()
	for _, tag := range req.GetPrimaryFocus() {
		if strings.EqualFold(strings.TrimPrefix(tag, "#"), "dependencies") {
			return &pb.EnrichBundleResponse{
				RequestedPaths: []string{"angular.json"},
			}, nil
		}
	}
	return &pb.EnrichBundleResponse{}, nil
}

func (s *recordingMapbookPluginServer) GetCapabilities(context.Context, *pb.GetCapabilitiesRequest) (*pb.GetCapabilitiesResponse, error) {
	return &pb.GetCapabilitiesResponse{
		Capabilities: facade.MapCapabilitiesToProto(facade.PluginCapabilities{
			Name:                "angular",
			Extensions:          []string{".ts", ".html", ".scss"},
			MarkerFiles:         []string{"angular.json", "package.json"},
			DefaultPatchFormat:  "ts_ast_json",
			ChallengeFileSuffix: ".adversarial.spec.ts",
			SupportsMapbook:     true,
			SupportsApplyPatch:  true,
		}),
	}, nil
}

func (s *recordingMapbookPluginServer) ApplyPatch(_ context.Context, req *pb.ApplyPatchRequest) (*pb.ApplyPatchResponse, error) {
	s.receivedFmt = req.GetPatchFormat()
	return &pb.ApplyPatchResponse{}, nil
}

func TestAngularPluginReadiness_LargePayloadsNodeModulesExclusionCapabilitiesAndMultiRepoHeads(t *testing.T) {
	ctx := context.Background()
	volumeRoot := t.TempDir()

	lis := bufconn.Listen(1 << 20)
	grpcServer := grpc.NewServer(plugin.DefaultServerOptions()...)

	backends := make(map[string]*plugin.SpaceWorkbenchBackend)
	wbServer := plugin.NewWorkbenchServer(func(spaceID string) (*plugin.SpaceWorkbenchBackend, error) {
		if b, ok := backends[spaceID]; ok {
			return b, nil
		}
		spaceDir := filepath.Join(volumeRoot, spaceID)
		_ = os.MkdirAll(spaceDir, 0755)
		b := &plugin.SpaceWorkbenchBackend{
			FS:        workbench.New(spaceDir),
			Versioner: gitwb.NewGoGitEngine(spaceDir, true),
			Inspector: gitwb.NewGoGitInspector(spaceDir),
			RootDir:   spaceDir,
		}
		backends[spaceID] = b
		return b, nil
	})
	wbServer.Register(grpcServer)

	angularSrv := &recordingMapbookPluginServer{}
	pb.RegisterThinkStatePluginServiceServer(grpcServer, angularSrv)

	go func() { _ = grpcServer.Serve(lis) }()
	t.Cleanup(grpcServer.Stop)

	conn, err := grpc.NewClient(
		"passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		plugin.DefaultDialCallOptions(),
	)
	if err != nil {
		t.Fatalf("grpc.NewClient failed: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	wbClient := plugin.NewWorkbenchClient("angular-space", conn)
	if err := wbClient.InitWorkbench(ctx, "main"); err != nil {
		t.Fatalf("InitWorkbench failed: %v", err)
	}

	// 1. Write and read a 6.5 MB package-lock.json over gRPC (exceeds default 4 MB gRPC cap!)
	largeLockfile := bytes.Repeat([]byte(`{"name":"@angular/core"}`+"\n"), 260000)
	if err := wbClient.WriteFile(ctx, "package-lock.json", largeLockfile); err != nil {
		t.Fatalf("WriteFile(6.5MB package-lock.json) over gRPC failed: %v", err)
	}
	readBack, err := wbClient.ReadFile(ctx, "package-lock.json")
	if err != nil || len(readBack) != len(largeLockfile) {
		t.Fatalf("ReadFile(6.5MB package-lock.json) over gRPC failed: len=%d err=%v", len(readBack), err)
	}
	if _, err := wbClient.Snapshot(ctx, "main", "chore: add lockfile"); err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	// 2. MountRepo rejects path traversal names like "../escape"
	if err := wbClient.MountRepo(ctx, workbench.RepoMount{Name: "../escape", RepoURL: "https://example.com/x.git"}); err == nil {
		t.Errorf("expected MountRepo to reject '../escape' mount name")
	}

	// 3. WorkbenchRouter implements MultiHeadInspector.Heads(ctx)
	var useRemote atomic.Bool
	useRemote.Store(true)
	router := plugin.NewWorkbenchRouter(nil, nil, nil, func(context.Context) (*plugin.WorkbenchClient, error) {
		if useRemote.Load() {
			return wbClient, nil
		}
		return nil, nil
	})
	var multiInsp workbench.MultiHeadInspector = router
	heads, err := multiInsp.Heads(ctx)
	if err != nil || heads["workbench"] == "" {
		t.Errorf("expected WorkbenchRouter.Heads to delegate to remote MultiHeadInspector, got %+v (err=%v)", heads, err)
	}

	// 4. Local-FS Angular plugin snapshot skips node_modules/ & .angular/, and negotiates DefaultPatchFormat + ChallengeFileSuffix
	localAngularDir := t.TempDir()
	for rel, content := range map[string]string{
		"angular.json":                        `{"version":1}`,
		"src/app/app.component.ts":            `export class AppComponent {}`,
		"node_modules/@angular/core/index.js": `// 30,000 files ignored`,
		".angular/cache/v19/cache.json":       `{}`,
	} {
		full := filepath.Join(localAngularDir, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(full), 0755)
		_ = os.WriteFile(full, []byte(content), 0644)
	}

	ngCfg := thinkstate.Config{
		Name:      "angular",
		Driver:    "plugin",
		Runtime:   thinkstate.RuntimeContainer,
		Challenge: thinkstate.ChallengeConfig{Enabled: true},
	}
	ngCfg.ApplyDefaults()
	tsClient := plugin.NewThinkStateClient(ngCfg, conn)

	if !tsClient.IsChallengeFile("src/app/app.component.adversarial.spec.ts") {
		t.Errorf("expected IsChallengeFile to honor remote capability ChallengeFileSuffix '.adversarial.spec.ts'")
	}

	if _, err := tsClient.Mapbook().GenerateLayers(ctx, workbench.New(localAngularDir)); err != nil {
		t.Fatalf("GenerateLayers failed: %v", err)
	}
	for _, snap := range angularSrv.receivedFiles {
		if strings.Contains(snap.GetPath(), "node_modules") || strings.Contains(snap.GetPath(), ".angular") {
			t.Errorf("forbidden cache/dependency file %q leaked into gRPC GenerateMapbook snapshot!", snap.GetPath())
		}
	}

	_ = tsClient.Patcher().Apply(ctx, workbench.New(localAngularDir), `{"patches":[]}`)
	if angularSrv.receivedFmt != "ts_ast_json" {
		t.Errorf("expected Patcher to negotiate remote DefaultPatchFormat 'ts_ast_json', got %q", angularSrv.receivedFmt)
	}

	// 5. ContainerManager mounts plugin-advertised Plugin.CacheMounts + Image + Env without hardcoding language names in Go
	mockDocker := &angularContainerMock{}
	cm := docker.NewContainerManager(nil, mockDocker, nil)
	cm.SetReadinessProber(func(context.Context, string) error { return nil })
	ngCfg.Plugin.Image = testAdvertisedAngularImage
	ngCfg.Plugin.CacheMounts = map[string]string{
		"thinkspace-cache-npm": "/home/thinkspace/.npm",
		"thinkspace-cache-ng":  "/workspace/.angular/cache",
	}
	ngCfg.Plugin.Env = map[string]string{"NG_CLI_ANALYTICS": "false"}
	if _, err := cm.EnsurePlugin(ctx, ngCfg, thinkspace.PullAlways, nil); err != nil {
		t.Fatalf("EnsurePlugin(angular) failed: %v", err)
	}
	if mockDocker.lastMountCount != 3 {
		t.Errorf("expected 3 mounts (/workspace + 2 plugin-advertised cache_mounts), got %d", mockDocker.lastMountCount)
	}
	if len(mockDocker.lastEnv) != 1 || mockDocker.lastEnv[0] != "NG_CLI_ANALYTICS=false" {
		t.Errorf("expected NG_CLI_ANALYTICS=false env var on container, got %v", mockDocker.lastEnv)
	}
}

func TestThinkStateClient_TieredMapbookAndLazyTreeFirstEnrichBundle(t *testing.T) {
	ctx := context.Background()
	lis := bufconn.Listen(1 << 20)
	grpcServer := grpc.NewServer(plugin.DefaultServerOptions()...)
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
		plugin.DefaultDialCallOptions(),
	)
	if err != nil {
		t.Fatalf("grpc.NewClient failed: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	localDir := t.TempDir()
	for rel, content := range map[string]string{
		"angular.json":             `{"version":1}`,
		"tsconfig.json":            `{"compilerOptions":{"strict":true}}`,
		"src/app/heavy.service.ts": `export class HeavyService { run(): number { return 42; } }`,
	} {
		full := filepath.Join(localDir, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(full), 0755)
		_ = os.WriteFile(full, []byte(content), 0644)
	}
	ws := workbench.New(localDir)

	cfg := thinkstate.Config{Name: "typescript", Driver: "plugin"}
	cfg.ApplyDefaults()
	tsClient := plugin.NewThinkStateClient(cfg, conn)

	// 1. Compact Mapbook forwards mapbook_tier="compact" and skips snapshotting heavy.service.ts!
	compactLayers, err := thinkstate.GenerateMapbookLayers(ctx, tsClient.Mapbook(), ws, thinkstate.MapbookTierCompact)
	if err != nil {
		t.Fatalf("GenerateMapbookLayers(compact) failed: %v", err)
	}
	if recSrv.receivedOpts[plugin.OptionKeyMapbookTier] != "compact" ||
		!strings.Contains(compactLayers[thinkstate.LayerStructural], "(compact)") {
		t.Errorf("expected mapbook_tier='compact', got opts=%+v layers=%+v", recSrv.receivedOpts, compactLayers)
	}
	for _, snap := range recSrv.receivedFiles {
		if strings.HasSuffix(snap.GetPath(), ".ts") {
			t.Errorf("expected compact stateless Mapbook not to snapshot .ts source files, got %q", snap.GetPath())
		}
	}

	// 2. Full Mapbook forwards mapbook_tier="full" and includes .ts source snapshots for AST contract extraction.
	fullLayers, err := thinkstate.GenerateMapbookLayers(ctx, tsClient.Mapbook(), ws, thinkstate.MapbookTierFull)
	if err != nil {
		t.Fatalf("GenerateMapbookLayers(full) failed: %v", err)
	}
	if recSrv.receivedOpts[plugin.OptionKeyMapbookTier] != "full" ||
		!strings.Contains(fullLayers[thinkstate.LayerStructural], "(full)") {
		t.Errorf("expected mapbook_tier='full', got opts=%+v layers=%+v", recSrv.receivedOpts, fullLayers)
	}
	sawTS := false
	for _, snap := range recSrv.receivedFiles {
		if snap.GetPath() == "src/app/heavy.service.ts" {
			sawTS = true
		}
	}
	if !sawTS {
		t.Errorf("expected full stateless Mapbook to include src/app/heavy.service.ts snapshot")
	}

	// 3. EnrichBundle sends Tree with 0 unsolicited source file snapshots and pulls RequestedPaths on demand!
	bundle := &cognition.ThinkBundle{}
	if err := tsClient.EnrichBundle(ctx, bundle, thinkgraph.AttentionFocus{PrimaryFocus: []string{"#dependencies"}}, ws); err != nil {
		t.Fatalf("EnrichBundle failed: %v", err)
	}
	if len(recSrv.receivedEnrichFiles) != 0 {
		t.Errorf("expected 0 eager file snapshots sent into EnrichBundle, got %d", len(recSrv.receivedEnrichFiles))
	}
	if len(recSrv.receivedEnrichTree) == 0 {
		t.Errorf("expected workspace Tree entries forwarded to EnrichBundle")
	}
	if len(bundle.Workbench) != 1 || bundle.Workbench[0].Path != "angular.json" {
		t.Errorf("expected RequestedPaths ['angular.json'] materialized into bundle.Workbench, got %+v", bundle.Workbench)
	}
}