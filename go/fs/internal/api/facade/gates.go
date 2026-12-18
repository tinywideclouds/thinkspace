package facade

import (
	"strings"

	"uuid"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
)

func MapEpicPlanToProto(plan *flows.EpicGraphPlan) *pb.EpicGraphPlan {
	if plan == nil {
		return nil
	}
	pkgs := make([]*pb.WorkPackage, 0, len(plan.Packages))
	for _, wp := range plan.Packages {
		leafID := ""
		if wp.LeafNodeID != uuid.Nil() {
			leafID = wp.LeafNodeID.String()
		}
		agentCount := wp.AgentCount
		if agentCount < 1 {
			agentCount = 1
		}
		pkgs = append(pkgs, &pb.WorkPackage{
			Id:               wp.ID,
			Title:            wp.Title,
			Instruction:      wp.Instruction,
			DependsOn:        append([]string(nil), wp.DependsOn...),
			TargetFiles:      append([]string(nil), wp.TargetFiles...),
			AgentCount:       int32(agentCount),
			RequireGate:      wp.RequireGate,
			RiskReason:       wp.RiskReason,
			Status:           mapWorkPackageStatusToProto(wp.Status),
			CandidateId:      wp.CandidateID,
			LeafNodeId:       leafID,
			FailureTrace:     wp.FailureTrace,
			RecoveryGuidance: wp.RecoveryGuidance,
			Attempt:          int32(wp.Attempt),
			SubFlowId:        wp.SubFlowID,
			FanInMode:        mapFanInModeToProto(wp.FanInMode),
		})
	}

	var phaseModes map[int32]pb.FanInMode
	if len(plan.PhaseFanInModes) > 0 {
		phaseModes = make(map[int32]pb.FanInMode, len(plan.PhaseFanInModes))
		for k, v := range plan.PhaseFanInModes {
			if mapped := mapFanInModeToProto(v); k >= 0 && mapped != pb.FanInMode_FAN_IN_MODE_UNSPECIFIED {
				phaseModes[int32(k)] = mapped
			}
		}
	}

	return &pb.EpicGraphPlan{
		Goal:             plan.Goal,
		Invariants:       plan.Invariants,
		Packages:         pkgs,
		DefaultFanInMode: mapFanInModeToProto(plan.DefaultFanInMode),
		PhaseFanInModes:  phaseModes,
	}
}

func MapEpicPlanFromProto(pbPlan *pb.EpicGraphPlan) *flows.EpicGraphPlan {
	if pbPlan == nil {
		return nil
	}
	pkgs := make([]flows.WorkPackage, 0, len(pbPlan.Packages))
	for _, p := range pbPlan.Packages {
		var leafID uuid.UUID
		if p.LeafNodeId != "" {
			if parsed, err := uuid.Parse(p.LeafNodeId); err == nil {
				leafID = parsed
			}
		}
		agentCount := int(p.AgentCount)
		if agentCount < 1 {
			agentCount = 1
		}
		pkgs = append(pkgs, flows.WorkPackage{
			ID:               p.Id,
			Title:            p.Title,
			Instruction:      p.Instruction,
			DependsOn:        append([]string(nil), p.DependsOn...),
			TargetFiles:      append([]string(nil), p.TargetFiles...),
			AgentCount:       agentCount,
			RequireGate:      p.RequireGate,
			RiskReason:       p.RiskReason,
			Status:           mapWorkPackageStatusFromProto(p.Status),
			CandidateID:      p.CandidateId,
			LeafNodeID:       leafID,
			FailureTrace:     p.FailureTrace,
			RecoveryGuidance: p.RecoveryGuidance,
			Attempt:          int(p.Attempt),
			SubFlowID:        p.SubFlowId,
			FanInMode:        mapFanInModeFromProto(p.FanInMode),
		})
	}

	var phaseModes map[int]flows.FanInMode
	if len(pbPlan.PhaseFanInModes) > 0 {
		phaseModes = make(map[int]flows.FanInMode, len(pbPlan.PhaseFanInModes))
		for k, v := range pbPlan.PhaseFanInModes {
			if norm := mapFanInModeFromProto(v); k >= 0 && norm != flows.FanInUnspecified {
				phaseModes[int(k)] = norm
			}
		}
	}

	return &flows.EpicGraphPlan{
		Goal:             pbPlan.Goal,
		Invariants:       pbPlan.Invariants,
		Packages:         pkgs,
		DefaultFanInMode: mapFanInModeFromProto(pbPlan.DefaultFanInMode),
		PhaseFanInModes:  phaseModes,
	}
}

func MarshalRequestPlanReview(plan *flows.EpicGraphPlan, prompt string) ([]byte, error) {
	event := &pb.WSEvent{
		Payload: &pb.WSEvent_RequestPlanReview{
			RequestPlanReview: &pb.RequestPlanReview{
				Plan:   MapEpicPlanToProto(plan),
				Prompt: prompt,
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

func unmarshalPlanReviewDecision(p *pb.PlanReviewDecision) *InboundEvent {
	return &InboundEvent{
		Type: "plan_review_decision",
		PlanReviewDecision: &PlanReviewDecision{
			Approved:  p.Approved,
			TunedPlan: MapEpicPlanFromProto(p.TunedPlan),
			Reason:    p.Reason,
		},
	}
}

func MarshalRequestModelFallback(req gate.ModelFallbackRequest) ([]byte, error) {
	event := &pb.WSEvent{
		Payload: &pb.WSEvent_RequestModelFallback{
			RequestModelFallback: &pb.RequestModelFallback{
				SpaceId:       req.SpaceID,
				ChatId:        req.ChatID,
				Role:          req.Role,
				PrimaryModel:  req.PrimaryModel,
				FallbackModel: req.FallbackModel,
				Reason:        req.Reason,
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

func unmarshalModelFallbackDecision(p *pb.ModelFallbackDecision) *InboundEvent {
	return &InboundEvent{
		Type: "model_fallback_decision",
		ModelFallbackDecision: &ModelFallbackDecision{
			Action: mapModelFallbackActionFromProto(p.Action),
			Scope:  mapModelFallbackScopeFromProto(p.Scope),
		},
	}
}

func MarshalRequestStrategy(flags ...bool) ([]byte, error) {
	allowChallenge := len(flags) > 0 && flags[0]
	allowMerge := len(flags) > 1 && flags[1]
	event := &pb.WSEvent{
		Payload: &pb.WSEvent_RequestStrategy{
			RequestStrategy: &pb.RequestStrategy{
				Active:       true,
				CanChallenge: allowChallenge,
				CanMerge:     allowMerge,
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

func MarshalRequestReview(prompt string, options []CandidateReviewOption) ([]byte, error) {
	var firstBranch string
	if len(options) > 0 {
		firstBranch = options[0].BranchRef
	}

	pbCandidates := make([]*pb.CandidateReviewOption, 0, len(options))
	for _, opt := range options {
		pbCandidates = append(pbCandidates, &pb.CandidateReviewOption{
			CandidateId:       opt.CandidateID,
			BranchRef:         opt.BranchRef,
			AgentId:           opt.AgentID,
			Passed:            opt.Passed,
			IsSynthesis:       opt.IsSynthesis,
			VerificationTrace: opt.VerificationTrace,
			Files:             mapFileChangeSummaries(opt.Files),
		})
	}

	event := &pb.WSEvent{
		Payload: &pb.WSEvent_RequestReview{
			RequestReview: &pb.RequestReview{
				Branch:     firstBranch,
				Prompt:     prompt,
				Candidates: pbCandidates,
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

func MarshalRequestScaffold(req tools.ScaffoldApprovalRequest) ([]byte, error) {
	event := &pb.WSEvent{
		Payload: &pb.WSEvent_RequestScaffold{
			RequestScaffold: &pb.RequestScaffold{
				SourceRoot:                 req.SourceRoot,
				TargetThinkState:           req.TargetThinkState,
				Reasoning:                  req.Reasoning,
				Runtime:                    mapRuntimeKindToProto(req.Runtime),
				Image:                      req.Image,
				ScaffoldDirectories:        append([]string(nil), req.ScaffoldDirectories...),
				ConfigTargetPath:           req.ConfigTargetPath,
				ConfigExistsOnDisk:         req.ConfigExistsOnDisk,
				SupportsLocalSafeMode:      req.SupportsLocalSafeMode,
				DefaultLocalSafeMode:       req.DefaultLocalSafeMode,
				VerifyCommands:             append([]string(nil), req.VerifyCommands...),
				SkippedInLocalSafeCommands: append([]string(nil), req.SkippedInLocalSafeCmds...),
				DefaultConfigYaml:          req.DefaultConfigYAML,
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

func MarshalRequestPhaseGate(state PhaseGateState) ([]byte, error) {
	summaryNodeID := ""
	if state.Request.SummaryNodeID != uuid.Nil() {
		summaryNodeID = state.Request.SummaryNodeID.String()
	}

	event := &pb.WSEvent{
		Payload: &pb.WSEvent_RequestPhaseGate{
			RequestPhaseGate: &pb.RequestPhaseGate{
				PhaseIndex:          int32(state.Request.PhaseIndex),
				TotalPackages:       int32(state.Request.TotalPackages),
				CompletedPackages:   int32(state.Request.CompletedPackages),
				CompletedPackageIds: state.Request.CompletedPackageIDs,
				NextPackageIds:      state.Request.NextPackageIDs,
				Prompt:              state.Request.Prompt,
				SummaryNodeId:       summaryNodeID,
				AutoContinueAt:      state.AutoContinueAt,
				RemainingSeconds:    int32(state.RemainingSeconds),
				Paused:              state.Paused,
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

func marshalContextStage(stage gate.ContextStage) pb.ContextStage {
	switch stage {
	case gate.ContextStageManager:
		return pb.ContextStage_CONTEXT_STAGE_MANAGER
	case gate.ContextStageWorker:
		return pb.ContextStage_CONTEXT_STAGE_WORKER
	default:
		return pb.ContextStage_CONTEXT_STAGE_UNSPECIFIED
	}
}

func MarshalPreviewContext(ctxData gate.TurnContext) ([]byte, error) {
	var fileContexts []*pb.FileContextMetaData
	for _, fc := range ctxData.FileContexts {
		fileContexts = append(fileContexts, &pb.FileContextMetaData{
			Path:       fc.Path,
			Level:      mapFileContextLevelToProto(fc.Level),
			TokenCount: int32(fc.TokenCount),
		})
	}

	pbFocus := &pb.AttentionFocus{
		PrimaryFocus:   ctxData.Focus.PrimaryFocus,
		RelatedContext: ctxData.Focus.RelatedContext,
		DormantLenses:  ctxData.Focus.DormantLenses,
	}

	event := &pb.WSEvent{
		Payload: &pb.WSEvent_PreviewContext{
			PreviewContext: &pb.PreviewContext{
				SpaceId:             ctxData.SpaceID,
				ChatId:              ctxData.ChatID,
				PreviewId:           ctxData.PreviewID,
				Stage:               marshalContextStage(ctxData.Stage),
				ManagerSystemPrompt: ctxData.ManagerSystemPrompt,
				LongTermMemory:      ctxData.LongTermMemory,
				RecentHistory:       ctxData.RecentHistory,
				FileContexts:        fileContexts,
				Focus:               pbFocus,
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

func unmarshalSelectStrategy(p *pb.SelectStrategy) *InboundEvent {
	var strategy flows.FlowStrategy
	switch p.StrategyId {
	case pb.DelegationStrategy_DELEGATION_STRATEGY_SKIP:
		strategy = flows.StrategySkip
	case pb.DelegationStrategy_DELEGATION_STRATEGY_MANUAL:
		strategy = flows.StrategyManual
	case pb.DelegationStrategy_DELEGATION_STRATEGY_REVIEW:
		strategy = flows.StrategyReview
	case pb.DelegationStrategy_DELEGATION_STRATEGY_REFINE:
		strategy = flows.StrategyRefine
	case pb.DelegationStrategy_DELEGATION_STRATEGY_CHALLENGE:
		strategy = flows.StrategyChallenge
	case pb.DelegationStrategy_DELEGATION_STRATEGY_MERGE:
		strategy = flows.StrategyMerge
	default:
		strategy = flows.StrategyManual
	}
	return &InboundEvent{
		Type: "select_strategy",
		SelectStrategy: &SelectStrategy{
			StrategyID:         strategy,
			AutoAccept:         p.AutoAccept,
			ChallengeRetention: mapChallengeRetentionFromProto(p.ChallengeRetention),
		},
	}
}

func unmarshalReviewDecision(p *pb.ReviewDecision) *InboundEvent {
	seen := make(map[string]bool)
	var branches []string
	for _, b := range p.SelectedBranches {
		trimmed := strings.TrimSpace(b)
		if trimmed != "" && !seen[trimmed] {
			seen[trimmed] = true
			branches = append(branches, trimmed)
		}
	}
	primary := strings.TrimSpace(p.Branch)
	if primary == "" && len(branches) > 0 {
		primary = branches[0]
	} else if primary != "" && len(branches) == 0 {
		branches = []string{primary}
	}

	return &InboundEvent{
		Type: "review_decision",
		ReviewDecision: &ReviewDecision{
			Branch:           primary,
			SelectedBranches: branches,
			Accepted:         p.Accepted,
			Reason:           p.Reason,
		},
	}
}

func unmarshalApproveContext(p *pb.ApproveContext) *InboundEvent {
	indices := make([]int, 0, len(p.RetainedHistoryIndices))
	for _, idx := range p.RetainedHistoryIndices {
		indices = append(indices, int(idx))
	}
	var branchInstructions map[string]string
	if len(p.BranchInstructions) > 0 {
		branchInstructions = make(map[string]string, len(p.BranchInstructions))
		for k, v := range p.BranchInstructions {
			branchInstructions[k] = v
		}
	}
	return &InboundEvent{
		Type: "approve_context",
		ApproveContext: &ApproveContext{
			Approved:               p.Approved,
			RetainedFilePaths:      p.RetainedFilePaths,
			RetainedHistoryIndices: indices,
			BranchInstructions:     branchInstructions,
		},
	}
}

func unmarshalScaffoldDecision(p *pb.ScaffoldDecision) *InboundEvent {
	return &InboundEvent{
		Type: "scaffold_decision",
		ScaffoldDecision: &ScaffoldDecision{
			Approved:         p.Approved,
			SelectedRuntime:  mapRuntimeKindFromProto(p.SelectedRuntime),
			LocalSafeMode:    p.LocalSafeMode,
			CustomConfigYAML: p.CustomConfigYaml,
		},
	}
}

func mapInboundPhaseGateAction(protoAction pb.PhaseGateAction) flows.PhaseGateAction {
	switch protoAction {
	case pb.PhaseGateAction_PHASE_GATE_ACTION_STEER:
		return flows.PhaseGateSteer
	case pb.PhaseGateAction_PHASE_GATE_ACTION_STOP:
		return flows.PhaseGateStop
	default:
		return flows.PhaseGateContinue
	}
}

func unmarshalPhaseGateDecision(p *pb.PhaseGateDecision) *InboundEvent {
	return &InboundEvent{
		Type: "phase_gate_decision",
		PhaseGateDecision: &PhaseGateDecision{
			Action:   mapInboundPhaseGateAction(p.Action),
			Guidance: p.Guidance,
		},
	}
}

func unmarshalPausePhaseGate(p *pb.PausePhaseGate) *InboundEvent {
	return &InboundEvent{
		Type: "pause_phase_gate",
		PausePhaseGate: &PausePhaseGate{
			Paused: p.Paused,
		},
	}
}

func MarshalRequestFlowRecovery(failedPackages []flows.WorkPackage, prompt string) ([]byte, error) {
	var pbPkgs []*pb.WorkPackage
	if len(failedPackages) > 0 {
		mapped := MapEpicPlanToProto(&flows.EpicGraphPlan{Packages: failedPackages})
		if mapped != nil {
			pbPkgs = mapped.Packages
		}
	}
	event := &pb.WSEvent{
		Payload: &pb.WSEvent_RequestFlowRecovery{
			RequestFlowRecovery: &pb.RequestFlowRecovery{
				Prompt:         prompt,
				FailedPackages: pbPkgs,
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

func unmarshalFlowRecoveryDecision(p *pb.FlowRecoveryDecision) *InboundEvent {
	var targetIDs []string
	for _, id := range p.TargetPackageIds {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			targetIDs = append(targetIDs, trimmed)
		}
	}
	return &InboundEvent{
		Type: "flow_recovery_decision",
		FlowRecoveryDecision: &FlowRecoveryDecision{
			Action:           mapRecoveryActionFromProto(p.Action),
			TargetPackageIDs: targetIDs,
			Guidance:         strings.TrimSpace(p.Guidance),
			AgentCount:       int(p.AgentCount),
		},
	}
}
