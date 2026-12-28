package thinkstate_test

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"

	rtthinkstate "github.com/tinywideclouds.com/thinkspace/internal/runtime/thinkstate"
)

func TestServerLease_DynamicPortFallbackAndInstanceScopedCleanup(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen failed: %v", err)
	}
	defer occupied.Close()
	busyPort := occupied.Addr().(*net.TCPAddr).Port

	fallbackLn, chosenPort, err := rtthinkstate.ListenPreferredOrDynamic("127.0.0.1", busyPort)
	if err != nil {
		t.Fatalf("ListenPreferredOrDynamic failed: %v", err)
	}
	defer fallbackLn.Close()
	if chosenPort <= 0 || chosenPort == busyPort {
		t.Fatalf("expected non-zero fallback port != %d, got %d", busyPort, chosenPort)
	}

	leasePath := filepath.Join(t.TempDir(), "server.json")
	lease1, cleanup1, err := rtthinkstate.WriteServerLease(leasePath, chosenPort)
	if err != nil {
		t.Fatalf("WriteServerLease failed: %v", err)
	}
	if lease1.Token == "" || lease1.InstanceID == "" || lease1.Port != chosenPort {
		t.Fatalf("unexpected lease1 contents: %+v", lease1)
	}

	lease2, cleanup2, err := rtthinkstate.WriteServerLease(leasePath, chosenPort+1)
	if err != nil {
		t.Fatalf("second WriteServerLease failed: %v", err)
	}
	cleanup1()

	rawAfterCleanup1, err := os.ReadFile(leasePath)
	if err != nil {
		t.Fatalf("expected lease2 file to survive cleanup1: %v", err)
	}
	var decoded rtthinkstate.ServerLease
	if err := json.Unmarshal(rawAfterCleanup1, &decoded); err != nil || decoded.InstanceID != lease2.InstanceID {
		t.Fatalf("expected lease2 to remain intact, got %+v (err=%v)", decoded, err)
	}

	cleanup2()
	if _, err := os.Stat(leasePath); !os.IsNotExist(err) {
		t.Errorf("expected cleanup2 to remove own server.json, err=%v", err)
	}
}