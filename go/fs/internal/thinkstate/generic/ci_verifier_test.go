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
		PreVerify: []thinkstate.VerifyCommand{{Cmd: "fmt-tool"}},
		Verify:    []thinkstate.VerifyCommand{{Cmd: "check-tool"}},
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

func TestCIVerifier_SafeLocalSkipsUnsafeLocalOperationsAndContinuesWhenZeroRemain(t *testing.T) {
	ws := newGenericMockWorkspace()
	ws.failCmds["npx vitest run"] = errors.New("should never execute in safe local mode")

	ver := generic.NewCIVerifier(thinkstate.ToolchainConfig{
		PreVerify: []thinkstate.VerifyCommand{
			{Cmd: "npm ci", UnsafeLocal: true},
		},
		Verify: []thinkstate.VerifyCommand{
			{Cmd: "npx tsc --noEmit"},
			{Cmd: "npx vitest run", UnsafeLocal: true},
		},
	}, 5*time.Second)

	safeCtx := thinkstate.WithSafeLocal(context.Background(), true)
	if err := ver.Verify(safeCtx, ws); err != nil {
		t.Fatalf("expected SafeLocal Verify to skip unsafe_local commands and run safe tsc check, got: %v", err)
	}
	if len(ws.executedCmds) != 1 || ws.executedCmds[0] != "npx tsc --noEmit" {
		t.Fatalf("expected only ['npx tsc --noEmit'] to execute in safe local mode, got %v", ws.executedCmds)
	}

	wsAllUnsafe := newGenericMockWorkspace()
	verAllUnsafe := generic.NewCIVerifier(thinkstate.ToolchainConfig{
		Verify: []thinkstate.VerifyCommand{
			{Cmd: "npx vitest run", UnsafeLocal: true},
		},
	}, 5*time.Second)
	if err := verAllUnsafe.Verify(safeCtx, wsAllUnsafe); err != nil {
		t.Fatalf("expected zero runnable operations in safe local mode to continue cleanly, got: %v", err)
	}
	if len(wsAllUnsafe.executedCmds) != 0 {
		t.Errorf("expected 0 executed commands, got %v", wsAllUnsafe.executedCmds)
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
		Verify:      []thinkstate.VerifyCommand{{Cmd: "go version"}},
	}, 5*time.Second)

	if err := verifier.Verify(ctx, ws); err != nil {
		t.Fatalf("expected marker-scoped verification to succeed across discovered modules, got: %v", err)
	}
}
