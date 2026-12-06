package facade_test

import (
	"encoding/json"
	"strconv"
	"testing"
	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

func TestTurns_ChatStreamSubmitPromptContextSourcesRetryCancelAndInvalidEnvelope(t *testing.T) {
	chunk := thinkspace.NodeChunk{NodeID: uuid.NewV7(), Text: "delta"}
	data, err := facade.MarshalChatStream(chunk)
	if err != nil {
		t.Fatalf("MarshalChatStream failed: %v", err)
	}
	var decoded map[string]map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if decoded["chatStream"]["nodeId"] != chunk.NodeID.String() || decoded["chatStream"]["text"] != "delta" {
		t.Errorf("unexpected chatStream payload: %+v", decoded)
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
