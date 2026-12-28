package thinkstate_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	rtthinkstate "github.com/tinywideclouds.com/thinkspace/internal/runtime/thinkstate"
)

func TestControlServer_DedicatedLoopbackLeaseAuthAndRegistrarDelegation(t *testing.T) {
	leasePath := filepath.Join(t.TempDir(), "server.json")

	var capturedReq rtthinkstate.RegistrationRequest
	ctrl, err := rtthinkstate.StartControlServer(
		nil,
		leasePath,
		rtthinkstate.PluginRegistrarFunc(func(_ context.Context, req rtthinkstate.RegistrationRequest) ([]string, error) {
			capturedReq = req
			return []string{"typescript"}, nil
		}),
	)
	if err != nil {
		t.Fatalf("StartControlServer failed: %v", err)
	}

	rawLease, err := os.ReadFile(leasePath)
	if err != nil {
		t.Fatalf("expected server.json lease on disk: %v", err)
	}
	var diskLease rtthinkstate.ServerLease
	if err := json.Unmarshal(rawLease, &diskLease); err != nil {
		t.Fatalf("unmarshal server.json failed: %v", err)
	}

	payload, _ := json.Marshal(rtthinkstate.RegistrationRequest{
		Endpoint:   "127.0.0.1:50052",
		ThinkState: "typescript",
	})

	unauthResp, err := http.Post(diskLease.RegisterURL, "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("POST register failed: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized, got %d", unauthResp.StatusCode)
	}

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
	if capturedReq.Endpoint != "127.0.0.1:50052" || capturedReq.ThinkState != "typescript" {
		t.Errorf("unexpected RegistrationRequest: %+v", capturedReq)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := ctrl.Close(shutdownCtx); err != nil {
		t.Fatalf("ControlServer.Close failed: %v", err)
	}
	if _, statErr := os.Stat(leasePath); !os.IsNotExist(statErr) {
		t.Errorf("expected server.json to be cleaned up on Close, err=%v", statErr)
	}
}