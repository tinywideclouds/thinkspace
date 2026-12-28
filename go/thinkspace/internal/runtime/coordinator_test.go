package runtime_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"strings"
	"testing"

	pb "github.com/tinywideclouds.com/thinkspace/api/plugin/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/runtime"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

type stubConfigStore struct {
	configs map[string]thinkstate.Config
}

func (s *stubConfigStore) GetConfig(id string) (thinkstate.Config, bool) {
	cfg, ok := s.configs[id]
	return cfg, ok
}

func (s *stubConfigStore) RegisterAdvertisedPluginYAML(_ []byte, _ string, _ string) ([]string, error) {
	return []string{"typescript"}, nil
}

type stubPluginCapabilitiesServer struct {
	pb.UnimplementedThinkStatePluginServiceServer
}

func (s *stubPluginCapabilitiesServer) GetCapabilities(context.Context, *pb.GetCapabilitiesRequest) (*pb.GetCapabilitiesResponse, error) {
	return &pb.GetCapabilitiesResponse{
		Capabilities: &pb.PluginCapabilities{
			Name:                "typescript",
			ChallengeFileSuffix: ".adversarial.spec.ts",
			DefaultConfigYaml:   "typescript:\n  version: 5\n  type: thinkstate\n  driver: plugin\n  runtime: container\n  name: typescript\n",
		},
	}, nil
}

func TestCoordinator_RegisterExternalPluginLogsContainerAvailabilityAndInspectsRuntime(t *testing.T) {
	ctx := context.Background()

	lis := bufconn.Listen(1 << 20)
	grpcSrv := grpc.NewServer()
	pb.RegisterThinkStatePluginServiceServer(grpcSrv, &stubPluginCapabilitiesServer{})
	go func() { _ = grpcSrv.Serve(lis) }()
	t.Cleanup(grpcSrv.Stop)

	bufDialer := func(_ string) (grpc.ClientConnInterface, error) {
		return grpc.NewClient(
			"passthrough:///bufnet",
			grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
				return lis.DialContext(ctx)
			}),
			grpc.WithTransportCredentials(insecure.NewCredentials()),
		)
	}

	tsCfg := thinkstate.Config{
		Name:    "typescript",
		Driver:  "plugin",
		Runtime: thinkstate.RuntimeContainer,
		Plugin:  thinkstate.PluginConfig{Image: "thinkspace/typescript-plugin:latest"},
	}
	tsCfg.ApplyDefaults()

	store := &stubConfigStore{
		configs: map[string]thinkstate.Config{"typescript": tsCfg},
	}

	t.Run("ReachableDockerReportsNeedsProvisionAndRegistersBuildHint", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))

		cm := runtime.NewContainerManager(logger, &containerMockClient{}, nil)
		coord := runtime.NewCoordinator(logger, store, cm, nil)
		coord.SetDialer(bufDialer)

		report, err := coord.RegisterExternalPlugin(ctx, "127.0.0.1:50052", "typescript", &runtime.ContainerBuildHint{
			Image:      "thinkspace/typescript-plugin:latest",
			ContextDir: "/tmp/nx",
			Dockerfile: "apps/llm-plugins/typescript/src/assets/plugin.dockerfile",
		})
		if err != nil {
			t.Fatalf("RegisterExternalPlugin failed: %v", err)
		}
		if report.ContainerState != thinkspace.ContainerStateNeedsProvision {
			t.Errorf("expected ContainerStateNeedsProvision, got %q", report.ContainerState)
		}
		if !cm.Images().HasBuildSource("thinkspace/typescript-plugin:latest") {
			t.Errorf("expected build hint registered with ContainerManager.Images()")
		}
		if !strings.Contains(logBuf.String(), "containers=needs_provision") {
			t.Errorf("expected registration log to contain containers=needs_provision, got:\n%s", logBuf.String())
		}

		// Unified ContainerInspector reports the exact same state for EvaluateScaffoldSpec
		insp := coord.ContainerInspector()
		if insp == nil {
			t.Fatalf("expected non-nil ContainerInspector")
		}
		prof := insp(ctx, "code", "main", "typescript", tsCfg)
		if prof.State != thinkspace.ContainerStateNeedsProvision || !prof.Ready {
			t.Errorf("unexpected ContainerInspector profile: %+v", prof)
		}
	})

	t.Run("OfflineDockerReportsUnavailableWithFriendlyMessage", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))

		offlineCM := runtime.NewContainerManager(logger, &containerMockClient{
			listErr: errors.New("cannot connect to the Docker daemon"),
		}, nil)
		coord := runtime.NewCoordinator(logger, store, offlineCM, nil)
		coord.SetDialer(bufDialer)

		report, err := coord.RegisterExternalPlugin(ctx, "127.0.0.1:50052", "typescript", nil)
		if err != nil {
			t.Fatalf("RegisterExternalPlugin(offline docker) failed: %v", err)
		}
		if report.ContainerState != thinkspace.ContainerStateUnavailable ||
			report.ContainerDetail != "could not connect to Docker — is it running?" {
			t.Errorf("unexpected offline report: %+v", report)
		}
		if !strings.Contains(logBuf.String(), "containers=unavailable") {
			t.Errorf("expected registration log to contain containers=unavailable, got:\n%s", logBuf.String())
		}
	})
}