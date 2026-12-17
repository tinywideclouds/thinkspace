package api_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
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

func TestScaffoldAPI_PreviewSaveAndContainerReadiness(t *testing.T) {
	baseRoot := t.TempDir()
	mgr := thinkspace.NewServiceManager(nil, baseRoot, func(string) workbench.Versioner { return nil }, nil)
	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	_, err = reg.RegisterAdvertisedPluginYAML([]byte(`
typescript:
  version: 2
  type: "thinkstate"
  driver: "plugin"
  runtime: "container"
  name: "typescript"
  system_prompt: "Default TypeScript template."
  toolchain:
    verify:
      - cmd: "npx tsc --noEmit"
      - cmd: "npx vitest run"
        unsafe_local: true
  challenge:
    enabled: true
    default_trigger: "on_demand"
    verify:
      - cmd: "npx tsc --noEmit"
      - cmd: "npx vitest run"
        unsafe_local: true
  roles:
    manager:
      intention: "architect"
    worker:
      intention: "code_generation"
`), "127.0.0.1:50099", ".adversarial.spec.ts")
	if err != nil {
		t.Fatalf("RegisterAdvertisedPluginYAML failed: %v", err)
	}

	scaffoldAPI := api.NewScaffoldAPI(reg, mgr, func(_ context.Context, _ string, _ string, _ thinkstate.Config) (string, error) {
		return "127.0.0.1:50051", nil
	})
	mux := http.NewServeMux()
	scaffoldAPI.RegisterHandlers(mux)

	getReq := httptest.NewRequest(http.MethodGet, "/api/spaces/ts-space/scaffold/typescript", nil)
	getRR := httptest.NewRecorder()
	mux.ServeHTTP(getRR, getReq)
	if getRR.Code != http.StatusOK {
		t.Fatalf("GET scaffold preview returned %d: %s", getRR.Code, getRR.Body.String())
	}

	var pbPrev pb.ThinkStateScaffoldPreview
	if err := strictProtoUnmarshaler.Unmarshal(getRR.Body.Bytes(), &pbPrev); err != nil {
		t.Fatalf("strict protojson decode failed: %v", err)
	}
	prev, err := facade.UnmarshalRESTScaffoldPreview(getRR.Body.Bytes())
	if err != nil {
		t.Fatalf("UnmarshalRESTScaffoldPreview failed: %v", err)
	}
	if prev.ConfigExistsOnDisk || !prev.DockerAvailable || prev.DefaultRuntime != thinkstate.RuntimeContainer {
		t.Fatalf("unexpected initial preview metadata: %+v", prev)
	}
	if len(prev.SkippedInLocalSafeCommands) != 1 || prev.SkippedInLocalSafeCommands[0] != "npx vitest run" {
		t.Errorf("expected SkippedInLocalSafeCommands=['npx vitest run'], got %v", prev.SkippedInLocalSafeCommands)
	}

	safeTrue := true
	editedYAML := strings.Replace(prev.DefaultConfigYAML, "Default TypeScript template.", "User edited TypeScript template.", 1)
	putBody, _ := facade.MarshalRESTSaveThinkStateConfigRequest(facade.SaveThinkStateConfigInput{
		ConfigYAML:      editedYAML,
		SelectedRuntime: thinkstate.RuntimeLocal,
		LocalSafeMode:   &safeTrue,
	})
	putReq := httptest.NewRequest(http.MethodPut, "/api/spaces/ts-space/scaffold/typescript", bytes.NewReader(putBody))
	putRR := httptest.NewRecorder()
	mux.ServeHTTP(putRR, putReq)
	if putRR.Code != http.StatusOK {
		t.Fatalf("PUT scaffold config returned %d: %s", putRR.Code, putRR.Body.String())
	}

	savedPrev, err := facade.UnmarshalRESTScaffoldPreview(putRR.Body.Bytes())
	if err != nil || !savedPrev.ConfigExistsOnDisk || savedPrev.SpaceRuntime != thinkstate.RuntimeLocal || !savedPrev.LocalSafeMode {
		t.Fatalf("expected persisted local safe scaffold state, got %+v (err=%v)", savedPrev, err)
	}
	diskRaw, err := os.ReadFile(savedPrev.ConfigTargetPath)
	if err != nil || !strings.Contains(string(diskRaw), "User edited TypeScript template.") {
		t.Errorf("expected edited YAML written to %s, got %q (err=%v)", savedPrev.ConfigTargetPath, string(diskRaw), err)
	}

	readyReq := httptest.NewRequest(http.MethodPost, "/api/spaces/ts-space/scaffold/typescript/readiness", nil)
	readyRR := httptest.NewRecorder()
	mux.ServeHTTP(readyRR, readyReq)
	if readyRR.Code != http.StatusOK {
		t.Fatalf("POST readiness returned %d: %s", readyRR.Code, readyRR.Body.String())
	}
	readyResp, err := facade.UnmarshalRESTContainerReadiness(readyRR.Body.Bytes())
	if err != nil || !readyResp.Ready || readyResp.Endpoint != "127.0.0.1:50051" {
		t.Errorf("unexpected container readiness response: %+v (err=%v)", readyResp, err)
	}
}
