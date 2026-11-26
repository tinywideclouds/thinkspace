package api_test

import (
	"encoding/json"
	"testing"
	"time"
	"uuid"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestProjectGraph(t *testing.T) {
	ev1 := uuid.NewV7()
	ev2 := uuid.NewV7()
	ev3 := uuid.NewV7()
	ev4 := uuid.NewV7()
	parentID := uuid.NewV7()

	nodes := []thinkgraph.Node{
		{
			Event: thinkgraph.Event{
				ID:        ev1,
				Timestamp: time.Now(),
				Type:      thinkgraph.EventPrompt,
				Content:   "Hello from user",
			},
		},
		{
			Event: thinkgraph.Event{
				ID:        ev2,
				Timestamp: time.Now(),
				Type:      thinkspace.EventCandidateResolution,
				Data:      []byte(`{"candidate_id":"c-123","passed":true,"verification_status":"verified","resolution_status":"pending","accepted":false,"base_ref":"main","target_ref":"candidate/c-123","files":[{"path":"src/auth.go","status":"added","additions":14,"deletions":0}],"reason":"all tests passed"}`),
			},
		},
		{
			Event: thinkgraph.Event{
				ID:        ev3,
				Timestamp: time.Now(),
				Type:      flows.EventFlowLifecycle,
				Data:      []byte(`{"flow_id":"` + ev3.String() + `","task_id":"task-123","task_prompt":"Architect backend"}`),
			},
			MaterializedState: []byte(`{"status":1,"agents":[{"agent_id":"ag-1","candidate_id":"c-123","instruction":"Write tests","base_ref":"main","target_ref":"candidate/c-123","files":[{"path":"src/auth.go","status":"added","additions":14,"deletions":0}]}]}`),
		},
		{
			Event: thinkgraph.Event{
				ID:        ev4,
				Timestamp: time.Now(),
				Type:      thinkspace.EventFileUpdate,
				Content:   "Updated auth handler",
				Edges:     map[string]string{"parent_id": parentID.String()},
				Data:      []byte(`{"path":"internal/auth/handler.go","action":"modify"}`),
			},
		},
	}

	pbEvents := api.ProjectEvents(nodes)

	if len(pbEvents) != 4 {
		t.Fatalf("expected 4 projected events, got %d", len(pbEvents))
	}

	msgPayload, ok := pbEvents[0].Payload.(*pb.GraphEvent_Message)
	if !ok {
		t.Fatalf("expected first event to map to Message payload")
	}
	if msgPayload.Message.Text != "Hello from user" {
		t.Errorf("expected text 'Hello from user', got %s", msgPayload.Message.Text)
	}

	resPayload, ok := pbEvents[1].Payload.(*pb.GraphEvent_CandidateResolution)
	if !ok {
		t.Fatalf("expected second event to map to CandidateResolution payload")
	}
	cr := resPayload.CandidateResolution
	if cr.CandidateId != "c-123" ||
		!cr.Passed ||
		cr.VerificationStatus != "verified" ||
		cr.ResolutionStatus != "pending" ||
		cr.Accepted ||
		cr.BaseRef != "main" ||
		cr.TargetRef != "candidate/c-123" ||
		len(cr.Files) != 1 ||
		cr.Files[0].Path != "src/auth.go" ||
		cr.Files[0].Additions != 14 {
		t.Errorf("unexpected CandidateResolution pointer manifest: %+v", cr)
	}

	flowPayload, ok := pbEvents[2].Payload.(*pb.GraphEvent_FlowExecution)
	if !ok {
		t.Fatalf("expected third event to map to FlowExecution payload")
	}
	if flowPayload.FlowExecution.FlowId != ev3.String() {
		t.Errorf("expected flow_id %s, got %s", ev3.String(), flowPayload.FlowExecution.FlowId)
	}
	if flowPayload.FlowExecution.Status != pb.FlowStatus_FLOW_STATUS_RUNNING {
		t.Errorf("expected status RUNNING, got %v", flowPayload.FlowExecution.Status)
	}
	if len(flowPayload.FlowExecution.Agents) != 1 {
		t.Fatalf("expected 1 agent, got %d", len(flowPayload.FlowExecution.Agents))
	}
	ag := flowPayload.FlowExecution.Agents[0]
	if ag.CandidateId != "c-123" || ag.BaseRef != "main" || ag.TargetRef != "candidate/c-123" || len(ag.Files) != 1 {
		t.Errorf("expected agent pointer manifest preserved, got %+v", ag)
	}

	deltaPayload, ok := pbEvents[3].Payload.(*pb.GraphEvent_FileDelta)
	if !ok {
		t.Fatalf("expected fourth event to map to FileDelta payload")
	}
	if deltaPayload.FileDelta.Path != "internal/auth/handler.go" || deltaPayload.FileDelta.Summary != "Updated auth handler" || deltaPayload.FileDelta.ParentId != parentID.String() {
		t.Errorf("unexpected FileDelta payload: %+v", deltaPayload.FileDelta)
	}
}

func TestProjectGraph_CompletedSubGraphPreservesAgentPointerManifestAndOmitsRawDiff(t *testing.T) {
	flowID := uuid.NewV7()
	taskID := uuid.NewV7()
	resID := uuid.NewV7()

	state := flows.FlowExecutionState{
		Status:  flows.FlowStatusCompleted,
		Summary: "Completed auth implementation",
		Agents: []flows.AgentRecord{
			{
				AgentID:           "agent-1",
				CandidateID:       "cand-auth-1",
				Passed:            true,
				Instruction:       "Add bearer auth middleware",
				VerificationTrace: "go test ./...",
				StateDelta:        "diff --git a/auth.go b/auth.go\n+secret raw diff",
				BaseRef:           "main",
				TargetRef:         "candidate/cand-auth-1",
				Files: []workbench.FileChangeRef{
					{Path: "auth.go", Status: "modified", Additions: 12, Deletions: 2},
				},
			},
		},
	}
	stateBytes, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("marshal state failed: %v", err)
	}

	subGraphNodes := []thinkgraph.Node{
		{
			Event: thinkgraph.Event{
				ID:        taskID,
				Timestamp: time.Now().UTC(),
				Type:      thinkgraph.EventPrompt,
				Content:   "Add bearer auth middleware",
				Metadata:  map[string]string{"agent_id": "agent-1"},
			},
		},
		{
			Event: thinkgraph.Event{
				ID:        flowID,
				Timestamp: time.Now().UTC(),
				Type:      flows.EventFlowLifecycle,
				Content:   "Completed auth implementation",
				Data:      []byte(`{"flow_id":"flow-` + flowID.String() + `","task_id":"chat-1","task_prompt":"Add bearer auth middleware"}`),
			},
			MaterializedState: stateBytes,
		},
		{
			Event: thinkgraph.Event{
				ID:        resID,
				Timestamp: time.Now().UTC(),
				Type:      thinkspace.EventCandidateResolution,
				Content:   "Proposal ACCEPTED. Reason: merged",
				Metadata:  map[string]string{"agent_id": "agent-1"},
				Edges:     map[string]string{"parent_id": taskID.String()},
				Data:      []byte(`{"candidate_id":"cand-auth-1","resolution_status":"accepted","accepted":true,"base_ref":"main","target_ref":"proposal-cand-auth-1","reason":"merged"}`),
			},
		},
	}

	projected := api.ProjectEvents(subGraphNodes)
	if len(projected) != 3 {
		t.Fatalf("expected 3 projected subgraph events, got %d", len(projected))
	}

	flowEv, ok := projected[1].Payload.(*pb.GraphEvent_FlowExecution)
	if !ok {
		t.Fatalf("expected FlowExecution payload on lifecycle node")
	}
	if flowEv.FlowExecution.Status != pb.FlowStatus_FLOW_STATUS_COMPLETED {
		t.Errorf("expected FLOW_STATUS_COMPLETED, got %v", flowEv.FlowExecution.Status)
	}
	if len(flowEv.FlowExecution.Agents) != 1 {
		t.Fatalf("expected 1 agent record, got %d", len(flowEv.FlowExecution.Agents))
	}
	agent := flowEv.FlowExecution.Agents[0]
	if agent.CandidateId != "cand-auth-1" || !agent.Passed || agent.VerificationTrace != "go test ./..." {
		t.Errorf("expected completed agent metadata preserved, got %+v", agent)
	}
	if agent.StateDelta != "" {
		t.Errorf("expected outbound projection not to emit raw StateDelta, got %q", agent.StateDelta)
	}
	if len(agent.Files) != 1 || agent.Files[0].Path != "auth.go" || agent.Files[0].Additions != 12 {
		t.Errorf("expected agent Files pointer manifest on projected record, got %+v", agent.Files)
	}

	resEv, ok := projected[2].Payload.(*pb.GraphEvent_CandidateResolution)
	if !ok {
		t.Fatalf("expected CandidateResolution payload on resolution node")
	}
	if resEv.CandidateResolution.CandidateId != "cand-auth-1" || !resEv.CandidateResolution.Accepted || resEv.CandidateResolution.ResolutionStatus != "accepted" {
		t.Errorf("unexpected resolution payload: %+v", resEv.CandidateResolution)
	}
}

func TestProjectGraph_FlowStatusMapping(t *testing.T) {
	testCases := []struct {
		domainStatus   flows.FlowStatus
		expectedStatus pb.FlowStatus
	}{
		{flows.FlowStatusRunning, pb.FlowStatus_FLOW_STATUS_RUNNING},
		{flows.FlowStatusCompleted, pb.FlowStatus_FLOW_STATUS_COMPLETED},
		{flows.FlowStatusFailed, pb.FlowStatus_FLOW_STATUS_FAILED},
	}

	for _, tc := range testCases {
		state := flows.FlowExecutionState{
			Status: tc.domainStatus,
		}
		stateBytes, _ := json.Marshal(state)

		nodes := []thinkgraph.Node{
			{
				Event: thinkgraph.Event{
					ID:   uuid.NewV7(),
					Type: flows.EventFlowLifecycle,
					Data: []byte(`{"flow_id":"f-123"}`),
				},
				MaterializedState: stateBytes,
			},
		}

		pbEvents := api.ProjectEvents(nodes)
		if len(pbEvents) != 1 {
			t.Fatalf("failed to project node for status %v", tc.domainStatus)
		}

		payload, ok := pbEvents[0].Payload.(*pb.GraphEvent_FlowExecution)
		if !ok {
			t.Fatalf("failed to cast projected node to FlowExecution")
		}

		if payload.FlowExecution.Status != tc.expectedStatus {
			t.Errorf("Expected domain status %v to map to %v, got %v",
				tc.domainStatus, tc.expectedStatus, payload.FlowExecution.Status)
		}
	}
}
