package plugin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	pb "github.com/tinywideclouds.com/thinkspace/api/plugin/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/plugin"
	"github.com/tinywideclouds.com/thinkspace/internal/plugin/facade"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type stubAdvertisedPlugin struct {
	pb.UnimplementedThinkStatePluginServiceServer
}

func (s *stubAdvertisedPlugin) GetCapabilities(context.Context, *pb.GetCapabilitiesRequest) (*pb.GetCapabilitiesResponse, error) {
	return &pb.GetCapabilitiesResponse{
		Capabilities: facade.MapCapabilitiesToProto(facade.PluginCapabilities{
			Name:                "typescript",
			DefaultPatchFormat:  "ts_ast_json",
			ChallengeFileSuffix: ".adversarial.spec.ts",
			SupportsMapbook:     true,
			SupportsApplyPatch:  true,
			SupportsChallenge:   true,
			DefaultConfigYAML:   "typescript:\n  version: 1\n  type: thinkstate\n  name: typescript\n",
		}),
	}, nil
}

func TestControlServer_DedicatedLoopbackLeaseAuthAndGRPCProbe(t *testing.T) {
	pluginLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen failed: %v", err)
	}
	grpcSrv := grpc.NewServer()
	pb.RegisterThinkStatePluginServiceServer(grpcSrv, &stubAdvertisedPlugin{})
	go func() { _ = grpcSrv.Serve(pluginLn) }()
	t.Cleanup(grpcSrv.Stop)

	leasePath := filepath.Join(t.TempDir(), "server.json")

	var capturedYAML string
	var capturedEndpoint string
	var capturedSuffix string

	ctrl, err := plugin.StartControlServer(
		nil,
		leasePath,
		func(ep string) (grpc.ClientConnInterface, error) {
			return grpc.NewClient(ep, grpc.WithTransportCredentials(insecure.NewCredentials()))
		},
		func(rawYAML []byte, endpoint string, challengeSuffix string) ([]string, error) {
			capturedYAML = string(rawYAML)
			capturedEndpoint = endpoint
			capturedSuffix = challengeSuffix
			return []string{"typescript"}, nil
		},
	)
	if err != nil {
		t.Fatalf("StartControlServer failed: %v", err)
	}

	rawLease, err := os.ReadFile(leasePath)
	if err != nil {
		t.Fatalf("expected server.json lease on disk: %v", err)
	}
	var diskLease plugin.ServerLease
	if err := json.Unmarshal(rawLease, &diskLease); err != nil {
		t.Fatalf("unmarshal server.json failed: %v", err)
	}

	payload, _ := json.Marshal(plugin.RegistrationRequest{Endpoint: pluginLn.Addr().String()})

	// 1. Rejects unauthenticated POST
	unauthResp, err := http.Post(diskLease.RegisterURL, "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("POST register failed: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized, got %d", unauthResp.StatusCode)
	}

	// 2. Accepts Bearer token from server.json, probes plugin gRPC GetCapabilities, and invokes registrar
	req, _ := http.NewRequest(http.MethodPost, diskLease.RegisterURL, bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+diskLease.Token)
	authResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("authenticated POST register failed: %v", err)
	}
	defer authResp.Body.Close()
	if authResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", authResp.StatusCode)
	}

	if capturedEndpoint != pluginLn.Addr().String() || capturedSuffix != ".adversarial.spec.ts" || capturedYAML == "" {
		t.Errorf("unexpected registrar callback values: ep=%q suffix=%q yaml=%q", capturedEndpoint, capturedSuffix, capturedYAML)
	}

	// 3. Close shuts down control socket and removes server.json
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := ctrl.Close(shutdownCtx); err != nil {
		t.Fatalf("ControlServer.Close failed: %v", err)
	}
	if _, statErr := os.Stat(leasePath); !os.IsNotExist(statErr) {
		t.Errorf("expected server.json to be cleaned up on Close, err=%v", statErr)
	}
}
