package api

import (
	"context"
	"log/slog"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

type activePhaseLease struct {
	req       flows.PhaseGateRequest
	deadline  time.Time
	remaining time.Duration
	paused    bool
	timer     *time.Timer
	expiredCh chan struct{}
}

// ChatBroker implements gate.EventSink, gate.Gatekeeper, tools.DetailedProvisioningGate,
// gate.StrategyCapabilitiesGatekeeper, gate.ModelFallbackGatekeeper, gate.PhaseGatekeeper,
// gate.NodeRecoveryGatekeeper, and gate.PlanReviewGatekeeper for a chat session.
type ChatBroker struct {
	ctx               context.Context
	logger            *slog.Logger
	mu                sync.Mutex
	spaceID           string
	chatID            string
	activeConn        *ConnectionManager
	pendingPrompt     []byte
	activeTurn        bool
	turnDoneCh        chan struct{}
	turnCtx           context.Context
	turnCancel        context.CancelFunc
	asideTurns        map[string]context.CancelFunc
	tagWarmTurns      int
	phaseLease        *activePhaseLease
	strategyChan      chan strategySelection
	reviewChan        chan gate.CandidateReviewSelection
	approveChan       chan gate.ContextApprovalDecision
	scaffoldChan      chan tools.ScaffoldApprovalDecision
	phaseGateChan     chan flows.PhaseGateDecision
	planReviewChan    chan facade.PlanReviewDecision
	modelFallbackChan chan gate.ModelFallbackDecision
	flowRecoveryChan  chan flows.NodeRecoveryDecision
}

func NewChatBroker(ctx context.Context, logger *slog.Logger) *ChatBroker {
	if ctx == nil {
		ctx = context.Background()
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &ChatBroker{
		ctx:               ctx,
		logger:            logger,
		asideTurns:        make(map[string]context.CancelFunc),
		strategyChan:      make(chan strategySelection, 1),
		reviewChan:        make(chan gate.CandidateReviewSelection, 1),
		approveChan:       make(chan gate.ContextApprovalDecision, 1),
		scaffoldChan:      make(chan tools.ScaffoldApprovalDecision, 1),
		phaseGateChan:     make(chan flows.PhaseGateDecision, 1),
		planReviewChan:    make(chan facade.PlanReviewDecision, 1),
		modelFallbackChan: make(chan gate.ModelFallbackDecision, 1),
		flowRecoveryChan:  make(chan flows.NodeRecoveryDecision, 1),
	}
}

func (b *ChatBroker) SetCoordinate(spaceID, chatID string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.spaceID = strings.TrimSpace(spaceID)
	b.chatID = strings.TrimSpace(chatID)
	b.mu.Unlock()
}

func (b *ChatBroker) SetTagWarmTurns(turns int) {
	if b == nil {
		return
	}
	if turns < 0 {
		turns = 0
	}
	b.mu.Lock()
	changed := b.tagWarmTurns != turns
	b.tagWarmTurns = turns
	var rtState facade.ChatRuntimeState
	var cm *ConnectionManager
	if changed && !b.activeTurn {
		rtState, cm = b.runtimeStateLocked()
	}
	b.mu.Unlock()

	if changed && cm != nil {
		b.sendRuntimeState(rtState, cm)
	}
}

func (b *ChatBroker) runtimeStateLocked() (facade.ChatRuntimeState, *ConnectionManager) {
	branches := make([]string, 0, len(b.asideTurns))
	for br := range b.asideTurns {
		if br != "" {
			branches = append(branches, br)
		}
	}
	sort.Strings(branches)
	awaitingGate := b.activeTurn && (len(b.pendingPrompt) > 0 || b.phaseLease != nil)
	return facade.ChatRuntimeState{
		SpaceID:               b.spaceID,
		ChatID:                b.chatID,
		MainTurnActive:        b.activeTurn,
		MainAwaitingHumanGate: awaitingGate,
		ActiveAsideBranches:   branches,
		TagWarmTurns:          b.tagWarmTurns,
	}, b.activeConn
}

func (b *ChatBroker) HasPendingPrompt() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.pendingPrompt) > 0 || b.phaseLease != nil
}

func (b *ChatBroker) EmitRuntimeState() {
	if b == nil {
		return
	}
	b.mu.Lock()
	rtState, cm := b.runtimeStateLocked()
	b.mu.Unlock()
	b.sendRuntimeState(rtState, cm)
}

func (b *ChatBroker) SnapshotRuntimeState() facade.ChatRuntimeState {
	if b == nil {
		return facade.ChatRuntimeState{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	st, _ := b.runtimeStateLocked()
	return st
}

func (b *ChatBroker) sendRuntimeState(st facade.ChatRuntimeState, cm *ConnectionManager) {
	if cm == nil || st.SpaceID == "" || st.ChatID == "" {
		return
	}
	data, err := facade.MarshalChatRuntimeState(st)
	if err != nil {
		if b.logger != nil {
			b.logger.ErrorContext(b.ctx, "failed marshaling chat runtime state", "error", err)
		}
		return
	}
	cm.SendBytes(data)
}

func snapshotPhaseGateStateLocked(lease *activePhaseLease, now time.Time) facade.PhaseGateState {
	if lease == nil {
		return facade.PhaseGateState{}
	}
	if lease.paused {
		remSec := int(math.Ceil(lease.remaining.Seconds()))
		if remSec < 0 {
			remSec = 0
		}
		return facade.PhaseGateState{
			Request:          lease.req,
			AutoContinueAt:   "",
			RemainingSeconds: remSec,
			Paused:           true,
		}
	}
	if !lease.deadline.IsZero() {
		rem := time.Until(lease.deadline)
		if !now.IsZero() {
			rem = lease.deadline.Sub(now)
		}
		remSec := int(math.Ceil(rem.Seconds()))
		if remSec < 0 {
			remSec = 0
		}
		return facade.PhaseGateState{
			Request:          lease.req,
			AutoContinueAt:   lease.deadline.UTC().Format(time.RFC3339),
			RemainingSeconds: remSec,
			Paused:           false,
		}
	}
	return facade.PhaseGateState{
		Request:          lease.req,
		AutoContinueAt:   "",
		RemainingSeconds: 0,
		Paused:           false,
	}
}

func mergeTunedPlanPreservingServerFields(original, tuned *flows.EpicGraphPlan, logger *slog.Logger) *flows.EpicGraphPlan {
	if tuned == nil {
		return original
	}
	candidate := tuned.Clone()
	if original != nil {
		origByID := make(map[string]flows.WorkPackage, len(original.Packages))
		for _, wp := range original.Packages {
			origByID[wp.ID] = wp
		}
		for i := range candidate.Packages {
			if orig, ok := origByID[candidate.Packages[i].ID]; ok {
				if strings.TrimSpace(candidate.Packages[i].ThinkState) == "" {
					candidate.Packages[i].ThinkState = orig.ThinkState
				}
			}
		}
	}
	if err := candidate.ValidateAndNormalize(); err != nil {
		if logger != nil {
			logger.Warn("rejected invalid tuned EpicGraphPlan from client; falling back to original blueprint", "error", err)
		}
		return original
	}
	return candidate
}

func (b *ChatBroker) Attach(cm *ConnectionManager) {
	if b == nil || cm == nil {
		return
	}
	b.mu.Lock()
	b.activeConn = cm
	if b.phaseLease != nil {
		state := snapshotPhaseGateStateLocked(b.phaseLease, time.Now())
		if data, err := facade.MarshalRequestPhaseGate(state); err == nil {
			b.pendingPrompt = data
		}
	}
	pending := b.pendingPrompt
	rtState, _ := b.runtimeStateLocked()
	b.mu.Unlock()

	b.sendRuntimeState(rtState, cm)
	if len(pending) > 0 {
		cm.SendBytes(pending)
	}
}

func (b *ChatBroker) Detach(cm *ConnectionManager) {
	if b == nil || cm == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.activeConn == cm {
		b.activeConn = nil
	}
}

func (b *ChatBroker) HasActiveConn() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.activeConn != nil
}

func (b *ChatBroker) IsTurnActive() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.activeTurn
}

func (b *ChatBroker) TryStartTurn() bool {
	_, ok := b.TryStartTurnContext()
	return ok
}

func (b *ChatBroker) TryStartTurnContext() (context.Context, bool) {
	b.mu.Lock()
	if b.activeTurn {
		b.mu.Unlock()
		return nil, false
	}
	tCtx, cancel := context.WithCancel(b.ctx)
	b.activeTurn = true
	b.turnDoneCh = make(chan struct{})
	b.turnCtx = tCtx
	b.turnCancel = cancel
	rtState, cm := b.runtimeStateLocked()
	b.mu.Unlock()

	b.sendRuntimeState(rtState, cm)
	return tCtx, true
}

func (b *ChatBroker) CancelActiveTurn() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	wasActive := b.activeTurn
	cancel := b.turnCancel
	b.pendingPrompt = nil
	if b.phaseLease != nil && b.phaseLease.timer != nil {
		b.phaseLease.timer.Stop()
	}
	rtState, cm := b.runtimeStateLocked()
	b.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if wasActive {
		b.sendRuntimeState(rtState, cm)
	}
	return wasActive
}

func (b *ChatBroker) CancelPendingGateAndWait(timeout time.Duration) bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	isParkedAtGate := b.activeTurn && (len(b.pendingPrompt) > 0 || b.phaseLease != nil)
	doneCh := b.turnDoneCh
	cancel := b.turnCancel
	if isParkedAtGate {
		b.pendingPrompt = nil
		if b.phaseLease != nil && b.phaseLease.timer != nil {
			b.phaseLease.timer.Stop()
		}
	}
	b.mu.Unlock()

	if !isParkedAtGate {
		return false
	}
	if cancel != nil {
		cancel()
	}
	if doneCh == nil {
		return true
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-doneCh:
		return true
	case <-timer.C:
		return false
	}
}

func (b *ChatBroker) FinishTurn() {
	b.mu.Lock()
	wasActive := b.activeTurn
	cancel := b.turnCancel
	doneCh := b.turnDoneCh
	b.activeTurn = false
	b.turnDoneCh = nil
	b.turnCtx = nil
	b.turnCancel = nil
	b.pendingPrompt = nil
	if b.phaseLease != nil && b.phaseLease.timer != nil {
		b.phaseLease.timer.Stop()
	}
	b.phaseLease = nil
	rtState, cm := b.runtimeStateLocked()
	b.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if doneCh != nil {
		close(doneCh)
	}
	if wasActive {
		b.sendRuntimeState(rtState, cm)
	}
}

func (b *ChatBroker) IsAsideTurnActive(asideBranch string) bool {
	if b == nil {
		return false
	}
	branch := strings.TrimSpace(asideBranch)
	if branch == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	_, active := b.asideTurns[branch]
	return active
}

func (b *ChatBroker) TryStartAsideTurnContext(asideBranch string) (context.Context, bool) {
	if b == nil {
		return nil, false
	}
	branch := strings.TrimSpace(asideBranch)
	if branch == "" {
		return nil, false
	}
	b.mu.Lock()
	if b.asideTurns == nil {
		b.asideTurns = make(map[string]context.CancelFunc)
	}
	if _, exists := b.asideTurns[branch]; exists {
		b.mu.Unlock()
		return nil, false
	}
	aCtx, cancel := context.WithCancel(b.ctx)
	b.asideTurns[branch] = cancel
	rtState, cm := b.runtimeStateLocked()
	b.mu.Unlock()

	b.sendRuntimeState(rtState, cm)
	return aCtx, true
}

func (b *ChatBroker) CancelAsideTurn(asideBranch string) bool {
	if b == nil {
		return false
	}
	branch := strings.TrimSpace(asideBranch)

	b.mu.Lock()
	var cancels []context.CancelFunc
	if branch != "" {
		if cancel, ok := b.asideTurns[branch]; ok && cancel != nil {
			cancels = append(cancels, cancel)
		}
	} else {
		for _, cancel := range b.asideTurns {
			if cancel != nil {
				cancels = append(cancels, cancel)
			}
		}
	}
	b.mu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}
	return len(cancels) > 0
}

func (b *ChatBroker) FinishAsideTurn(asideBranch string) {
	if b == nil {
		return
	}
	branch := strings.TrimSpace(asideBranch)
	if branch == "" {
		return
	}

	b.mu.Lock()
	cancel, existed := b.asideTurns[branch]
	delete(b.asideTurns, branch)
	rtState, cm := b.runtimeStateLocked()
	b.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if existed {
		b.sendRuntimeState(rtState, cm)
	}
}

func (b *ChatBroker) activeGateContext() context.Context {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.turnCtx != nil {
		return b.turnCtx
	}
	return b.ctx
}

func (b *ChatBroker) getActiveConn() *ConnectionManager {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.activeConn
}

func (b *ChatBroker) setPendingAndSend(data []byte) {
	b.mu.Lock()
	b.pendingPrompt = data
	rtState, cm := b.runtimeStateLocked()
	b.mu.Unlock()

	if cm != nil {
		b.sendRuntimeState(rtState, cm)
		cm.SendBytes(data)
	}
}

func (b *ChatBroker) clearPending() {
	b.mu.Lock()
	wasSet := len(b.pendingPrompt) > 0
	b.pendingPrompt = nil
	rtState, cm := b.runtimeStateLocked()
	b.mu.Unlock()

	if wasSet {
		b.sendRuntimeState(rtState, cm)
	}
}

func (b *ChatBroker) Emit(channel string, eventData []byte) {
	if cm := b.getActiveConn(); cm != nil {
		cm.SendBytes(eventData)
	}
}

func (b *ChatBroker) StreamTextChunk(address *thinkgraph.ChatAddress, nodeID uuid.UUID, text string) {
	if b == nil || text == "" {
		return
	}
	cm := b.getActiveConn()
	if cm == nil {
		return
	}

	data, err := facade.MarshalChatStream(nodeID, text, facade.CoordinateFromAddress(address))
	if err != nil {
		b.logger.ErrorContext(b.ctx, "failed to marshal chat stream envelope", "error", err, "node_id", nodeID)
		return
	}
	cm.SendBytes(data)
}

func (b *ChatBroker) StreamGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node) {
	if b == nil || address == nil {
		return
	}
	cm := b.getActiveConn()
	if cm == nil {
		return
	}

	data, err := facade.MarshalStreamedGraphEvent(node, facade.CoordinateFromAddress(address))
	if err != nil {
		b.logger.ErrorContext(b.ctx, "failed to marshal streamed graph event envelope", "error", err, "node_id", node.ID)
		return
	}
	cm.SendBytes(data)
}

func (b *ChatBroker) ConfirmTransition(targetThinkState string, reasoning string) bool {
	return b.ConfirmScaffold(tools.ScaffoldApprovalRequest{
		Reasoning: reasoning,
		Spec: thinkspace.ScaffoldSpec{
			ThinkState: targetThinkState,
		},
	})
}

func (b *ChatBroker) ConfirmScaffold(req tools.ScaffoldApprovalRequest) bool {
	return b.ConfirmScaffoldWithDecision(req).Approved
}

func (b *ChatBroker) ConfirmScaffoldWithDecision(req tools.ScaffoldApprovalRequest) tools.ScaffoldApprovalDecision {
	gateCtx := b.activeGateContext()
	data, err := facade.MarshalRequestScaffold(req)
	if err != nil {
		b.logger.ErrorContext(b.ctx, "failed marshaling request scaffold", "error", err)
		return tools.ScaffoldApprovalDecision{Approved: false}
	}
	select {
	case <-b.scaffoldChan:
	default:
	}
	b.setPendingAndSend(data)
	defer b.clearPending()

	select {
	case decision := <-b.scaffoldChan:
		if decision.Approved {
			if decision.SelectedRuntime == thinkstate.RuntimeUnspecified {
				decision.SelectedRuntime = req.Spec.RecommendedRuntime
			}
			if decision.LocalVerify == thinkstate.VerifyLevelUnspecified {
				decision.LocalVerify = req.Spec.RecommendedLocalVerify
			}
		}
		return decision
	case <-gateCtx.Done():
		return tools.ScaffoldApprovalDecision{Approved: false}
	}
}

func (b *ChatBroker) ReviewContext(ctxData gate.TurnContext) gate.ContextApprovalDecision {
	gateCtx := b.activeGateContext()
	data, err := facade.MarshalPreviewContext(ctxData)
	if err != nil {
		b.logger.ErrorContext(b.ctx, "failed marshaling preview context for review", "error", err)
		return gate.ContextApprovalDecision{Approved: false}
	}
	select {
	case <-b.approveChan:
	default:
	}
	b.setPendingAndSend(data)
	defer b.clearPending()

	select {
	case decision := <-b.approveChan:
		return decision
	case <-gateCtx.Done():
		return gate.ContextApprovalDecision{Approved: false}
	}
}

func (b *ChatBroker) ResolveModelFallback(req gate.ModelFallbackRequest) gate.ModelFallbackDecision {
	gateCtx := b.activeGateContext()
	data, err := facade.MarshalRequestModelFallback(req)
	if err != nil {
		b.logger.ErrorContext(b.ctx, "failed marshaling request model fallback", "error", err)
		return gate.ModelFallbackDecision{Action: gate.ModelFallbackCancel}
	}
	select {
	case <-b.modelFallbackChan:
	default:
	}
	b.setPendingAndSend(data)
	defer b.clearPending()

	select {
	case decision := <-b.modelFallbackChan:
		return decision
	case <-gateCtx.Done():
		return gate.ModelFallbackDecision{Action: gate.ModelFallbackCancel}
	}
}

func (b *ChatBroker) PushModelFallbackDecision(decision gate.ModelFallbackDecision) {
	if b == nil {
		return
	}
	select {
	case b.modelFallbackChan <- decision:
	case <-b.ctx.Done():
	default:
		b.logger.WarnContext(b.ctx, "dropped unsolicited model fallback decision")
	}
}

func (b *ChatBroker) ChooseNextStep() (flows.FlowStrategy, bool) {
	strategy, autoAccept, _ := b.ChooseNextStepWithCapabilities(false, false)
	return strategy, autoAccept
}

func (b *ChatBroker) ChooseNextStepWithOptions(canChallenge bool) (flows.FlowStrategy, bool, string) {
	return b.ChooseNextStepWithCapabilities(canChallenge, false)
}

func (b *ChatBroker) ChooseNextStepWithCapabilities(canChallenge bool, canMerge bool) (flows.FlowStrategy, bool, string) {
	gateCtx := b.activeGateContext()
	data, err := facade.MarshalRequestStrategy(canChallenge, canMerge)
	if err != nil {
		b.logger.ErrorContext(b.ctx, "failed marshaling request strategy", "error", err)
		return flows.StrategySkip, false, ""
	}
	select {
	case <-b.strategyChan:
	default:
	}
	b.setPendingAndSend(data)
	defer b.clearPending()

	select {
	case sel := <-b.strategyChan:
		return sel.strategy, sel.autoAccept, sel.challengeRetention
	case <-gateCtx.Done():
		return flows.StrategySkip, false, ""
	}
}

func (b *ChatBroker) PushStrategy(strategy flows.FlowStrategy, autoAccept bool, challengeRetention ...string) {
	ret := ""
	if len(challengeRetention) > 0 {
		ret = challengeRetention[0]
	}
	select {
	case b.strategyChan <- strategySelection{strategy: strategy, autoAccept: autoAccept, challengeRetention: ret}:
	case <-b.ctx.Done():
	default:
		b.logger.WarnContext(b.ctx, "dropped unsolicited strategy selection")
	}
}

func (b *ChatBroker) ReviewCandidateRoster(prompt string, options []gate.CandidateReviewOption) gate.CandidateReviewSelection {
	gateCtx := b.activeGateContext()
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
		b.logger.ErrorContext(b.ctx, "failed marshaling request review roster", "error", err)
		return gate.CandidateReviewSelection{Accepted: false, Reason: "Failed to marshal review request"}
	}
	select {
	case <-b.reviewChan:
	default:
	}
	b.setPendingAndSend(data)
	defer b.clearPending()

	select {
	case sel := <-b.reviewChan:
		return sel
	case <-gateCtx.Done():
		return gate.CandidateReviewSelection{Accepted: false, Reason: "Cancelled by user"}
	}
}

func (b *ChatBroker) ReviewEpicPlan(plan *flows.EpicGraphPlan) (bool, *flows.EpicGraphPlan, string) {
	gateCtx := b.activeGateContext()
	summary := ""
	if plan != nil {
		summary = plan.SummaryMarkdown()
	}
	data, err := facade.MarshalRequestPlanReview(plan, summary)
	if err != nil {
		b.logger.ErrorContext(b.ctx, "failed marshaling request plan review", "error", err)
		return false, nil, "Failed to marshal plan review request"
	}
	select {
	case <-b.planReviewChan:
	default:
	}
	b.setPendingAndSend(data)
	defer b.clearPending()

	select {
	case dec := <-b.planReviewChan:
		effectivePlan := mergeTunedPlanPreservingServerFields(plan, dec.TunedPlan, b.logger)
		return dec.Approved, effectivePlan, dec.Reason
	case <-gateCtx.Done():
		return false, nil, "Cancelled by user"
	}
}

func (b *ChatBroker) PushPlanReviewDecision(decision facade.PlanReviewDecision) {
	if b == nil {
		return
	}
	select {
	case b.planReviewChan <- decision:
	case <-b.ctx.Done():
	default:
		b.logger.WarnContext(b.ctx, "dropped unsolicited plan review decision")
	}
}

func (b *ChatBroker) AwaitPhaseGate(req flows.PhaseGateRequest, autoContinueSeconds int) flows.PhaseGateDecision {
	return b.AwaitPhaseGateWithDuration(req, time.Duration(autoContinueSeconds)*time.Second)
}

func (b *ChatBroker) AwaitPhaseGateWithDuration(req flows.PhaseGateRequest, autoContinueDuration time.Duration) flows.PhaseGateDecision {
	gateCtx := b.activeGateContext()
	select {
	case <-b.phaseGateChan:
	default:
	}

	expiredCh := make(chan struct{}, 1)
	now := time.Now()
	lease := &activePhaseLease{
		req:       req,
		expiredCh: expiredCh,
	}

	if autoContinueDuration > 0 {
		lease.remaining = autoContinueDuration
		lease.deadline = now.Add(autoContinueDuration)
		lease.timer = time.AfterFunc(autoContinueDuration, func() {
			select {
			case expiredCh <- struct{}{}:
			default:
			}
		})
	}

	state := snapshotPhaseGateStateLocked(lease, now)
	data, err := facade.MarshalRequestPhaseGate(state)
	if err != nil {
		if lease.timer != nil {
			lease.timer.Stop()
		}
		b.logger.ErrorContext(b.ctx, "failed marshaling request phase gate", "error", err)
		return flows.PhaseGateDecision{Action: flows.PhaseGateStop, Guidance: "Failed to marshal phase gate"}
	}

	b.mu.Lock()
	b.phaseLease = lease
	b.pendingPrompt = data
	rtEnter, cm := b.runtimeStateLocked()
	b.mu.Unlock()

	if cm != nil {
		b.sendRuntimeState(rtEnter, cm)
		cm.SendBytes(data)
	}

	defer func() {
		b.mu.Lock()
		cleared := false
		if b.phaseLease == lease {
			if lease.timer != nil {
				lease.timer.Stop()
			}
			b.phaseLease = nil
			b.pendingPrompt = nil
			cleared = true
		}
		rtExit, exitCM := b.runtimeStateLocked()
		b.mu.Unlock()
		if cleared {
			b.sendRuntimeState(rtExit, exitCM)
		}
	}()

	select {
	case decision := <-b.phaseGateChan:
		return decision
	case <-expiredCh:
		return flows.PhaseGateDecision{
			Action:        flows.PhaseGateContinue,
			AutoContinued: true,
		}
	case <-gateCtx.Done():
		return flows.PhaseGateDecision{
			Action:   flows.PhaseGateStop,
			Guidance: "Cancelled by user",
		}
	}
}

func (b *ChatBroker) SetPhaseGatePaused(paused bool) {
	if b == nil {
		return
	}

	b.mu.Lock()
	lease := b.phaseLease
	if lease == nil || (lease.deadline.IsZero() && lease.remaining <= 0) || lease.paused == paused {
		b.mu.Unlock()
		return
	}

	now := time.Now()
	if paused {
		if lease.timer != nil {
			lease.timer.Stop()
			lease.timer = nil
		}
		rem := lease.deadline.Sub(now)
		if rem < 0 {
			rem = 0
		}
		lease.remaining = rem
		lease.deadline = time.Time{}
		lease.paused = true
	} else {
		rem := lease.remaining
		if rem <= 0 {
			rem = time.Second
		}
		lease.paused = false
		lease.deadline = now.Add(rem)
		expiredCh := lease.expiredCh
		lease.timer = time.AfterFunc(rem, func() {
			select {
			case expiredCh <- struct{}{}:
			default:
			}
		})
	}

	state := snapshotPhaseGateStateLocked(lease, now)
	data, err := facade.MarshalRequestPhaseGate(state)
	if err == nil {
		b.pendingPrompt = data
	}
	cm := b.activeConn
	b.mu.Unlock()

	if err == nil && cm != nil {
		cm.SendBytes(data)
	}
}

func (b *ChatBroker) PushPhaseGateDecision(decision flows.PhaseGateDecision) {
	if b == nil {
		return
	}
	select {
	case b.phaseGateChan <- decision:
	case <-b.ctx.Done():
	default:
		b.logger.WarnContext(b.ctx, "dropped unsolicited phase gate decision")
	}
}

func (b *ChatBroker) SteerPhaseGateIfActive(guidance string) bool {
	if b == nil {
		return false
	}
	trimmed := strings.TrimSpace(guidance)
	if trimmed == "" {
		return false
	}

	b.mu.Lock()
	lease := b.phaseLease
	if lease == nil {
		b.mu.Unlock()
		return false
	}
	decision := flows.PhaseGateDecision{
		Action:   flows.PhaseGateSteer,
		Guidance: trimmed,
	}
	delivered := false
	select {
	case b.phaseGateChan <- decision:
		delivered = true
		if lease.timer != nil {
			lease.timer.Stop()
		}
	default:
	}
	b.mu.Unlock()

	return delivered
}

func (b *ChatBroker) PushReviewDecision(selectedBranch string, accepted bool, reason string, selectedBranches ...string) {
	branches := make([]string, 0, len(selectedBranches))
	for _, br := range selectedBranches {
		if trimmed := strings.TrimSpace(br); trimmed != "" {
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
	case b.reviewChan <- gate.CandidateReviewSelection{
		SelectedBranch:   selectedBranch,
		SelectedBranches: branches,
		Accepted:         accepted,
		Reason:           reason,
	}:
	case <-b.ctx.Done():
	default:
		b.logger.WarnContext(b.ctx, "dropped unsolicited review decision")
	}
}

func (b *ChatBroker) PushContextApproval(decision gate.ContextApprovalDecision) {
	select {
	case b.approveChan <- decision:
	case <-b.ctx.Done():
	default:
		b.logger.WarnContext(b.ctx, "dropped unsolicited context approval")
	}
}

func (b *ChatBroker) PushScaffoldDecision(approved bool) {
	b.PushScaffoldDecisionResult(tools.ScaffoldApprovalDecision{Approved: approved})
}

func (b *ChatBroker) PushScaffoldDecisionResult(decision tools.ScaffoldApprovalDecision) {
	if b == nil {
		return
	}
	select {
	case b.scaffoldChan <- decision:
	case <-b.ctx.Done():
	default:
		b.logger.WarnContext(b.ctx, "dropped unsolicited scaffold decision")
	}
}

func (b *ChatBroker) RecoverEpicNodes(failedPackages []flows.WorkPackage, prompt string) flows.NodeRecoveryDecision {
	gateCtx := b.activeGateContext()
	data, err := facade.MarshalRequestFlowRecovery(failedPackages, prompt)
	if err != nil {
		b.logger.ErrorContext(b.ctx, "failed marshaling request flow recovery", "error", err)
		return flows.NodeRecoveryDecision{Action: flows.RecoverySkip}
	}
	select {
	case <-b.flowRecoveryChan:
	default:
	}
	b.setPendingAndSend(data)
	defer b.clearPending()

	select {
	case decision := <-b.flowRecoveryChan:
		return decision
	case <-gateCtx.Done():
		return flows.NodeRecoveryDecision{Action: flows.RecoverySkip}
	}
}

func (b *ChatBroker) PushFlowRecoveryDecision(decision flows.NodeRecoveryDecision) {
	if b == nil {
		return
	}
	select {
	case b.flowRecoveryChan <- decision:
	case <-b.ctx.Done():
	default:
		b.logger.WarnContext(b.ctx, "dropped unsolicited flow recovery decision")
	}
}