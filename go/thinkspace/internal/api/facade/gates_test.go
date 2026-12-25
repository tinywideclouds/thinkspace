package facade_test

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"uuid"

	"google.golang.org/protobuf/encoding/protojson"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestGates_InboundAndOutboundCodecs(t *testing.T) {
	strictProtoUnmarshaler := protojson.UnmarshalOptions{DiscardUnknown: false}

	for _, tc := range []struct {
		val  int
		want flows.FlowStrategy
	}{
		{0, flows.StrategyManual},
		{1, flows.StrategySkip},
		{2, flows.StrategyManual},
		{3, flows.StrategyReview},
		{4, flows.StrategyRefine},
		{99, flows.StrategyManual},
	} {
		inb, err := facade.UnmarshalInbound([]byte(`{"selectStrategy":{"strategyId":` + strconv.Itoa(tc.val) + `,"autoAccept":true,"challengeRetention":"CHALLENGE_RETENTION_EPHEMERAL"}}`))
		if err != nil ||
			inb.SelectStrategy == nil ||
			inb.SelectStrategy.StrategyID != tc.want ||
			!inb.SelectStrategy.AutoAccept ||
			inb.SelectStrategy.ChallengeRetention != "ephemeral" {
			t.Errorf("selectStrategy(%d) = %+v (err=%v), want %q", tc.val, inb, err, tc.want)
		}
	}

	stratBytes, err := facade.MarshalRequestStrategy()
	if err != nil || !strings.Contains(string(stratBytes), "requestStrategy") {
		t.Errorf("MarshalRequestStrategy failed: %s (err=%v)", string(stratBytes), err)
	}

	revBytes, err := facade.MarshalRequestReview("Pick winner", []facade.CandidateReviewOption{
		{
			CandidateID:       "cand-1",
			BranchRef:         "candidate/cand-1",
			AgentID:           "agent-1",
			Passed:            true,
			IsSynthesis:       false,
			VerificationTrace: "[VERIFY] ok",
			Files: []workbench.FileChangeRef{
				{
					Path:      "sumerian/Illa/Shuruppak/part-1.md",
					OldPath:   "sumerian/draft-part-1.md",
					Status:    "renamed",
					Additions: 120,
					Deletions: 4,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("MarshalRequestReview failed: %v", err)
	}
	if strings.Contains(string(revBytes), `"old_path"`) {
		t.Fatalf("MarshalRequestReview leaked snake_case 'old_path' instead of protojson 'oldPath': %s", string(revBytes))
	}

	var strictRevEvent pb.WSEvent
	if unmarshalErr := strictProtoUnmarshaler.Unmarshal(revBytes, &strictRevEvent); unmarshalErr != nil {
		t.Fatalf("MarshalRequestReview output failed strict protojson WSEvent unmarshal: %v\npayload: %s", unmarshalErr, string(revBytes))
	}
	gotRev := strictRevEvent.GetRequestReview()
	if gotRev == nil ||
		gotRev.Branch != "candidate/cand-1" ||
		gotRev.Prompt != "Pick winner" ||
		len(gotRev.Candidates) != 1 ||
		len(gotRev.Candidates[0].Files) != 1 ||
		gotRev.Candidates[0].Files[0].OldPath != "sumerian/draft-part-1.md" ||
		gotRev.Candidates[0].Files[0].Status != pb.FileChangeStatus_FILE_CHANGE_STATUS_RENAMED {
		t.Errorf("unexpected decoded pb.RequestReview: %+v", gotRev)
	}

	revIn, err := facade.UnmarshalInbound([]byte(`{"reviewDecision":{"branch":"candidate/cand-1","accepted":true,"reason":"clean"}}`))
	if err != nil || revIn.ReviewDecision == nil || !revIn.ReviewDecision.Accepted || revIn.ReviewDecision.Reason != "clean" {
		t.Errorf("unexpected ReviewDecision: %+v (err=%v)", revIn, err)
	}

	prevBytes, err := facade.MarshalPreviewContext(gate.TurnContext{
		SpaceID:             "golang",
		ChatID:              "chat-1",
		PreviewID:           "prev-1",
		Stage:               gate.ContextStageWorker,
		ManagerSystemPrompt: "Rules",
		LongTermMemory:      []string{"Digest"},
	})
	if err != nil || !strings.Contains(string(prevBytes), "CONTEXT_STAGE_WORKER") {
		t.Errorf("MarshalPreviewContext failed: %s (err=%v)", string(prevBytes), err)
	}

	appIn, err := facade.UnmarshalInbound([]byte(`{"approveContext":{"approved":true,"retainedFilePaths":["src/a.go"],"retainedHistoryIndices":[0,2],"branchInstructions":{"agent-1":"Updated worker task"}}}`))
	if err != nil ||
		appIn.ApproveContext == nil ||
		!appIn.ApproveContext.Approved ||
		len(appIn.ApproveContext.RetainedHistoryIndices) != 2 ||
		appIn.ApproveContext.BranchInstructions["agent-1"] != "Updated worker task" {
		t.Errorf("unexpected ApproveContext: %+v (err=%v)", appIn, err)
	}

	scaffBytes, err := facade.MarshalRequestScaffold(tools.ScaffoldApprovalRequest{
		Reasoning: "code task",
		Spec: thinkspace.ScaffoldSpec{
			SpaceID:                "ts-space",
			SourceRoot:             "main",
			ThinkState:             "typescript",
			HasToolchain:           true,
			RecommendedRuntime:     thinkstate.RuntimeContainer,
			RecommendedLocalVerify: thinkstate.VerifyLevelSafe,
			ScaffoldDirectories:    []string{"src"},
			ConfigTargetPath:       "/space/chats/configs/typescript.yaml",
			DefaultConfigYAML:      "typescript:\n  version: 3\n",
			Container: thinkspace.ContainerRuntimeProfile{
				Supported: true,
				State:     thinkspace.ContainerStateNeedsProvision,
				Ready:     true,
				Image:     "thinkspace/typescript-plugin:latest",
			},
			LocalProfiles: []thinkspace.LocalVerifyProfile{
				{Level: thinkstate.VerifyLevelNone, Ready: true},
				{
					Level:           thinkstate.VerifyLevelSafe,
					Ready:           true,
					ActiveCommands:  []string{"npx tsc --noEmit"},
					SkippedCommands: []string{"npx vitest run"},
					Requirements: []thinkstate.RequirementCheckResult{
						{ID: "tsc", Name: "TypeScript", Satisfied: true, Detail: "5.8.2"},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("MarshalRequestScaffold failed: %v", err)
	}
	var strictScaffEv pb.WSEvent
	if err := strictProtoUnmarshaler.Unmarshal(scaffBytes, &strictScaffEv); err != nil {
		t.Fatalf("strict unmarshal RequestScaffold failed: %v\npayload: %s", err, string(scaffBytes))
	}
	if strictScaffEv.GetRequestScaffold().GetSpec().GetThinkState() != "typescript" ||
		strictScaffEv.GetRequestScaffold().GetSpec().GetRecommendedRuntime() != pb.RuntimeKind_RUNTIME_KIND_CONTAINER ||
		len(strictScaffEv.GetRequestScaffold().GetSpec().GetLocalProfiles()) != 2 {
		t.Errorf("unexpected decoded RequestScaffold: %+v", strictScaffEv.GetRequestScaffold())
	}

	scaffIn, err := facade.UnmarshalInbound([]byte(`{"scaffoldDecision":{"approved":true,"selectedRuntime":"RUNTIME_KIND_LOCAL","localVerify":"LOCAL_VERIFY_LEVEL_NONE","customConfigYaml":"typescript:\n  version: 3\n"}}`))
	if err != nil ||
		scaffIn.ScaffoldDecision == nil ||
		!scaffIn.ScaffoldDecision.Approved ||
		scaffIn.ScaffoldDecision.SelectedRuntime != thinkstate.RuntimeLocal ||
		scaffIn.ScaffoldDecision.LocalVerify != thinkstate.VerifyLevelNone ||
		!strings.Contains(scaffIn.ScaffoldDecision.CustomConfigYAML, "version: 3") {
		t.Errorf("unexpected ScaffoldDecision: %+v (err=%v)", scaffIn, err)
	}

	fbBytes, err := facade.MarshalRequestModelFallback(gate.ModelFallbackRequest{
		SpaceID:       "golang",
		ChatID:        "chat-1",
		Role:          "manager",
		PrimaryModel:  "gemini-4-carbon",
		FallbackModel: "gemini-4-helium",
		Reason:        "503 Service Unavailable",
	})
	if err != nil || !strings.Contains(string(fbBytes), "requestModelFallback") || !strings.Contains(string(fbBytes), "gemini-4-helium") {
		t.Fatalf("MarshalRequestModelFallback failed: %s (err=%v)", string(fbBytes), err)
	}

	fbIn, err := facade.UnmarshalInbound([]byte(`{"modelFallbackDecision":{"action":"MODEL_FALLBACK_ACTION_USE_FALLBACK","scope":"MODEL_FALLBACK_SCOPE_NEXT_HOUR"}}`))
	if err != nil || fbIn.Type != "model_fallback_decision" || fbIn.ModelFallbackDecision == nil {
		t.Fatalf("unexpected ModelFallbackDecision decode: %+v (err=%v)", fbIn, err)
	}
	if fbIn.ModelFallbackDecision.Action != gate.ModelFallbackUseFallback || fbIn.ModelFallbackDecision.Scope != gate.FallbackScopeNextHour {
		t.Errorf("unexpected ModelFallbackDecision fields: %+v", fbIn.ModelFallbackDecision)
	}

	flowRecBytes, err := facade.MarshalRequestFlowRecovery([]flows.WorkPackage{
		{
			ID:           "agent-1",
			Title:        "agent-1",
			Instruction:  "Create sumerian/ur-3/code-of-ur-nammu.md",
			TargetFiles:  []string{"sumerian/ur-3/code-of-ur-nammu.md"},
			Status:       flows.WorkPackageFailed,
			FailureTrace: "429 RESOURCE_EXHAUSTED",
		},
	}, "Automatic flow retry failed. Retry again or cancel?")
	if err != nil {
		t.Fatalf("MarshalRequestFlowRecovery failed: %v", err)
	}
	var strictRecEv pb.WSEvent
	if err := strictProtoUnmarshaler.Unmarshal(flowRecBytes, &strictRecEv); err != nil {
		t.Fatalf("strict unmarshal RequestFlowRecovery failed: %v\npayload: %s", err, string(flowRecBytes))
	}
	if strictRecEv.GetRequestFlowRecovery() == nil ||
		len(strictRecEv.GetRequestFlowRecovery().GetFailedPackages()) != 1 ||
		strictRecEv.GetRequestFlowRecovery().GetFailedPackages()[0].GetFailureTrace() != "429 RESOURCE_EXHAUSTED" {
		t.Errorf("unexpected decoded RequestFlowRecovery: %+v", strictRecEv.GetRequestFlowRecovery())
	}

	recIn, err := facade.UnmarshalInbound([]byte(`{"flowRecoveryDecision":{"action":"RECOVERY_ACTION_RETRY","targetPackageIds":["agent-1"],"guidance":"Budget replenished","agentCount":2}}`))
	if err != nil || recIn.Type != "flow_recovery_decision" || recIn.FlowRecoveryDecision == nil {
		t.Fatalf("unexpected FlowRecoveryDecision decode: %+v (err=%v)", recIn, err)
	}
	if recIn.FlowRecoveryDecision.Action != flows.RecoveryRetry ||
		recIn.FlowRecoveryDecision.Guidance != "Budget replenished" ||
		recIn.FlowRecoveryDecision.AgentCount != 2 ||
		len(recIn.FlowRecoveryDecision.TargetPackageIDs) != 1 ||
		recIn.FlowRecoveryDecision.TargetPackageIDs[0] != "agent-1" {
		t.Errorf("unexpected FlowRecoveryDecision fields: %+v", recIn.FlowRecoveryDecision)
	}

	summaryID := uuid.NewV7()
	pgBytes, err := facade.MarshalRequestPhaseGate(facade.PhaseGateState{
		Request: flows.PhaseGateRequest{
			PhaseIndex:          1,
			TotalPackages:       3,
			CompletedPackages:   1,
			CompletedPackageIDs: []string{"wp-1"},
			NextPackageIDs:      []string{"wp-2"},
			Prompt:              "Phase 1 complete.",
			SummaryNodeID:       summaryID,
		},
		AutoContinueAt:   "2026-11-27T18:25:00Z",
		RemainingSeconds: 300,
		Paused:           false,
	})
	if err != nil {
		t.Fatalf("MarshalRequestPhaseGate failed: %v", err)
	}
	var pgMap map[string]map[string]any
	_ = json.Unmarshal(pgBytes, &pgMap)
	if pgMap["requestPhaseGate"]["summaryNodeId"] != summaryID.String() || pgMap["requestPhaseGate"]["autoContinueAt"] != "2026-11-27T18:25:00Z" {
		t.Errorf("unexpected requestPhaseGate JSON: %+v", pgMap)
	}

	steerIn, err := facade.UnmarshalInbound([]byte(`{"phaseGateDecision":{"action":2,"guidance":"Add helper tests"}}`))
	if err != nil || steerIn.PhaseGateDecision.Action != flows.PhaseGateSteer || steerIn.PhaseGateDecision.Guidance != "Add helper tests" {
		t.Errorf("unexpected PhaseGateDecision: %+v (err=%v)", steerIn, err)
	}

	pauseIn, err := facade.UnmarshalInbound([]byte(`{"pausePhaseGate":{"paused":true}}`))
	if err != nil || !pauseIn.PausePhaseGate.Paused {
		t.Errorf("unexpected PausePhaseGate: %+v (err=%v)", pauseIn, err)
	}

	leafUUID := uuid.NewV7()
	samplePlan := &flows.EpicGraphPlan{
		Goal:             "Decouple model intentions",
		Invariants:       "Keep wire strings in YAML.",
		DefaultFanInMode: flows.FanInTimelineReview,
		PhaseFanInModes: map[int]flows.FanInMode{
			1: flows.FanInBriefReceipt,
		},
		Packages: []flows.WorkPackage{
			{
				ID:          "wp-role-specs",
				Title:       "Role Specs",
				Instruction: "Add ModelSpec",
				TargetFiles: []string{"internal/thinkstate/config.go"},
				AgentCount:  1,
				RequireGate: true,
				Status:      flows.WorkPackagePending,
				LeafNodeID:  leafUUID,
				SubFlowID:   "flow-sub-1",
				FanInMode:   flows.FanInGraphOnly,
			},
		},
	}

	planRevBytes, err := facade.MarshalRequestPlanReview(samplePlan, "Review blueprint")
	if err != nil {
		t.Fatalf("MarshalRequestPlanReview failed: %v", err)
	}
	if !strings.Contains(string(planRevBytes), "requestPlanReview") ||
		!strings.Contains(string(planRevBytes), "flow-sub-1") ||
		!strings.Contains(string(planRevBytes), "FAN_IN_MODE_BRIEF_RECEIPT") {
		t.Errorf("unexpected RequestPlanReview JSON: %s", string(planRevBytes))
	}

	planDecisionJSON := `{
		"planReviewDecision": {
			"approved": true,
			"reason": "Bumped agentCount and set phase 1 to brief_receipt",
			"tunedPlan": {
				"goal": "Decouple model intentions",
				"invariants": "Keep wire strings in YAML.",
				"defaultFanInMode": "FAN_IN_MODE_TIMELINE_REVIEW",
				"phaseFanInModes": { "1": "FAN_IN_MODE_BRIEF_RECEIPT" },
				"packages": [
					{
						"id": "wp-role-specs",
						"title": "Role Specs",
						"instruction": "Add ModelSpec and tests",
						"targetFiles": ["internal/thinkstate/config.go", "internal/thinkstate/config_test.go"],
						"agentCount": 2,
						"requireGate": false,
						"leafNodeId": "` + leafUUID.String() + `",
						"subFlowId": "flow-sub-1",
						"fanInMode": "FAN_IN_MODE_GRAPH_ONLY"
					}
				]
			}
		}
	}`
	planIn, err := facade.UnmarshalInbound([]byte(planDecisionJSON))
	if err != nil || planIn.Type != "plan_review_decision" || planIn.PlanReviewDecision == nil {
		t.Fatalf("unexpected PlanReviewDecision inbound: %+v (err=%v)", planIn, err)
	}
	tuned := planIn.PlanReviewDecision.TunedPlan
	if tuned == nil ||
		len(tuned.Packages) != 1 ||
		tuned.Packages[0].AgentCount != 2 ||
		tuned.Packages[0].SubFlowID != "flow-sub-1" ||
		tuned.Packages[0].FanInMode != flows.FanInGraphOnly ||
		tuned.DefaultFanInMode != flows.FanInTimelineReview ||
		tuned.PhaseFanInModes[1] != flows.FanInBriefReceipt {
		t.Errorf("unexpected decoded TunedPlan: %+v", tuned)
	}
}

func TestApproveContext_RetainedDigestIndicesPreservesNilVsSelected(t *testing.T) {
	untouched, err := facade.UnmarshalInbound([]byte(`{"approveContext":{"approved":true}}`))
	if err != nil || untouched.ApproveContext == nil {
		t.Fatalf("UnmarshalInbound failed: %v", err)
	}
	if untouched.ApproveContext.RetainedDigestIndices != nil {
		t.Errorf("expected nil RetainedDigestIndices when omitted, got %v", untouched.ApproveContext.RetainedDigestIndices)
	}

	pruned, err := facade.UnmarshalInbound([]byte(`{"approveContext":{"approved":true,"retainedDigestIndices":[0,2]}}`))
	if err != nil || pruned.ApproveContext == nil {
		t.Fatalf("UnmarshalInbound failed: %v", err)
	}
	if len(pruned.ApproveContext.RetainedDigestIndices) != 2 || pruned.ApproveContext.RetainedDigestIndices[1] != 2 {
		t.Errorf("expected RetainedDigestIndices [0, 2], got %v", pruned.ApproveContext.RetainedDigestIndices)
	}
}