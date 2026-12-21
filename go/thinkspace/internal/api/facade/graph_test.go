package facade_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"uuid"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestProjectEvents_AndCompletedSubGraphPointers(t *testing.T) {
	ev1 := uuid.NewV7()
	ev2 := uuid.NewV7()
	ev3 := uuid.NewV7()
	ev4 := uuid.NewV7()
	ev5 := uuid.NewV7()
	parentID := uuid.NewV7()
	forkID := uuid.NewV7()
	tipID := uuid.NewV7()
	digestID := uuid.NewV7()
	compactedID := uuid.NewV7()

	state := flows.FlowExecutionState{
		Status:  flows.FlowStatusCompleted,
		Summary: "Completed auth implementation",
		Agents: []flows.AgentRecord{
			{
				AgentID:           "ag-1",
				CandidateID:       "c-123",
				Passed:            true,
				Instruction:       "Write tests",
				VerificationTrace: "go test ./...",
				StateDelta:        "diff --git a/src/auth.go b/src/auth.go\n+secret raw diff",
				BaseRef:           "main",
				TargetRef:         "candidate/c-123",
				Files: []workbench.FileChangeRef{
					{Path: "src/auth.go", Status: "added", Additions: 14, Deletions: 0},
				},
			},
		},
		EpicPlan: &flows.EpicGraphPlan{
			Goal:       "Auth Epic",
			Invariants: "Pure interfaces",
			Packages: []flows.WorkPackage{
				{
					ID:          "wp-1",
					Title:       "Auth handler",
					Instruction: "Implement auth",
					TargetFiles: []string{"src/auth.go"},
					AgentCount:  1,
					Status:      flows.WorkPackageCompleted,
					CandidateID: "c-123",
				},
			},
		},
	}
	stateBytes, _ := json.Marshal(state)
	joinBytes, _ := json.Marshal(thinkgraph.BranchJoin{
		JoinedBranch:     "aside-0195",
		ForkPoint:        forkID,
		TipNodeID:        tipID,
		Mode:             thinkgraph.BranchJoinMainDigest,
		DigestID:         digestID,
		CompactedNodeIDs: []uuid.UUID{compactedID},
	})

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
			MaterializedState: stateBytes,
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
		{
			Event: thinkgraph.Event{
				ID:        ev5,
				Timestamp: time.Now(),
				Type:      thinkgraph.EventBranchJoin,
				Content:   "Primary deep output distilled into digest · Aside thread spliced",
				Data:      joinBytes,
			},
		},
	}

	pbEvents := facade.ProjectEvents(nodes)
	if len(pbEvents) != 5 {
		t.Fatalf("expected 5 projected events, got %d", len(pbEvents))
	}

	if msg, ok := pbEvents[0].Payload.(*pb.GraphEvent_Message); !ok || msg.Message.Text != "Hello from user" {
		t.Errorf("unexpected prompt projection: %+v", pbEvents[0].Payload)
	}

	if cr, ok := pbEvents[1].Payload.(*pb.GraphEvent_CandidateResolution); !ok ||
		cr.CandidateResolution.CandidateId != "c-123" ||
		cr.CandidateResolution.VerificationStatus != pb.CandidateVerificationStatus_CANDIDATE_VERIFICATION_STATUS_VERIFIED ||
		cr.CandidateResolution.ResolutionStatus != pb.CandidateResolutionStatus_CANDIDATE_RESOLUTION_STATUS_PENDING ||
		len(cr.CandidateResolution.Files) != 1 ||
		cr.CandidateResolution.Files[0].Status != pb.FileChangeStatus_FILE_CHANGE_STATUS_ADDED {
		t.Errorf("unexpected CandidateResolution projection: %+v", pbEvents[1].Payload)
	}

	flowEv, ok := pbEvents[2].Payload.(*pb.GraphEvent_FlowExecution)
	if !ok || flowEv.FlowExecution.Status != pb.FlowStatus_FLOW_STATUS_COMPLETED {
		t.Fatalf("unexpected FlowExecution projection: %+v", pbEvents[2].Payload)
	}
	if flowEv.FlowExecution.Agents[0].StateDelta != "" || len(flowEv.FlowExecution.Agents[0].Files) != 1 {
		t.Errorf("expected raw StateDelta stripped and Files retained, got %+v", flowEv.FlowExecution.Agents[0])
	}
	if flowEv.FlowExecution.EpicPlan == nil ||
		flowEv.FlowExecution.EpicPlan.Goal != "Auth Epic" ||
		len(flowEv.FlowExecution.EpicPlan.Packages) != 1 ||
		flowEv.FlowExecution.EpicPlan.Packages[0].Status != pb.WorkPackageStatus_WORK_PACKAGE_STATUS_COMPLETED {
		t.Errorf("expected EpicPlan projected onto FlowExecution, got %+v", flowEv.FlowExecution.EpicPlan)
	}

	if fd, ok := pbEvents[3].Payload.(*pb.GraphEvent_FileDelta); !ok || fd.FileDelta.Path != "internal/auth/handler.go" || fd.FileDelta.ParentId != parentID.String() {
		t.Errorf("unexpected FileDelta projection: %+v", pbEvents[3].Payload)
	}

	bj, ok := pbEvents[4].Payload.(*pb.GraphEvent_BranchJoin)
	if !ok ||
		bj.BranchJoin.JoinedBranch != "aside-0195" ||
		bj.BranchJoin.ForkPoint != forkID.String() ||
		bj.BranchJoin.TipNodeId != tipID.String() ||
		bj.BranchJoin.Mode != pb.BranchJoinMode_BRANCH_JOIN_MODE_MAIN_DIGEST ||
		bj.BranchJoin.DigestId != digestID.String() ||
		len(bj.BranchJoin.CompactedNodeIds) != 1 ||
		bj.BranchJoin.CompactedNodeIds[0] != compactedID.String() {
		t.Errorf("unexpected BranchJoin projection: %+v", pbEvents[4].Payload)
	}
}

func TestGraphSyncStreamAndNavigationCommands(t *testing.T) {
	coord := facade.ProjectionCoordinate{SpaceID: "space-1", ChatID: "chat-1", ProjectionID: "main"}
	node := thinkgraph.Node{
		Event: thinkgraph.Event{
			ID:        uuid.NewV7(),
			Timestamp: time.Now().UTC(),
			Type:      thinkgraph.EventModel,
			Content:   "Durable payload",
		},
	}

	streamBytes, err := facade.MarshalStreamedGraphEvent(node, coord)
	if err != nil {
		t.Fatalf("MarshalStreamedGraphEvent failed: %v", err)
	}
	var streamMap map[string]any
	_ = json.Unmarshal(streamBytes, &streamMap)
	if streamMap["streamedGraphEvent"] == nil {
		t.Errorf("expected streamedGraphEvent wrapper")
	}

	histBytes, err := facade.MarshalSyncHistory(
		[]thinkgraph.Node{node},
		[]thinkgraph.DigestMeta{{ID: uuid.NewV7(), Title: "Core Rules", Summary: "Sticky", IsSticky: true}},
		thinkgraph.AttentionFocus{PrimaryFocus: []string{"go"}},
		"cur-1",
		true,
		coord,
	)
	if err != nil || len(histBytes) == 0 || !strings.Contains(string(histBytes), "Core Rules") || !strings.Contains(string(histBytes), "DIGEST_KIND_MAIN") {
		t.Fatalf("MarshalSyncHistory failed: %v (%s)", err, string(histBytes))
	}

	subBytes, err := facade.MarshalSyncSubGraph([]thinkgraph.Node{node}, facade.ProjectionCoordinate{
		SpaceID: "space-1", ChatID: "chat-1", ProjectionID: "flow-123",
	})
	if err != nil || len(subBytes) == 0 {
		t.Fatalf("MarshalSyncSubGraph failed: %v", err)
	}

	inbHist, err := facade.UnmarshalInbound([]byte(`{"loadHistory":{"spaceId":"s1","chatId":"c1","cursor":"cur","limit":20,"digestLimit":10}}`))
	if err != nil || inbHist.LoadHistory == nil || inbHist.LoadHistory.Limit != 20 || inbHist.LoadHistory.DigestLimit != 10 {
		t.Fatalf("unexpected LoadHistory decode: %+v (err=%v)", inbHist, err)
	}

	for _, tc := range []struct {
		raw      string
		wantType string
	}{
		{`{"loadSubGraph":{"spaceId":"s1","chatId":"c1","graphId":"flow-1"}}`, "load_sub_graph"},
		{`{"forkChat":{"spaceId":"s1","chatId":"c1","targetEventId":"ev-1"}}`, "fork_chat"},
		{`{"inlineEdit":{"spaceId":"s1","chatId":"c1","targetEventId":"ev-1","newText":"edited"}}`, "inline_edit"},
		{`{"switchBranch":{"spaceId":"s1","chatId":"c1","targetBranch":"b2"}}`, "switch_branch"},
	} {
		inb, err := facade.UnmarshalInbound([]byte(tc.raw))
		if err != nil || inb.Type != tc.wantType {
			t.Errorf("UnmarshalInbound(%s) = %+v, err=%v; want type %q", tc.raw, inb, err, tc.wantType)
		}
	}
}
