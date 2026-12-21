package api

import (
	"context"
	"log/slog"
	"strings"
	"sync"

	"github.com/coder/websocket"

	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

type strategySelection struct {
	strategy           flows.FlowStrategy
	autoAccept         bool
	challengeRetention string
}

// ConnectionManager maintains the long-lived WebSocket connection and serializes outbound writes.
type ConnectionManager struct {
	ctx          context.Context
	conn         *websocket.Conn
	writeMu      sync.Mutex
	logger       *slog.Logger
	strategyChan chan strategySelection
	reviewChan   chan gate.CandidateReviewSelection
	approveChan  chan gate.ContextApprovalDecision
	scaffoldChan chan tools.ScaffoldApprovalDecision
}

func NewConnectionManager(ctx context.Context, conn *websocket.Conn, logger *slog.Logger) *ConnectionManager {
	if logger == nil {
		logger = slog.Default()
	}
	return &ConnectionManager{
		ctx:          ctx,
		conn:         conn,
		logger:       logger,
		strategyChan: make(chan strategySelection, 1),
		reviewChan:   make(chan gate.CandidateReviewSelection, 1),
		approveChan:  make(chan gate.ContextApprovalDecision, 1),
		scaffoldChan: make(chan tools.ScaffoldApprovalDecision, 1),
	}
}

func (cm *ConnectionManager) SendBytes(data []byte) {
	if cm == nil || cm.conn == nil || cm.ctx.Err() != nil {
		return
	}
	cm.writeMu.Lock()
	defer cm.writeMu.Unlock()
	if err := cm.conn.Write(cm.ctx, websocket.MessageText, data); err != nil {
		cm.logger.WarnContext(cm.ctx, "failed writing bytes to websocket connection", "error", err)
	}
}

func (cm *ConnectionManager) ConfirmTransition(targetThinkState string, reasoning string) bool {
	return cm.ConfirmScaffold(tools.ScaffoldApprovalRequest{
		Reasoning: reasoning,
		Spec: thinkspace.ScaffoldSpec{
			ThinkState: targetThinkState,
		},
	})
}

func (cm *ConnectionManager) ConfirmScaffold(req tools.ScaffoldApprovalRequest) bool {
	return cm.ConfirmScaffoldWithDecision(req).Approved
}

func (cm *ConnectionManager) ConfirmScaffoldWithDecision(req tools.ScaffoldApprovalRequest) tools.ScaffoldApprovalDecision {
	data, err := facade.MarshalRequestScaffold(req)
	if err != nil {
		cm.logger.ErrorContext(cm.ctx, "failed marshaling request scaffold", "error", err)
		return tools.ScaffoldApprovalDecision{Approved: false}
	}
	select {
	case <-cm.scaffoldChan:
	default:
	}
	cm.SendBytes(data)

	select {
	case decision := <-cm.scaffoldChan:
		if decision.Approved {
			if decision.SelectedRuntime == thinkstate.RuntimeUnspecified {
				decision.SelectedRuntime = req.Spec.RecommendedRuntime
			}
			if decision.LocalVerify == thinkstate.VerifyLevelUnspecified {
				decision.LocalVerify = req.Spec.RecommendedLocalVerify
			}
		}
		return decision
	case <-cm.ctx.Done():
		return tools.ScaffoldApprovalDecision{Approved: false}
	}
}

func (cm *ConnectionManager) ReviewContext(ctxData gate.TurnContext) gate.ContextApprovalDecision {
	data, err := facade.MarshalPreviewContext(ctxData)
	if err != nil {
		cm.logger.ErrorContext(cm.ctx, "failed marshaling preview context for review", "error", err)
		return gate.ContextApprovalDecision{Approved: false}
	}
	select {
	case <-cm.approveChan:
	default:
	}
	cm.SendBytes(data)

	select {
	case decision := <-cm.approveChan:
		return decision
	case <-cm.ctx.Done():
		return gate.ContextApprovalDecision{Approved: false}
	}
}

func (cm *ConnectionManager) ChooseNextStep() (flows.FlowStrategy, bool) {
	strategy, autoAccept, _ := cm.ChooseNextStepWithCapabilities(false, false)
	return strategy, autoAccept
}

func (cm *ConnectionManager) ChooseNextStepWithOptions(canChallenge bool) (flows.FlowStrategy, bool, string) {
	return cm.ChooseNextStepWithCapabilities(canChallenge, false)
}

func (cm *ConnectionManager) ChooseNextStepWithCapabilities(canChallenge bool, canMerge bool) (flows.FlowStrategy, bool, string) {
	data, err := facade.MarshalRequestStrategy(canChallenge, canMerge)
	if err != nil {
		cm.logger.ErrorContext(cm.ctx, "failed marshaling request strategy", "error", err)
		return flows.StrategySkip, false, ""
	}
	select {
	case <-cm.strategyChan:
	default:
	}
	cm.SendBytes(data)

	select {
	case sel := <-cm.strategyChan:
		return sel.strategy, sel.autoAccept, sel.challengeRetention
	case <-cm.ctx.Done():
		return flows.StrategySkip, false, ""
	}
}

func (cm *ConnectionManager) ReviewCandidateRoster(prompt string, options []gate.CandidateReviewOption) gate.CandidateReviewSelection {
	apiOpts := make([]facade.CandidateReviewOption, 0, len(options))
	for _, o := range options {
		apiOpts = append(apiOpts, facade.CandidateReviewOption{
			CandidateID:       o.CandidateID,
			BranchRef:         o.BranchRef,
			AgentID:           o.AgentID,
			Passed:            o.Passed,
			IsSynthesis:       o.IsSynthesis,
			VerificationTrace: o.VerificationTrace,
			Files:             o.Files,
		})
	}
	data, err := facade.MarshalRequestReview(prompt, apiOpts)
	if err != nil {
		cm.logger.ErrorContext(cm.ctx, "failed marshaling request review roster", "error", err)
		return gate.CandidateReviewSelection{Accepted: false, Reason: "Failed to marshal review request"}
	}
	select {
	case <-cm.reviewChan:
	default:
	}
	cm.SendBytes(data)

	select {
	case sel := <-cm.reviewChan:
		return sel
	case <-cm.ctx.Done():
		return gate.CandidateReviewSelection{Accepted: false, Reason: "Client disconnected during review"}
	}
}

func (cm *ConnectionManager) PushStrategy(strategy flows.FlowStrategy, autoAccept bool, challengeRetention ...string) {
	ret := ""
	if len(challengeRetention) > 0 {
		ret = challengeRetention[0]
	}
	select {
	case cm.strategyChan <- strategySelection{strategy: strategy, autoAccept: autoAccept, challengeRetention: ret}:
	case <-cm.ctx.Done():
	default:
		cm.logger.WarnContext(cm.ctx, "dropped unsolicited strategy selection")
	}
}

func (cm *ConnectionManager) PushReviewDecision(selectedBranch string, accepted bool, reason string, selectedBranches ...string) {
	branches := make([]string, 0, len(selectedBranches))
	for _, b := range selectedBranches {
		if trimmed := strings.TrimSpace(b); trimmed != "" {
			branches = append(branches, trimmed)
		}
	}
	if len(branches) == 0 && strings.TrimSpace(selectedBranch) != "" {
		branches = []string{strings.TrimSpace(selectedBranch)}
	}
	if strings.TrimSpace(selectedBranch) == "" && len(branches) > 0 {
		selectedBranch = branches[0]
	}

	select {
	case cm.reviewChan <- gate.CandidateReviewSelection{
		SelectedBranch:   selectedBranch,
		SelectedBranches: branches,
		Accepted:         accepted,
		Reason:           reason,
	}:
	case <-cm.ctx.Done():
	default:
		cm.logger.WarnContext(cm.ctx, "dropped unsolicited review decision")
	}
}

func (cm *ConnectionManager) PushContextApproval(decision gate.ContextApprovalDecision) {
	select {
	case cm.approveChan <- decision:
	case <-cm.ctx.Done():
	default:
		cm.logger.WarnContext(cm.ctx, "dropped unsolicited context approval")
	}
}

func (cm *ConnectionManager) PushScaffoldDecision(approved bool) {
	cm.PushScaffoldDecisionResult(tools.ScaffoldApprovalDecision{Approved: approved})
}

func (cm *ConnectionManager) PushScaffoldDecisionResult(decision tools.ScaffoldApprovalDecision) {
	select {
	case cm.scaffoldChan <- decision:
	case <-cm.ctx.Done():
	default:
		cm.logger.WarnContext(cm.ctx, "dropped unsolicited scaffold decision")
	}
}