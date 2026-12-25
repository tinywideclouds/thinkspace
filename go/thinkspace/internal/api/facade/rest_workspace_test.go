package facade_test

import (
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func TestRESTWorkspaceCodecs_AppConfigSettingsShortcutsPresetsAndModels(t *testing.T) {
	strict := protojson.UnmarshalOptions{DiscardUnknown: false}

	// 1. AppConfig
	cfgBytes, err := facade.MarshalRESTAppConfig(thinkspace.AppConfig{
		SupportedThinkStates: []string{"golang", "concept"},
	})
	if err != nil {
		t.Fatalf("MarshalRESTAppConfig failed: %v", err)
	}
	var pbCfg pb.AppConfig
	if err := strict.Unmarshal(cfgBytes, &pbCfg); err != nil {
		t.Fatalf("strict AppConfig unmarshal failed: %v", err)
	}
	cfgRound, err := facade.UnmarshalRESTAppConfig(cfgBytes)
	if err != nil || len(cfgRound.SupportedThinkStates) != 2 || cfgRound.SupportedThinkStates[1] != "concept" {
		t.Errorf("unexpected AppConfig round-trip: %+v (err=%v)", cfgRound, err)
	}

	// 2. SpaceSettings
	settings := thinkspace.SpaceSettings{
		ReviewPolicy:              thinkspace.ReviewPolicySettings{Active: true, MinTokens: 250, IncludePersona: true},
		WorkerReviewPolicy:        thinkspace.ReviewPolicySettings{Active: false, MinTokens: 100},
		Bundle:                    thinkspace.BundleSettings{MaxWorkingMemoryEvents: 40, IncludeMapbookOnBoot: true},
		LLMFallback:               thinkspace.LLMFallbackSettings{Policy: "lease", Until: "2026-12-09T00:00:00Z"},
		AllowGuidedEpic:           true,
		AllowAgenticEpic:          true,
		GuidedAutoContinueSeconds: 180,
		ChallengeTrigger:          "auto_before_review",
		ChallengeRetention:        "ephemeral",
		ImagePolicy:               thinkspace.PullOnApprove,
	}
	settingsBytes, err := facade.MarshalRESTSpaceSettings(settings)
	if err != nil {
		t.Fatalf("MarshalRESTSpaceSettings failed: %v", err)
	}
	var pbSettings pb.SpaceSettings
	if err := strict.Unmarshal(settingsBytes, &pbSettings); err != nil {
		t.Fatalf("strict SpaceSettings unmarshal failed: %v", err)
	}
	gotSettings, err := facade.UnmarshalRESTSpaceSettings(settingsBytes)
	if err != nil || gotSettings != settings {
		t.Errorf("SpaceSettings round-trip mismatch:\ngot:  %+v\nwant: %+v\nerr:  %v", gotSettings, settings, err)
	}

	// 3. SpaceShortcutsCatalog & ModePresets
	catalog := facade.SpaceShortcutsCatalog{
		SourceRoot:                "ng-ui",
		ThinkState:                "golang",
		HasChatRole:               true,
		SupportsChallenge:         true,
		DefaultChallengeTrigger:   "on_demand",
		DefaultChallengeRetention: "keep_on_fix",
		Shortcuts: []thinkstate.ShortcutConfig{
			{ID: "audit", Slash: "/audit", Label: "Audit", Role: "manager", Flow: "guided_epic", Prompt: "Audit code"},
		},
		Commands: []flows.SlashCommand{
			{
				ID:           "role:architect",
				Slash:        "/architect",
				Aliases:      []string{"/plan"},
				Label:        "Architect",
				Description:  "Lead Architect",
				Kind:         flows.SlashKindMode,
				RoleOverride: "manager",
				RequireArg:   true,
			},
		},
		ModePresets: []facade.ComposerModePreset{
			{ID: "auto", Label: "Auto", DefaultStrategy: "auto"},
			{ID: "chat", Label: "Chat", Role: "chat", Model: "gemini-4-neon", Thinking: "low", DefaultStrategy: "medium"},
			{ID: "architect", Label: "Architect", Role: "manager", Model: "gemini-4-carbon", Thinking: "high", DefaultStrategy: "long"},
		},
	}
	catBytes, err := facade.MarshalRESTSpaceShortcuts(catalog)
	if err != nil {
		t.Fatalf("MarshalRESTSpaceShortcuts failed: %v", err)
	}
	var pbCat pb.SpaceShortcutsCatalog
	if err := strict.Unmarshal(catBytes, &pbCat); err != nil {
		t.Fatalf("strict SpaceShortcutsCatalog unmarshal failed: %v", err)
	}
	gotCat, err := facade.UnmarshalRESTSpaceShortcuts(catBytes)
	if err != nil ||
		gotCat.SourceRoot != "ng-ui" ||
		gotCat.ThinkState != "golang" ||
		!gotCat.SupportsChallenge ||
		len(gotCat.Shortcuts) != 1 ||
		len(gotCat.Commands) != 1 ||
		gotCat.Commands[0].Aliases[0] != "/plan" ||
		len(gotCat.ModePresets) != 3 ||
		gotCat.ModePresets[2].Model != "gemini-4-carbon" ||
		gotCat.ModePresets[2].DefaultStrategy != "long" {
		t.Errorf("unexpected SpaceShortcutsCatalog round-trip: %+v (err=%v)", gotCat, err)
	}

	// 4. SpaceModelsCatalog
	modelsCat := facade.SpaceModelsCatalog{
		DefaultRouter: "deterministic",
		AvailableModels: []thinkstate.AvailableModel{
			{ID: "chat", Family: "gemini", Name: "gemini-4-neon", Description: "Balanced chat"},
			{ID: "deep", Family: "gemini", Name: "gemini-4-carbon", Description: "Deep architect"},
			{ID: "fast", Family: "gemini", Name: "gemini-4-helium", Description: "Fast worker"},
		},
	}
	modelsBytes, err := facade.MarshalRESTSpaceModels(modelsCat)
	if err != nil {
		t.Fatalf("MarshalRESTSpaceModels failed: %v", err)
	}
	var pbModels pb.SpaceModelsCatalog
	if err := strict.Unmarshal(modelsBytes, &pbModels); err != nil {
		t.Fatalf("strict SpaceModelsCatalog decode failed: %v", err)
	}
	gotModels, err := facade.UnmarshalRESTSpaceModels(modelsBytes)
	if err != nil ||
		gotModels.DefaultRouter != "deterministic" ||
		len(gotModels.AvailableModels) != 3 ||
		gotModels.AvailableModels[0].ID != "chat" ||
		gotModels.AvailableModels[0].Name != "gemini-4-neon" {
		t.Errorf("unexpected SpaceModelsCatalog round-trip: %+v (err=%v)", gotModels, err)
	}
}