package session_test

import (
	"context"
	"iter"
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

type tagCommandScriptedClient struct {
	chatCalls       int
	digestCalls     int
	sawWarmTool     []bool
	capturedPrompts []string
}

func (c *tagCommandScriptedClient) GenerateContentStream(
	_ context.Context,
	_ thinkstate.ModelSpec,
	b cognition.ThinkBundle,
	reg *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	return func(yield func(llm.StreamChunk, error) bool) {
		if strings.Contains(b.Rules.Persona, "[FORMATTING]: You MUST reply with ONLY a JSON object") {
			c.digestCalls++
			yield(llm.StreamChunk{
				Text: `{"thought":"Pre-switch flush","digests":[{"topic_name":"In a Lonely Place Chapter","tags":["film","in-a-lonely-place","humphrey-bogart","noir"],"summary":"Bogart analysis","event_indices":[0,1]}]}`,
			}, nil)
			return
		}

		c.chatCalls++
		c.capturedPrompts = append(c.capturedPrompts, b.Trajectory.Catalyst.Content)
		hasWarm := false
		if reg != nil {
			_, hasWarm = reg.GetUpdateFocusTags()
		}
		c.sawWarmTool = append(c.sawWarmTool, hasWarm)

		if hasWarm && len(b.Trajectory.InTurnEvents) == 0 && strings.Contains(b.Trajectory.Catalyst.Content, "Sinners") {
			yield(llm.StreamChunk{
				ToolCalls: []llm.ToolCall{{
					ID:   "call-warm-1",
					Name: "update_focus_tags",
					Args: map[string]any{
						"epoch_tags": []any{"sinners", "southern-gothic"},
						"fast_tags":  []any{"crossroads-scene"},
						"drop_tags":  []any{"in-a-lonely-place", "humphrey-bogart", "noir", "vampire-horror"},
						"reasoning":  "Switched from 1950 Bogart noir to Sinners.",
					},
				}},
			}, nil)
			return
		}

		yield(llm.StreamChunk{Text: "Conversational reply"}, nil)
	}
}

func TestChatSession_ThreeSpeedGraphTagCommandsPreSwitchFlushAndTimelineWarmCountdown(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "movies"
	chatID := "noir"
	graphDB := newInMemoryBadger(t)

	svcMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{}
	}, graphDB)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)

	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	client := &tagCommandScriptedClient{}
	dm := session.NewDigestManager(logger, client, session.DigestConfig{})

	chatSess, err := session.NewChatSession(ctx, logger, reg, svcMgr, client, nil, dm, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession failed: %v", err)
	}
	chatSess.SetDigestionRunner(func(fn func()) { fn() })
	ui := &testUI{reviewApproved: true}

	// 1. Pin branch lens `/tag pin [Film]` -> 0 LLM calls, recorded purely on the branch graph
	if err := chatSess.RunTurn(ctx, "/tag pin [Film]", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunTurn(/tag pin) failed: %v", err)
	}
	if client.chatCalls != 0 {
		t.Fatalf("expected 0 LLM calls for /tag pin, got %d", client.chatCalls)
	}
	gdPinned, err := chatSess.GetGraphData(ctx)
	if err != nil || !slices.Equal(gdPinned.TagState.PinnedTags, []string{"film"}) {
		t.Fatalf("expected graph PinnedTags ['film'], got %+v (err=%v)", gdPinned, err)
	}

	// 2. Run 1 normal Bogart turn, then execute `/tags [southern gothic], [blues]`:
	// must flush the Bogart turn into its own digest chapter AND fence PrimaryFocus with 0 chat LLM calls!
	if err := chatSess.RunTurn(ctx, "I watched In a Lonely Place with Bogart", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("Bogart RunTurn failed: %v", err)
	}
	if client.chatCalls != 1 {
		t.Fatalf("expected 1 chat LLM call for Bogart turn, got %d", client.chatCalls)
	}

	if err := chatSess.RunTurn(ctx, "/tags [southern gothic], [blues]", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunTurn(/tags) failed: %v", err)
	}
	if client.chatCalls != 1 {
		t.Errorf("expected /tags switch to use 0 chat LLM calls, got %d total", client.chatCalls)
	}
	if client.digestCalls != 1 {
		t.Errorf("expected /tags switch to trigger 1 pre-switch digest flush on prior Bogart turn, got %d", client.digestCalls)
	}

	gdAfterSet, err := chatSess.GetGraphData(ctx)
	if err != nil {
		t.Fatalf("GetGraphData failed: %v", err)
	}
	wantSetFocus := []string{"blues", "film", "southern-gothic"}
	if !slices.Equal(gdAfterSet.Focus.PrimaryFocus, wantSetFocus) {
		t.Fatalf("expected PrimaryFocus %v after /tags switch, got %v", wantSetFocus, gdAfterSet.Focus.PrimaryFocus)
	}

	// 3. `/tag update +vampire-horror -blues` nudges epoch focus deterministically with 0 LLM calls
	if err := chatSess.RunTurn(ctx, "/tag update +vampire-horror -blues", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunTurn(/tag update) failed: %v", err)
	}
	if client.chatCalls != 1 {
		t.Errorf("expected 0 chat LLM calls for /tag update, got %d", client.chatCalls)
	}
	gdAfterUpdate, _ := chatSess.GetGraphData(ctx)
	wantUpdatedFocus := []string{"film", "southern-gothic", "vampire-horror"}
	if !slices.Equal(gdAfterUpdate.Focus.PrimaryFocus, wantUpdatedFocus) {
		t.Fatalf("expected PrimaryFocus %v after /tag update, got %v", wantUpdatedFocus, gdAfterUpdate.Focus.PrimaryFocus)
	}

	// 4. Inline `/tag warm 2 ok - last night's movie: Sinners`:
	// appends tag_warm(2) graph marker, strips prefix from catalyst, exposes update_focus_tags,
	// stamps ONLY pinned+epoch onto EventModel (not transient fast_tags!), and counts down 2 -> 1 -> 0!
	chatCallsBeforeWarm := client.chatCalls
	if err := chatSess.RunTurn(ctx, "/tag warm 2 ok - last night's movie: Sinners", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunTurn(/tag warm 2 <prompt>) failed: %v", err)
	}
	if client.chatCalls != chatCallsBeforeWarm+2 {
		t.Fatalf("expected 2 LLM passes (tool call + answer) on warmed Sinners turn, got delta=%d", client.chatCalls-chatCallsBeforeWarm)
	}
	if client.capturedPrompts[len(client.capturedPrompts)-1] != "ok - last night's movie: Sinners" {
		t.Errorf("expected '/tag warm 2' stripped from catalyst prompt, got %q", client.capturedPrompts[len(client.capturedPrompts)-1])
	}
	if gotWarm := chatSess.TagWarmTurns(ctx); gotWarm != 1 {
		t.Errorf("expected timeline WarmTurnsRemaining decremented from 2 -> 1 after first warmed turn, got %d", gotWarm)
	}

	mainAddr := chatSess.GetActiveAddress()
	timeline, _ := graphDB.GetSubGraphTimeline(ctx, mainAddr, mainAddr.GraphID)
	lastModel := timeline[len(timeline)-1]
	if lastModel.Type != thinkgraph.EventModel || !slices.Equal(lastModel.Tags, []string{"film", "sinners", "southern-gothic"}) {
		t.Errorf("expected warmed EventModel stamped strictly with pinned+epoch [film sinners southern-gothic] (excluding fast_tags), got %+v", lastModel)
	}

	// Second warmed turn decrements timeline WarmTurnsRemaining 1 -> 0
	if err := chatSess.RunTurn(ctx, "Tell me about Sammy's guitar", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("Second warmed turn failed: %v", err)
	}
	if gotWarm := chatSess.TagWarmTurns(ctx); gotWarm != 0 {
		t.Errorf("expected timeline WarmTurnsRemaining == 0 after second warmed turn, got %d", gotWarm)
	}

	// Third turn (after warm-in expired under default on_action profile): update_focus_tags is withheld!
	if err := chatSess.RunTurn(ctx, "And what about John Carpenter?", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("Post-warm turn failed: %v", err)
	}
	if client.sawWarmTool[len(client.sawWarmTool)-1] {
		t.Errorf("expected update_focus_tags tool withheld once WarmTurnsRemaining == 0 on on_action profile")
	}
}