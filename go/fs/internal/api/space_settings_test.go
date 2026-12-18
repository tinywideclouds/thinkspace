package api_test

import (
	"context"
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
	ctx := context.Background()
	baseRoot := t.TempDir()
	mgr := thinkspace.NewServiceManager(nil, baseRoot, func(string) workbench.Versioner { return nil }, nil)
	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	settingsAPI := api.NewSpaceSettingsAPI(reg, mgr)
	mux := http.NewServeMux()
	settingsAPI.RegisterHandlers(mux)

	// 1. Default golang space with explicit SafeLocal=false supports challenge on local 'main' root
	_, _ = mgr.UpdateRoot("go-space", "main", func(r *thinkspace.SourceRoot) {
		r.Runtime = thinkstate.RuntimeLocal
		r.ThinkStates = []string{"golang"}
	})
	_ = mgr.UpdateSpaceState("go-space", func(s *thinkspace.SpaceState) {
		s.ThinkState = "golang"
		s.SetThinkStateSafeLocal("golang", false)
	})
	req1 := httptest.NewRequest(http.MethodGet, "/api/spaces/go-space/shortcuts", nil)
	rr1 := httptest.NewRecorder()
	mux.ServeHTTP(rr1, req1)
	cat1, err := facade.UnmarshalRESTSpaceShortcuts(rr1.Body.Bytes())
	if err != nil || !cat1.SupportsChallenge || cat1.SourceRoot != "main" {
		t.Fatalf("expected SupportsChallenge=true on main when SafeLocal=false, got %+v (err=%v)", cat1, err)
	}

	// 2. Enabling SafeLocal for 'golang' disables SupportsChallenge on local 'main' root
	_ = mgr.UpdateSpaceState("go-space", func(s *thinkspace.SpaceState) {
		s.SetThinkStateSafeLocal("golang", true)
	})
	req2 := httptest.NewRequest(http.MethodGet, "/api/spaces/go-space/shortcuts", nil)
	rr2 := httptest.NewRecorder()
	mux.ServeHTTP(rr2, req2)
	cat2, err := facade.UnmarshalRESTSpaceShortcuts(rr2.Body.Bytes())
	if err != nil || cat2.SupportsChallenge {
		t.Fatalf("expected SupportsChallenge=false when SafeLocal=true on local root, got %+v (err=%v)", cat2, err)
	}

	// 3. A chat bound to a containerized sibling root ('docker-go') still gets SupportsChallenge=true!
	_, _ = mgr.CreateOrCloneRoot(ctx, "go-space", thinkspace.SourceRoot{
		ID:          "docker-go",
		Runtime:     thinkstate.RuntimeContainer,
		ThinkStates: []string{"golang"},
	})
	chatMeta, err := mgr.CreateChatWithOptions(ctx, "go-space", thinkspace.CreateChatOptions{
		Name:             "Containerized Go Chat",
		SourceRoot:       "docker-go",
		ActiveThinkState: "golang",
	})
	if err != nil {
		t.Fatalf("CreateChatWithOptions failed: %v", err)
	}

	req3 := httptest.NewRequest(http.MethodGet, "/api/spaces/go-space/shortcuts?chat_id="+chatMeta.ID, nil)
	rr3 := httptest.NewRecorder()
	mux.ServeHTTP(rr3, req3)
	cat3, err := facade.UnmarshalRESTSpaceShortcuts(rr3.Body.Bytes())
	if err != nil || !cat3.SupportsChallenge || cat3.SourceRoot != "docker-go" {
		t.Fatalf("expected containerized sibling root 'docker-go' to report SupportsChallenge=true, got %+v (err=%v)", cat3, err)
	}
}
