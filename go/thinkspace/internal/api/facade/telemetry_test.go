package facade_test

import (
	"encoding/json"
	"testing"
	"time"
	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
)

func TestTelemetry_MarshalAllPayloads(t *testing.T) {
	ts := time.Date(2026, 11, 27, 18, 0, 0, 0, time.UTC)

	cases := []struct {
		name      string
		event     telemetry.Event
		wantField string
	}{
		{
			name: "FlowPayload",
			event: telemetry.Event{
				ID:        uuid.NewV7(),
				Type:      "status",
				Timestamp: ts,
				Message:   "msg",
				Payload:   flows.FlowTelemetry{FlowID: "flow-1", TaskID: "t1", AgentCount: 2},
			},
			wantField: "flowPayload",
		},
		{
			name: "AgentPayload",
			event: telemetry.Event{
				ID:        uuid.NewV7(),
				Type:      "status",
				Timestamp: ts,
				Message:   "msg",
				Payload:   flows.AgentTelemetry{FlowID: "flow-1", AgentID: "agent-1", Attempt: 2},
			},
			wantField: "agentPayload",
		},
		{
			name: "TransitionPayload",
			event: telemetry.Event{
				ID:        uuid.NewV7(),
				Type:      "status",
				Timestamp: ts,
				Message:   "msg",
				Payload:   flows.TransitionTelemetry{TargetThinkState: "golang"},
			},
			wantField: "transitionPayload",
		},
		{
			name: "EscalationPayload",
			event: telemetry.Event{
				ID:        uuid.NewV7(),
				Type:      "status",
				Timestamp: ts,
				Message:   "msg",
				Payload: flows.EscalationTelemetry{
					Objective:       "Audit tests",
					ContextBrief:    "Keep additive",
					RecommendedFlow: flows.EscalationFlowGuidedEpic,
				},
			},
			wantField: "escalationPayload",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := facade.MarshalTelemetryEvent("manager", tc.event)
			if err != nil {
				t.Fatalf("MarshalTelemetryEvent failed: %v", err)
			}
			var decoded map[string]any
			if err := json.Unmarshal(data, &decoded); err != nil {
				t.Fatalf("unmarshal failed: %v", err)
			}
			evObj := decoded["telemetryEvent"].(map[string]any)["event"].(map[string]any)
			if evObj[tc.wantField] == nil {
				t.Errorf("expected %q on telemetry event, got %+v", tc.wantField, evObj)
			}
		})
	}
}
