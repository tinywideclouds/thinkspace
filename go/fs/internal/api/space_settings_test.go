package api_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/api"
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestSpaceSettingsAPI_SafeLocalChallengePeekDisablesChallengeShortcuts(t *testing.T) {
	baseRoot := t.TempDir()
	mgr := thinkspace.NewServiceManager(nil, baseRoot, func(string) workbench.Versioner { return nil }, nil)
	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	settingsAPI := api.NewSpaceSettingsAPI(reg, mgr)
	mux := http.NewServeMux()
	settingsAPI.RegisterHandlers(mux)

	// 1. Default golang space (not safe_local) supports challenge
	_ = mgr.UpdateSpaceState("go-space", func(s *thinkspace.SpaceState) {
		s.ThinkState = "golang"
		s.Runtime = thinkstate.RuntimeLocal
		s.SafeLocal = false
	})
	req1 := httptest.NewRequest(http.MethodGet, "/api/spaces/go-space/shortcuts", nil)
	rr1 := httptest.NewRecorder()
	mux.ServeHTTP(rr1, req1)
	cat1, err := facade.UnmarshalRESTSpaceShortcuts(rr1.Body.Bytes())
	if err != nil || !cat1.SupportsChallenge {
		t.Fatalf("expected SupportsChallenge=true when SafeLocal=false, got %+v (err=%v)", cat1, err)
	}

	// 2. Enabling SafeLocal on a ThinkState whose challenge runner is unsafe_local disables SupportsChallenge
	_ = mgr.UpdateSpaceState("go-space", func(s *thinkspace.SpaceState) {
		s.SafeLocal = true
	})
	req2 := httptest.NewRequest(http.MethodGet, "/api/spaces/go-space/shortcuts", nil)
	rr2 := httptest.NewRecorder()
	mux.ServeHTTP(rr2, req2)
	cat2, err := facade.UnmarshalRESTSpaceShortcuts(rr2.Body.Bytes())
	if err != nil || cat2.SupportsChallenge {
		t.Fatalf("expected SupportsChallenge=false when SafeLocal=true and go test -race is unsafe_local, got %+v (err=%v)", cat2, err)
	}
}
