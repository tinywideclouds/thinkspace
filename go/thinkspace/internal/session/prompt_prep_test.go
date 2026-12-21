package session

import (
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
)

func TestSanitizeContextSources_DeduplicatesValidatesAndDefaultsRetrievalURL(t *testing.T) {
	raw := []cognition.ContextSource{
		{
			Kind:  "  WIKIPEDIA ",
			Title: " Epic of Gilgamesh ",
			URL:   " https://en.wikipedia.org/wiki/Epic_of_Gilgamesh ",
		},
		// Duplicate URL must be skipped
		{
			Kind:  "wikipedia",
			Title: "Duplicate",
			URL:   "https://en.wikipedia.org/wiki/Epic_of_Gilgamesh",
		},
		// Non-HTTP URL must be rejected
		{
			Kind:  "web",
			Title: "Javascript scheme",
			URL:   "javascript:alert(1)",
		},
		// Invalid RetrievalURL scheme falls back safely to URL; empty Kind defaults to "web"
		{
			Kind:         "   ",
			Title:        "Hittite Laws",
			URL:          "http://example.org/hittite-laws",
			RetrievalURL: "ftp://bad-scheme.example.org/laws",
			Description:  " Legal code ",
		},
		// Valid distinct RetrievalURL is preserved
		{
			Kind:         "github",
			Title:        "server.go",
			URL:          "https://github.com/org/repo/blob/main/server.go",
			RetrievalURL: "https://raw.githubusercontent.com/org/repo/main/server.go",
		},
	}

	got := sanitizeContextSources(raw)
	if len(got) != 3 {
		t.Fatalf("expected 3 sanitized sources, got %d: %+v", len(got), got)
	}

	if got[0].Kind != "wikipedia" ||
		got[0].Title != "Epic of Gilgamesh" ||
		got[0].URL != "https://en.wikipedia.org/wiki/Epic_of_Gilgamesh" ||
		got[0].RetrievalURL != "https://en.wikipedia.org/wiki/Epic_of_Gilgamesh" {
		t.Errorf("unexpected got[0]: %+v", got[0])
	}

	if got[1].Kind != "web" ||
		got[1].RetrievalURL != "http://example.org/hittite-laws" ||
		got[1].Description != "Legal code" {
		t.Errorf("expected invalid RetrievalURL to fall back to URL and empty Kind to 'web', got %+v", got[1])
	}

	if got[2].RetrievalURL != "https://raw.githubusercontent.com/org/repo/main/server.go" {
		t.Errorf("expected valid distinct RetrievalURL to be preserved, got %+v", got[2])
	}
}

func TestComposePromptWithAdditionalContext(t *testing.T) {
	if got := composePromptWithAdditionalContext("Base prompt", "   "); got != "Base prompt" {
		t.Errorf("expected unchanged base prompt when additional is blank, got %q", got)
	}
	if got := composePromptWithAdditionalContext("   ", "  Only extra "); got != "Only extra" {
		t.Errorf("expected trimmed extra when base is blank, got %q", got)
	}
	want := "Base prompt\n\nAdditional Context:\nFocus on session package"
	if got := composePromptWithAdditionalContext(" Base prompt ", " Focus on session package "); got != want {
		t.Errorf("expected %q, got %q", want, got)
	}
}

func TestApplySlashCommandFromRegistry_ModesTemplatesAndExplicitOverrides(t *testing.T) {
	slashReg := flows.NewSlashRegistry()
	slashReg.Register(flows.SlashCommand{
		ID:           "flow:guided",
		Slash:        "/guided",
		Kind:         flows.SlashKindMode,
		FlowOverride: "guided_epic",
	})
	slashReg.Register(flows.SlashCommand{
		ID:           "shortcut:audit",
		Slash:        "/audit",
		Kind:         flows.SlashKindTemplate,
		RoleOverride: "manager",
		FlowOverride: "guided_epic",
		Prompt:       "Audit all unit tests.",
	})

	// 1. Mode slash strips prefix and populates FlowOverride
	cleanMode, modeOpts := applySlashCommandFromRegistry(slashReg, "/guided Refactor auth", TurnOptions{})
	if cleanMode != "Refactor auth" || modeOpts.FlowOverride != "guided_epic" {
		t.Errorf("unexpected mode slash resolution: prompt=%q opts=%+v", cleanMode, modeOpts)
	}

	// 2. Template slash substitutes template Prompt and merges remainder + existing AdditionalContext
	cleanTmpl, tmplOpts := applySlashCommandFromRegistry(slashReg, "/audit Focus on turn", TurnOptions{
		AdditionalContext: "Keep existing assertions",
	})
	if cleanTmpl != "Audit all unit tests." ||
		tmplOpts.RoleOverride != "manager" ||
		tmplOpts.FlowOverride != "guided_epic" ||
		tmplOpts.AdditionalContext != "Focus on turn\nKeep existing assertions" {
		t.Errorf("unexpected template slash resolution: prompt=%q opts=%+v", cleanTmpl, tmplOpts)
	}

	// 3. Explicit TurnOptions bypass inline slash parsing so pre-staged UI commands aren't double-parsed
	rawPassthrough, passthroughOpts := applySlashCommandFromRegistry(slashReg, "/guided literal text", TurnOptions{
		RoleOverride: "chat",
	})
	if rawPassthrough != "/guided literal text" || passthroughOpts.FlowOverride != "" {
		t.Errorf("expected explicit RoleOverride to bypass inline slash match, got prompt=%q opts=%+v", rawPassthrough, passthroughOpts)
	}
}

func TestPrepareTurnPrompt_PromptlessFlowAndContextSourceFallbacks(t *testing.T) {
	// 1. Promptless chip-only submission synthesizes default summary prompt + context_sources metadata
	wikiPrep := prepareTurnPrompt(nil, "   ", TurnOptions{
		ContextSources: []cognition.ContextSource{{
			Kind:  "wikipedia",
			Title: "Hurrian songs",
			URL:   "https://en.wikipedia.org/wiki/Hurrian_songs",
		}},
	})
	if !strings.Contains(wikiPrep.cleanPrompt, "Summarize the key points") || wikiPrep.persistedPrompt != wikiPrep.cleanPrompt {
		t.Errorf("expected default summary prompt for chip-only turn, got %+v", wikiPrep)
	}
	if !strings.Contains(wikiPrep.promptMeta["context_sources"], "Hurrian_songs") {
		t.Errorf("expected serialized context_sources metadata, got %+v", wikiPrep.promptMeta)
	}

	// 2. Promptless flow override persists "/<flow>" on the timeline while keeping cleanPrompt empty
	flowPrep := prepareTurnPrompt(nil, "", TurnOptions{FlowOverride: "audit_pipe"})
	if flowPrep.persistedPrompt != "/audit_pipe" || flowPrep.cleanPrompt != "" {
		t.Errorf("expected persisted '/audit_pipe' and empty cleanPrompt, got %+v", flowPrep)
	}
}
