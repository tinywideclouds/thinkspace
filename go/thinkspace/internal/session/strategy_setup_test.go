package session_test

import (
	"context"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type stubStrategyModelClient struct {
	response string
	calls    int
}

func (c *stubStrategyModelClient) GenerateContentStream(
	_ context.Context,
	_ thinkstate.ModelSpec,
	_ cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	c.calls++
	return func(yield func(llm.StreamChunk, error) bool) {
		yield(llm.StreamChunk{Text: c.response}, nil)
	}
}

func TestStrategyConfigurator_SingleFileGraphYAMLGraphNativePinsAndTailorValidation(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	wsRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)

	svcMgr := thinkspace.NewServiceManager(logger, wsRoot, func(string) workbench.Versioner {
		return &mockVersioner{}
	}, graphDB)
	scaffoldChatMeta(t, wsRoot, "movies", "noir")

	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	client := &stubStrategyModelClient{}
	cfg := session.NewStrategyConfigurator(logger, reg, svcMgr, client)

	// 1. Preset-only activation at space scope -> 0 LLM calls, writes ONLY graph.yaml + appends tag_pin on chat graph!
	res, err := cfg.Apply(ctx, session.ApplyStrategyRequest{
		SpaceID:    "movies",
		ChatID:     "noir",
		Scope:      session.StrategyScopeSpace,
		PresetID:   "episodic_salon",
		PinnedTags: []string{"[Film]"},
	})
	if err != nil {
		t.Fatalf("Apply(preset) failed: %v", err)
	}
	if client.calls != 0 || res.Tailored || len(res.WrittenFiles) != 1 || !strings.HasSuffix(res.WrittenFiles[0], "/graph.yaml") {
		t.Fatalf("expected 0 LLM calls and 1 graph.yaml file for preset activation, got calls=%d tailored=%v files=%v",
			client.calls, res.Tailored, res.WrittenFiles)
	}
	if res.TaggingProfile != "episodic" ||
		res.DigestProfile != "episodic" ||
		!slices.Equal(res.PinnedTags, []string{"film"}) {
		t.Fatalf("unexpected preset ApplyStrategyResult: %+v", res)
	}

	// Verify tag_pin event was recorded directly on the chat timeline (not in space.json / meta.json)
	meta, _ := svcMgr.GetChatMeta("movies", "noir")
	mainGID, err := thinkgraph.ParseGraphID(meta.BranchGraphIDs[thinkgraph.MainSubGraphName])
	if err != nil {
		t.Fatalf("expected main BranchGraphID persisted on ChatMeta, got %v (err=%v)", meta.BranchGraphIDs, err)
	}
	addr := &thinkgraph.ChatAddress{
		ProjectID: "movies",
		ChatID:    "noir",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: mainGID},
	}
	timeline, err := graphDB.GetSubGraphTimeline(ctx, addr, mainGID)
	if err != nil || len(timeline) < 2 {
		t.Fatalf("expected tag_pin + strategy_setup events on graph timeline, got %+v (err=%v)", timeline, err)
	}
	if timeline[0].Metadata["action"] != "tag_pin" || !slices.Equal(timeline[0].Tags, []string{"film"}) {
		t.Errorf("expected first event to be action='tag_pin' with ['film'], got %+v", timeline[0])
	}

	spaceReg, err := reg.ResolveForChat(wsRoot, "movies", "noir")
	if err != nil {
		t.Fatalf("ResolveForChat(after preset) failed: %v", err)
	}
	graphRules, hasGraph, gErr := spaceReg.GraphRules()
	if gErr != nil || !hasGraph || graphRules.Tagging.DefaultProfile != "episodic" || graphRules.Digest.DefaultProfile != "episodic" {
		t.Fatalf("expected space graph.yaml tagging & digest default_profile='episodic', got %+v (has=%v err=%v)", graphRules, hasGraph, gErr)
	}

	// 2. Tailored strategy at chat scope -> 1 LLM call, writes validated single graph.yaml to chat configs dir
	client.response = `{
		"profile_id": "daily_diary",
		"label": "Daily Diary & Projects",
		"description": "Separates work, weekend, and reading reflections cleanly.",
		"cadence": "on_turn",
		"auto_stamp_epoch": false,
		"fast_depth": 1,
		"taxonomy_rule": "[TAXONOMY RULE]: Tag epoch_tags by day context (work, weekend) and fast_tags by immediate activity.",
		"digest_background_prompt": "Diary chapter for {{.ExistingTags}}:\n{{.TargetWindow}}\nBuffer:\n{{.ActiveBuffer}}",
		"trigger_threshold": 6,
		"max_volatile": 12,
		"active_buffer": 2,
		"pinned_tags": ["diary"],
		"summary": "Tailored daily diary profile with 3-speed work/weekend separation."
	}`

	tailoredRes, err := cfg.Apply(ctx, session.ApplyStrategyRequest{
		SpaceID:    "movies",
		ChatID:     "noir",
		Scope:      session.StrategyScopeChat,
		PresetID:   "journal_stream",
		UserIntent: "I want a daily diary that separates work days from weekend hobbies.",
	})
	if err != nil {
		t.Fatalf("Apply(tailored) failed: %v", err)
	}
	if client.calls != 1 || !tailoredRes.Tailored || len(tailoredRes.WrittenFiles) != 1 {
		t.Fatalf("expected 1 LLM call and 1 written graph.yaml file, got calls=%d res=%+v", client.calls, tailoredRes)
	}

	chatReg, err := reg.ResolveForChat(wsRoot, "movies", "noir")
	if err != nil {
		t.Fatalf("ResolveForChat after tailoring failed: %v", err)
	}
	chatGraph, hasChatGraph, err := chatReg.GraphRules()
	if err != nil || !hasChatGraph || chatGraph.Digest.DefaultProfile != "daily_diary" || chatGraph.Tagging.DefaultProfile != "daily_diary" {
		t.Fatalf("expected tailored graph.yaml default_profile='daily_diary', got %+v (has=%v err=%v)", chatGraph, hasChatGraph, err)
	}
	resolvedTagProf := chatGraph.Tagging.ResolveProfile("daily_diary")
	if resolvedTagProf.Cadence != config.TagCadenceOnTurn || resolvedTagProf.AutoStampEpoch || resolvedTagProf.FastDepth != 1 {
		t.Errorf("unexpected resolved tailored tagging profile: %+v", resolvedTagProf)
	}

	// 3. Invalid template syntax from LLM fails closed BEFORE writing anything to disk
	client.response = `{
		"profile_id": "broken_tmpl",
		"label": "Broken",
		"cadence": "on_turn",
		"auto_stamp_epoch": false,
		"fast_depth": 1,
		"taxonomy_rule": "[TAXONOMY RULE]: {{ .Unclosed",
		"digest_background_prompt": "{{.TargetWindow}}",
		"trigger_threshold": 8,
		"max_volatile": 14,
		"active_buffer": 2
	}`
	badChatDir := filepath.Join(wsRoot, "movies", "chats", "bad-chat", "configs")
	scaffoldChatMeta(t, wsRoot, "movies", "bad-chat")

	_, err = cfg.Apply(ctx, session.ApplyStrategyRequest{
		SpaceID:    "movies",
		ChatID:     "bad-chat",
		Scope:      session.StrategyScopeChat,
		UserIntent: "Break the template",
	})
	if err == nil || !strings.Contains(err.Error(), "validating tailored graph.yaml") {
		t.Fatalf("expected template validation error on graph.yaml, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(badChatDir, "graph.yaml")); !os.IsNotExist(statErr) {
		t.Errorf("expected invalid graph.yaml NOT to be written to disk")
	}
}