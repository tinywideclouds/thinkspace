package thinkstate_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

type fakeProbeRunner struct {
	outputs map[string]string
	errs    map[string]error
}

func (f *fakeProbeRunner) ExecuteCommand(_ context.Context, cmd string, args ...string) (string, error) {
	key := cmd
	if len(args) > 0 {
		key += " " + args[0]
	}
	if err, ok := f.errs[key]; ok {
		return f.outputs[key], err
	}
	return f.outputs[key], nil
}

func TestProbeRequirementsWithRunnerAndLevelFiltering(t *testing.T) {
	reqs := []thinkstate.ToolchainRequirement{
		{
			ID:          "node",
			Name:        "Node.js",
			CheckCmd:    "node --version",
			InstallHint: "Install Node 22+",
		},
		{
			ID:          "tsc",
			Name:        "TypeScript Compiler",
			CheckCmd:    "tsc --version",
			RequiredFor: thinkstate.VerifyLevelSafe,
			InstallHint: "npm install -D typescript",
		},
		{
			ID:          "vitest",
			Name:        "Vitest",
			CheckCmd:    "vitest --version",
			RequiredFor: thinkstate.VerifyLevelFull,
			InstallHint: "npm install -D vitest",
		},
	}

	runner := &fakeProbeRunner{
		outputs: map[string]string{
			"node --version":   "v22.11.0\nextra line ignored",
			"tsc --version":    "Version 5.8.2",
			"vitest --version": "vitest: command not found",
		},
		errs: map[string]error{
			"vitest --version": errors.New("exit status 127"),
		},
	}

	allChecks := thinkstate.ProbeRequirementsWithRunner(context.Background(), runner, reqs, 2*time.Second)
	if len(allChecks) != 3 {
		t.Fatalf("expected 3 check results, got %d", len(allChecks))
	}
	if !allChecks[0].Satisfied || allChecks[0].Detail != "v22.11.0" {
		t.Errorf("unexpected node check result: %+v", allChecks[0])
	}
	if !allChecks[1].Satisfied || allChecks[1].Detail != "Version 5.8.2" {
		t.Errorf("unexpected tsc check result: %+v", allChecks[1])
	}
	if allChecks[2].Satisfied || allChecks[2].Detail != "vitest: command not found" {
		t.Errorf("unexpected vitest failure check result: %+v", allChecks[2])
	}

	// NONE requires nothing -> always satisfied.
	noneChecks := thinkstate.FilterRequirementChecksForLevel(reqs, allChecks, thinkstate.VerifyLevelNone)
	if len(noneChecks) != 0 || !thinkstate.AllRequirementsSatisfied(noneChecks) {
		t.Errorf("expected NONE level to have 0 required checks and be satisfied, got %+v", noneChecks)
	}

	// SAFE requires node + tsc (both satisfied) and ignores vitest -> SAFE is ready!
	safeChecks := thinkstate.FilterRequirementChecksForLevel(reqs, allChecks, thinkstate.VerifyLevelSafe)
	if len(safeChecks) != 2 || !thinkstate.AllRequirementsSatisfied(safeChecks) {
		t.Errorf("expected SAFE level to be satisfied with [node, tsc], got %+v", safeChecks)
	}

	// FULL requires node + tsc + vitest -> NOT satisfied because vitest is missing!
	fullChecks := thinkstate.FilterRequirementChecksForLevel(reqs, allChecks, thinkstate.VerifyLevelFull)
	if len(fullChecks) != 3 || thinkstate.AllRequirementsSatisfied(fullChecks) {
		t.Errorf("expected FULL level to be unsatisfied due to missing vitest, got %+v", fullChecks)
	}
}

func TestProbeLocalRequirements_DiscoversLocalNodeModulesBin(t *testing.T) {
	workDir := t.TempDir()
	binDir := filepath.Join(workDir, "node_modules", ".bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}

	if runtime.GOOS == "windows" {
		scriptPath := filepath.Join(binDir, "fake-local-tool.cmd")
		if err := os.WriteFile(scriptPath, []byte("@echo off\r\necho fake-tool 1.2.3\r\n"), 0755); err != nil {
			t.Fatalf("WriteFile(.cmd) failed: %v", err)
		}
	} else {
		scriptPath := filepath.Join(binDir, "fake-local-tool")
		if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\necho 'fake-tool 1.2.3'\n"), 0755); err != nil {
			t.Fatalf("WriteFile(sh) failed: %v", err)
		}
	}

	checks := thinkstate.ProbeLocalRequirements(context.Background(), workDir, []thinkstate.ToolchainRequirement{
		{
			ID:       "fake-tool",
			Name:     "Fake Local Tool",
			CheckCmd: "fake-local-tool --version",
		},
	}, 3*time.Second)

	if len(checks) != 1 || !checks[0].Satisfied || checks[0].Detail != "fake-tool 1.2.3" {
		t.Fatalf("expected ProbeLocalRequirements to discover tool in node_modules/.bin, got %+v", checks)
	}
}