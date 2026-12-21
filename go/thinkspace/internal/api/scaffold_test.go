package api_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api"
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestScaffoldAPI_SpecSaveLocalProfilesAndContainerAlignment(t *testing.T) {
	baseRoot := t.TempDir()
	mgr := thinkspace.NewServiceManager(nil, baseRoot, func(string) workbench.Versioner { return nil }, nil)
	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	_, err = reg.RegisterAdvertisedPluginYAML([]byte(`
typescript:
  version: 3
  type: "thinkstate"
  driver: "plugin"
  runtime: "container"
  local_verify: "safe"
  name: "typescript"
  system_prompt: "Default TypeScript template."
  toolchain:
    requirements:
      - id: "go-standin"
        name: "Go Stand-In Check"
        check_cmd: "go version"
        required_for: "safe"
      - id: "missing-vitest"
        name: "Vitest"
        check_cmd: "nonexistent-vitest-binary-xyz --version"
        required_for: "full"
        install_hint: "npm install -D vitest"
    verify:
      - cmd: "npx tsc --noEmit"
        safe_local: true
      - cmd: "npx vitest run"
  challenge:
    enabled: true
    default_trigger: "on_demand"
    verify:
      - cmd: "npx tsc --noEmit"
        safe_local: true
      - cmd: "npx vitest run"
  roles:
    manager:
      intention: "architect"
    worker:
      intention: "code_generation"
`), "127.0.0.1:50099", ".adversarial.spec.ts")
	if err != nil {
		t.Fatalf("RegisterAdvertisedPluginYAML failed: %v", err)
	}

	var lastProbedContainerKey string
	var simulateContainerDrift bool

	scaffoldAPI := api.NewScaffoldAPI(reg, mgr, func(_ context.Context, containerSpaceID string, _ string, _ thinkstate.Config) (string, error) {
		lastProbedContainerKey = containerSpaceID
		return "127.0.0.1:50051", nil
	})
	scaffoldAPI.SetContainerRequirementsProber(func(_ context.Context, _ string, _ string, _ string, _ thinkstate.Config) ([]thinkstate.RequirementCheckResult, bool, error) {
		if simulateContainerDrift {
			return []thinkstate.RequirementCheckResult{
				{ID: "missing-vitest", Name: "Vitest", Satisfied: false, Detail: "vitest not found in container", InstallHint: "rebuild image"},
			}, true, nil
		}
		return []thinkstate.RequirementCheckResult{
			{ID: "go-standin", Name: "Go Stand-In Check", Satisfied: true, Detail: "go1.27"},
			{ID: "missing-vitest", Name: "Vitest", Satisfied: true, Detail: "3.0.0"},
		}, true, nil
	})

	mux := http.NewServeMux()
	scaffoldAPI.RegisterHandlers(mux)

	getReq := httptest.NewRequest(http.MethodGet, "/api/spaces/ts-space/scaffold/typescript", nil)
	getRR := httptest.NewRecorder()
	mux.ServeHTTP(getRR, getReq)
	if getRR.Code != http.StatusOK {
		t.Fatalf("GET scaffold spec returned %d: %s", getRR.Code, getRR.Body.String())
	}

	var pbSpec pb.ThinkStateScaffoldSpec
	if err := strictProtoUnmarshaler.Unmarshal(getRR.Body.Bytes(), &pbSpec); err != nil {
		t.Fatalf("strict protojson decode failed: %v", err)
	}
	spec, err := facade.UnmarshalRESTScaffoldSpec(getRR.Body.Bytes())
	if err != nil {
		t.Fatalf("UnmarshalRESTScaffoldSpec failed: %v", err)
	}
	if spec.SourceRoot != "main" ||
		spec.ConfigExistsOnDisk ||
		!spec.HasToolchain ||
		!spec.Container.Supported ||
		spec.RecommendedRuntime != thinkstate.RuntimeContainer ||
		spec.RecommendedLocalVerify != thinkstate.VerifyLevelSafe {
		t.Fatalf("unexpected initial scaffold spec: %+v", spec)
	}
	if len(spec.LocalProfiles) != 3 {
		t.Fatalf("expected 3 local verify profiles [none, safe, full], got %d", len(spec.LocalProfiles))
	}
	safeProf := spec.LocalProfiles[1]
	fullProf := spec.LocalProfiles[2]
	if safeProf.Level != thinkstate.VerifyLevelSafe ||
		!safeProf.Ready ||
		!slices.Equal(safeProf.ActiveCommands, []string{"npx tsc --noEmit"}) ||
		!slices.Equal(safeProf.SkippedCommands, []string{"npx vitest run"}) {
		t.Errorf("unexpected SAFE local profile: %+v", safeProf)
	}
	if fullProf.Level != thinkstate.VerifyLevelFull || fullProf.Ready {
		t.Errorf("expected FULL local profile Ready=false due to missing vitest, got %+v", fullProf)
	}

	// Save Draft (VerifyLevelNone) config scoped to secondary root 'ng-ui' while leaving 'main' untouched
	editedYAML := strings.Replace(spec.DefaultConfigYAML, "Default TypeScript template.", "User edited TypeScript template.", 1)
	putBody, _ := facade.MarshalRESTSaveThinkStateConfigRequest(facade.SaveThinkStateConfigInput{
		SourceRoot:      "ng-ui",
		SelectedRuntime: thinkstate.RuntimeLocal,
		LocalVerify:     thinkstate.VerifyLevelNone,
		ConfigYAML:      editedYAML,
	})
	putReq := httptest.NewRequest(http.MethodPut, "/api/spaces/ts-space/scaffold/typescript", bytes.NewReader(putBody))
	putRR := httptest.NewRecorder()
	mux.ServeHTTP(putRR, putReq)
	if putRR.Code != http.StatusOK {
		t.Fatalf("PUT scaffold config returned %d: %s", putRR.Code, putRR.Body.String())
	}

	savedSpec, err := facade.UnmarshalRESTScaffoldSpec(putRR.Body.Bytes())
	if err != nil ||
		savedSpec.SourceRoot != "ng-ui" ||
		!savedSpec.ConfigExistsOnDisk ||
		savedSpec.CurrentRootRuntime != thinkstate.RuntimeLocal ||
		savedSpec.CurrentLocalVerify != thinkstate.VerifyLevelNone {
		t.Fatalf("expected persisted local draft scaffold state on ng-ui, got %+v (err=%v)", savedSpec, err)
	}
	diskRaw, err := os.ReadFile(savedSpec.ConfigTargetPath)
	if err != nil || !strings.Contains(string(diskRaw), "User edited TypeScript template.") {
		t.Errorf("expected edited YAML written to %s, got %q (err=%v)", savedSpec.ConfigTargetPath, string(diskRaw), err)
	}

	st, _ := mgr.GetSpaceState("ts-space")
	if mainRoot, _ := st.Root("main"); mainRoot.Runtime != thinkstate.RuntimeUnspecified {
		t.Errorf("expected saving runtime on 'ng-ui' not to clobber 'main' root runtime, got %+v", mainRoot)
	}

	// 1. Aligned container readiness probe on ?root=ng-ui uses composite container key 'ts-space--ng-ui'
	readyReq := httptest.NewRequest(http.MethodPost, "/api/spaces/ts-space/scaffold/typescript/readiness?root=ng-ui", nil)
	readyRR := httptest.NewRecorder()
	mux.ServeHTTP(readyRR, readyReq)
	if readyRR.Code != http.StatusOK {
		t.Fatalf("POST readiness returned %d: %s", readyRR.Code, readyRR.Body.String())
	}
	readyResp, err := facade.UnmarshalRESTContainerReadiness(readyRR.Body.Bytes())
	if err != nil || !readyResp.Ready || readyResp.State != thinkspace.ContainerStateReady || readyResp.SourceRoot != "ng-ui" || readyResp.Endpoint != "127.0.0.1:50051" {
		t.Errorf("unexpected aligned container readiness response: %+v (err=%v)", readyResp, err)
	}
	if lastProbedContainerKey != "ts-space--ng-ui" {
		t.Errorf("expected prober called with container key 'ts-space--ng-ui', got %q", lastProbedContainerKey)
	}

	// 2. Simulated container image drift surfaces CONTAINER_PROFILE_STATE_MISALIGNED + unmet requirement!
	simulateContainerDrift = true
	driftReq := httptest.NewRequest(http.MethodPost, "/api/spaces/ts-space/scaffold/typescript/readiness?root=ng-ui", nil)
	driftRR := httptest.NewRecorder()
	mux.ServeHTTP(driftRR, driftReq)
	driftResp, err := facade.UnmarshalRESTContainerReadiness(driftRR.Body.Bytes())
	if err != nil || driftResp.Ready || driftResp.State != thinkspace.ContainerStateMisaligned {
		t.Fatalf("expected misaligned container status when requirement fails inside container, got %+v (err=%v)", driftResp, err)
	}
}