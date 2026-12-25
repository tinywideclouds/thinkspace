package facade_test

import (
	"strconv"
	"testing"
	"uuid"

	"google.golang.org/protobuf/encoding/protojson"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

func TestTurns_ChatStreamSubmitPromptContextSourcesRetryCancelAndInvalidEnvelope(t *testing.T) {
	strict := protojson.UnmarshalOptions{DiscardUnknown: false}

	nodeID := uuid.NewV7()
	coord := facade.CoordinateFromAddress(&thinkgraph.ChatAddress{
		ProjectID: "golang-space",
		ChatID:    "chat-42",
		SubGraph:  thinkgraph.SubGraph{Name: "aside-0195"},
	})
	data, err := facade.MarshalChatStream(nodeID, "delta", coord)
	if err != nil {
		t.Fatalf("MarshalChatStream failed: %v", err)
	}
	var pbStreamEv pb.WSEvent
	if err := strict.Unmarshal(data, &pbStreamEv); err != nil {
		t.Fatalf("strict unmarshal ChatStream failed: %v", err)
	}
	cs := pbStreamEv.GetChatStream()
	if cs == nil ||
		cs.NodeId != nodeID.String() ||
		cs.Text != "delta" ||
		cs.GetCoordinate().GetSpaceId() != "golang-space" ||
		cs.GetCoordinate().GetChatId() != "chat-42" ||
		cs.GetCoordinate().GetProjectionId() != "aside-0195" {
		t.Errorf("unexpected ChatStream coordinate payload: %+v", cs)
	}

	customRaw := `{"submitPrompt":{"text":"Run race pipeline","spaceId":"s1","chatId":"c1","targetFlow":"audit_race","contextSources":[{"kind":"wikipedia","title":"Epic of Gilgamesh","url":"https://en.wikipedia.org/wiki/Epic_of_Gilgamesh","description":"Mesopotamian epic"}]}}`
	customInb, err := facade.UnmarshalInbound([]byte(customRaw))
	if err != nil {
		t.Fatalf("UnmarshalInbound(targetFlow + contextSources) failed: %v", err)
	}
	if customInb.SubmitPrompt.TargetFlow != "audit_race" || customInb.SubmitPrompt.EffectiveTargetFlow() != "audit_race" {
		t.Errorf("expected EffectiveTargetFlow 'audit_race', got %+v", customInb.SubmitPrompt)
	}
	if len(customInb.SubmitPrompt.ContextSources) != 1 ||
		customInb.SubmitPrompt.ContextSources[0].Title != "Epic of Gilgamesh" ||
		customInb.SubmitPrompt.ContextSources[0].URL != "https://en.wikipedia.org/wiki/Epic_of_Gilgamesh" {
		t.Errorf("unexpected ContextSources: %+v", customInb.SubmitPrompt.ContextSources)
	}

	retryRaw := `{"retryTurn":{"spaceId":"s1","chatId":"c1","targetEventId":"ev-99","roleOverride":"manager","targetFlow":"guided_epic"}}`
	retryInb, err := facade.UnmarshalInbound([]byte(retryRaw))
	if err != nil || retryInb.Type != "retry_turn" || retryInb.RetryTurn == nil {
		t.Fatalf("UnmarshalInbound(retryTurn) failed: %+v (err=%v)", retryInb, err)
	}
	if retryInb.RetryTurn.TargetEventID != "ev-99" || retryInb.RetryTurn.TargetFlow != "guided_epic" {
		t.Errorf("unexpected RetryTurn payload: %+v", retryInb.RetryTurn)
	}

	cancelRaw := `{"cancelTurn":{"spaceId":"s1","chatId":"c1"}}`
	cancelInb, err := facade.UnmarshalInbound([]byte(cancelRaw))
	if err != nil || cancelInb.Type != "cancel_turn" || cancelInb.CancelTurn == nil {
		t.Fatalf("UnmarshalInbound(cancelTurn) failed: %+v (err=%v)", cancelInb, err)
	}
	if cancelInb.CancelTurn.SpaceID != "s1" || cancelInb.CancelTurn.ChatID != "c1" {
		t.Errorf("unexpected CancelTurn payload: %+v", cancelInb.CancelTurn)
	}

	for _, tc := range []struct {
		val  int
		want flows.EscalationFlow
	}{
		{0, flows.EscalationFlowUnspecified},
		{1, flows.EscalationFlowAuto},
		{2, flows.EscalationFlowFanOut},
		{3, flows.EscalationFlowGuidedEpic},
		{4, flows.EscalationFlowEpic},
		{99, flows.EscalationFlowUnspecified},
	} {
		raw := `{"submitPrompt":{"text":"Audit","spaceId":"s1","chatId":"c1","flowOverride":` + strconv.Itoa(tc.val) + `,"roleOverride":"manager","additionalContext":"Extra"}}`
		inb, err := facade.UnmarshalInbound([]byte(raw))
		if err != nil {
			t.Fatalf("UnmarshalInbound failed: %v", err)
		}
		if inb.SubmitPrompt.FlowOverride != tc.want || inb.SubmitPrompt.RoleOverride != "manager" || inb.SubmitPrompt.AdditionalContext != "Extra" {
			t.Errorf("unexpected SubmitPrompt: %+v", inb.SubmitPrompt)
		}
	}

	if _, err := facade.UnmarshalInbound([]byte(`{"unknownPayload":{}}`)); err == nil {
		t.Errorf("expected error on unknown payload")
	}
	if _, err := facade.UnmarshalInbound([]byte(`{bad json`)); err == nil {
		t.Errorf("expected error on malformed JSON")
	}
}

func TestTurns_AsideInboundAndOutboundCodecs(t *testing.T) {
	strict := protojson.UnmarshalOptions{DiscardUnknown: false}

	startInb, err := facade.UnmarshalInbound([]byte(`{"startAside":{"spaceId":"s1","chatId":"c1","forkPoint":"ev-1","initialPrompt":"Quick side check"}}`))
	if err != nil || startInb.Type != "start_aside" || startInb.StartAside == nil {
		t.Fatalf("UnmarshalInbound(startAside) failed: %+v (err=%v)", startInb, err)
	}
	if startInb.StartAside.ForkPoint != "ev-1" || startInb.StartAside.InitialPrompt != "Quick side check" {
		t.Errorf("unexpected StartAside: %+v", startInb.StartAside)
	}

	asidePromptInb, err := facade.UnmarshalInbound([]byte(`{"submitAsidePrompt":{"spaceId":"s1","chatId":"c1","asideBranch":"aside-123","text":"Follow-up"}}`))
	if err != nil || asidePromptInb.Type != "submit_aside_prompt" || asidePromptInb.SubmitAsidePrompt == nil {
		t.Fatalf("UnmarshalInbound(submitAsidePrompt) failed: %+v (err=%v)", asidePromptInb, err)
	}
	if asidePromptInb.SubmitAsidePrompt.AsideBranch != "aside-123" || asidePromptInb.SubmitAsidePrompt.Text != "Follow-up" {
		t.Errorf("unexpected SubmitAsidePrompt: %+v", asidePromptInb.SubmitAsidePrompt)
	}

	rejoinInb, err := facade.UnmarshalInbound([]byte(`{"rejoinAside":{"spaceId":"s1","chatId":"c1","asideBranch":"aside-123","mode":"BRANCH_JOIN_MODE_MAIN_DIGEST"}}`))
	if err != nil || rejoinInb.Type != "rejoin_aside" || rejoinInb.RejoinAside == nil {
		t.Fatalf("UnmarshalInbound(rejoinAside) failed: %+v (err=%v)", rejoinInb, err)
	}
	if rejoinInb.RejoinAside.Mode != thinkgraph.BranchJoinMainDigest {
		t.Errorf("expected mode 'main_digest', got %q", rejoinInb.RejoinAside.Mode)
	}

	cancelAsideInb, err := facade.UnmarshalInbound([]byte(`{"cancelAsideTurn":{"spaceId":"s1","chatId":"c1","asideBranch":"aside-123"}}`))
	if err != nil || cancelAsideInb.Type != "cancel_aside_turn" || cancelAsideInb.CancelAsideTurn == nil {
		t.Fatalf("UnmarshalInbound(cancelAsideTurn) failed: %+v (err=%v)", cancelAsideInb, err)
	}

	parkAsideInb, err := facade.UnmarshalInbound([]byte(`{"parkAside":{"spaceId":"s1","chatId":"c1","asideBranch":"aside-123"}}`))
	if err != nil || parkAsideInb.Type != "park_aside" || parkAsideInb.ParkAside == nil {
		t.Fatalf("UnmarshalInbound(parkAside) failed: %+v (err=%v)", parkAsideInb, err)
	}
	if parkAsideInb.ParkAside.AsideBranch != "aside-123" {
		t.Errorf("unexpected ParkAside branch: %+v", parkAsideInb.ParkAside)
	}

	startedBytes, err := facade.MarshalAsideStarted("s1", "c1", "aside-123", "ev-1")
	if err != nil {
		t.Fatalf("MarshalAsideStarted failed: %v", err)
	}
	var pbStarted pb.WSEvent
	if err := strict.Unmarshal(startedBytes, &pbStarted); err != nil {
		t.Fatalf("strict unmarshal AsideStarted failed: %v", err)
	}
	if pbStarted.GetAsideStarted().GetAsideBranch() != "aside-123" || pbStarted.GetAsideStarted().GetForkPoint() != "ev-1" {
		t.Errorf("unexpected AsideStarted proto: %+v", pbStarted.GetAsideStarted())
	}

	digestID := uuid.NewV7()
	rejoinedBytes, err := facade.MarshalAsideRejoined(
		"s1",
		"c1",
		"aside-123",
		"main",
		"join-1",
		thinkgraph.BranchJoinAsideDigest,
		[]thinkgraph.DigestMeta{{
			ID:      digestID,
			Kind:    thinkgraph.DigestKindAside,
			Title:   "Aside Summary",
			Summary: "Key findings",
			Tags:    []string{"aside"},
		}},
	)
	if err != nil {
		t.Fatalf("MarshalAsideRejoined failed: %v", err)
	}
	var pbRejoined pb.WSEvent
	if err := strict.Unmarshal(rejoinedBytes, &pbRejoined); err != nil {
		t.Fatalf("strict unmarshal AsideRejoined failed: %v", err)
	}
	gotRej := pbRejoined.GetAsideRejoined()
	if gotRej == nil ||
		gotRej.JoinNodeId != "join-1" ||
		gotRej.Mode != pb.BranchJoinMode_BRANCH_JOIN_MODE_ASIDE_DIGEST ||
		len(gotRej.Digests) != 1 ||
		gotRej.Digests[0].Id != digestID.String() ||
		gotRej.Digests[0].Kind != pb.DigestKind_DIGEST_KIND_ASIDE {
		t.Errorf("unexpected AsideRejoined proto: %+v", gotRej)
	}
}

func TestTurns_ContextStrategyAndModelThinkingOverrides(t *testing.T) {
	raw := `{"submitPrompt":{"text":"Check cache","spaceId":"s1","chatId":"c1","contextStrategy":"CONTEXT_STRATEGY_SHORT","modelOverride":"gemini-4-carbon","thinkingOverride":"max"}}`
	inb, err := facade.UnmarshalInbound([]byte(raw))
	if err != nil || inb.SubmitPrompt == nil {
		t.Fatalf("UnmarshalInbound failed: %v", err)
	}
	if inb.SubmitPrompt.ContextStrategy != "short" ||
		inb.SubmitPrompt.ModelOverride != "gemini-4-carbon" ||
		inb.SubmitPrompt.ThinkingOverride != "max" {
		t.Errorf("unexpected SubmitPrompt overrides: %+v", inb.SubmitPrompt)
	}

	retryRaw := `{"retryTurn":{"spaceId":"s1","chatId":"c1","targetEventId":"ev-1","contextStrategy":"CONTEXT_STRATEGY_LONG","modelOverride":"gemini-4-neon","thinkingOverride":"low"}}`
	retryInb, err := facade.UnmarshalInbound([]byte(retryRaw))
	if err != nil || retryInb.RetryTurn == nil {
		t.Fatalf("UnmarshalInbound(retryTurn) failed: %v", err)
	}
	if retryInb.RetryTurn.ContextStrategy != "long" ||
		retryInb.RetryTurn.ModelOverride != "gemini-4-neon" ||
		retryInb.RetryTurn.ThinkingOverride != "low" {
		t.Errorf("unexpected RetryTurn overrides: %+v", retryInb.RetryTurn)
	}
}