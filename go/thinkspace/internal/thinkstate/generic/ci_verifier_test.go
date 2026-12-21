package generic_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/generic"
)

func TestCIVerifier_PreVerifyNonStrictStrictVerifyAndContextCancellation(t *testing.T) {
	ctx := context.Background()

	verifier := generic.NewCIVerifier(thinkstate.ToolchainConfig{
		PreVerify: []thinkstate.VerifyCommand{{Cmd: "fmt-tool", SafeLocal: true}},
		Verify:    []thinkstate.VerifyCommand{{Cmd: "check-tool", SafeLocal: true}},
	}, 0)

	if err := verifier.Verify(ctx, nil); err == nil {
		t.Fatalf("expected error when command runner is nil")
	}

	ws := newGenericMockWorkspace()
	ws.failCmds["fmt-tool"] = errors.New("formatter warning")

	if err := verifier.Verify(ctx, ws); err != nil {
		t.Fatalf("expected non-strict PreVerify failure to be tolerated when Verify passes, got: %v", err)
	}
	if len(ws.executedCmds) != 2 {
		t.Errorf("expected both fmt-tool and check-tool to run, got %v", ws.executedCmds)
	}

	ws.failCmds["check-tool"] = errors.New("exit status 1")
	if err := verifier.Verify(ctx, ws); err == nil || !strings.Contains(err.Error(), "[VERIFY] check-tool: FAILED") {
		t.Fatalf("expected strict Verify failure trace, got: %v", err)
	}

	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	if cancelErr := verifier.Verify(cancelCtx, ws); !errors.Is(cancelErr, context.Canceled) {
		t.Fatalf("expected CIVerifier to propagate context.Canceled on cancelled turn, got: %v", cancelErr)
	}
}

func TestCIVerifier_VerifyLevelsSkipUntrustedInSafeAndSkipAllInNone(t *testing.T) {
	ws := newGenericMockWorkspace()
	ws.failCmds["npm ci"] = errors.New("should never execute in safe mode")
	ws.failCmds["npx vitest run"] = errors.New("should never execute in safe mode")

	ver := generic.NewCIVerifier(thinkstate.ToolchainConfig{
		PreVerify: []thinkstate.VerifyCommand{
			{Cmd: "npm ci"},
		},
		Verify: []thinkstate.VerifyCommand{
			{Cmd: "npx tsc --noEmit", SafeLocal: true},
			{Cmd: "npx vitest run"},
		},
	}, 5*time.Second)

	safeCtx := thinkstate.WithVerifyLevel(context.Background(), thinkstate.VerifyLevelSafe)
	if err := ver.Verify(safeCtx, ws); err != nil {
		t.Fatalf("expected Safe mode Verify to skip untrusted commands and run safe tsc check, got: %v", err)
	}
	if len(ws.executedCmds) != 1 || ws.executedCmds[0] != "npx tsc --noEmit" {
		t.Fatalf("expected only ['npx tsc --noEmit'] to execute in safe mode, got %v", ws.executedCmds)
	}

	// Draft (VerifyLevelNone) skips even safe_local: true commands without executing any subprocesses.
	wsNone := newGenericMockWorkspace()
	wsNone.failCmds["npx tsc --noEmit"] = errors.New("should never execute in none/draft mode")
	noneCtx := thinkstate.WithVerifyLevel(context.Background(), thinkstate.VerifyLevelNone)
	if err := ver.Verify(noneCtx, wsNone); err != nil {
		t.Fatalf("expected VerifyLevelNone to skip verification cleanly, got: %v", err)
	}
	if len(wsNone.executedCmds) != 0 {
		t.Errorf("expected 0 executed commands in VerifyLevelNone, got %v", wsNone.executedCmds)
	}

	// All-untrusted command list in Safe mode results in 0 runnable commands and continues cleanly.
	wsAllUntrusted := newGenericMockWorkspace()
	verAllUntrusted := generic.NewCIVerifier(thinkstate.ToolchainConfig{
		Verify: []thinkstate.VerifyCommand{
			{Cmd: "npx vitest run"},
		},
	}, 5*time.Second)
	if err := verAllUntrusted.Verify(safeCtx, wsAllUntrusted); err != nil {
		t.Fatalf("expected zero runnable operations in safe mode to continue cleanly, got: %v", err)
	}
	if len(wsAllUntrusted.executedCmds) != 0 {
		t.Errorf("expected 0 executed commands, got %v", wsAllUntrusted.executedCmds)
	}
}

func TestCIVerifier_PreservesQuotedCommandArguments(t *testing.T) {
	ws := newGenericMockWorkspace()
	ver := generic.NewCIVerifier(thinkstate.ToolchainConfig{
		Verify: []thinkstate.VerifyCommand{{Cmd: `go test -ldflags "-X main.env=ci" -run 'TestAlpha|TestBeta' ./...`}},
	}, 5*time.Second)

	if err := ver.Verify(context.Background(), ws); err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if len(ws.recordedArgv) != 1 {
		t.Fatalf("expected 1 command execution, got %d", len(ws.recordedArgv))
	}
	got := ws.recordedArgv[0]
	if len(got) != 7 || got[3] != "-X main.env=ci" || got[5] != "TestAlpha|TestBeta" {
		t.Errorf("expected quoted args preserved intact, got %#v", got)
	}
}

func TestCIVerifier_MarkerFilesScopedExecution(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	for _, mod := range []string{"go-server/src", "services/worker"} {
		dir := filepath.Join(root, filepath.FromSlash(mod))
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatalf("MkdirAll failed: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module test\n"), 0644); err != nil {
			t.Fatalf("WriteFile failed: %v", err)
		}
	}

	ws := newGenericMockWorkspace()
	ws.rootDir = root

	verifier := generic.NewCIVerifier(thinkstate.ToolchainConfig{
		MarkerFiles: []string{"go.mod"},
		Verify:      []thinkstate.VerifyCommand{{Cmd: "go version", SafeLocal: true}},
	}, 5*time.Second)

	if err := verifier.Verify(ctx, ws); err != nil {
		t.Fatalf("expected marker-scoped verification to succeed across discovered modules, got: %v", err)
	}
}