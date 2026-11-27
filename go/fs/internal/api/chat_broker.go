package api

import (
	"context"
	"log/slog"
	"sync"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

// ChatBroker implements turn.EventSink and turn.Gatekeeper for a chat session,
// decoupling active turn execution and human-in-the-loop checkpoints from transient WebSocket
// connection lifetimes. If a browser refreshes mid-turn, the new ConnectionManager attaches
// to the broker and immediately receives any pending interactive checkpoint prompt.
type ChatBroker struct {
	ctx            context.Context
	logger         *slog.Logger
	mu             sync.Mutex
	activeConn     *ConnectionManager
	pendingPrompt  []byte
	activeTurn     bool
	strategyChan   chan strategySelection
	reviewChan     chan turn.CandidateReviewSelection
	approveChan    chan turn.ContextApprovalDecision
	transitionChan chan bool
}

func NewChatBroker(ctx context.Context, logger *slog.Logger) *ChatBroker {
	if ctx == nil {
		ctx = context.Background()
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &ChatBroker{
		ctx:            ctx,
		logger:         logger,
		strategyChan:   make(chan strategySelection, 1),
		reviewChan:     make(chan turn.CandidateReviewSelection, 1),
		approveChan:    make(chan turn.ContextApprovalDecision, 1),
		transitionChan: make(chan bool, 1),
	}
}

func (b *ChatBroker) Attach(cm *ConnectionManager) {
	if b == nil || cm == nil {
		return
	}
	b.mu.Lock()
	b.activeConn = cm
	pending := b.pendingPrompt
	b.mu.Unlock()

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

func (b *ChatBroker) TryStartTurn() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.activeTurn {
		return false
	}
	b.activeTurn = true
	return true
}

func (b *ChatBroker) FinishTurn() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.activeTurn = false
	b.pendingPrompt = nil
}

func (b *ChatBroker) getActiveConn() *ConnectionManager {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.activeConn
}

func (b *ChatBroker) setPendingAndSend(data []byte) {
	b.mu.Lock()
	b.pendingPrompt = data
	cm := b.activeConn
	b.mu.Unlock()

	if cm != nil {
		cm.SendBytes(data)
	}
}

func (b *ChatBroker) clearPending() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pendingPrompt = nil
}

func (b *ChatBroker) Emit(channel string, eventData []byte) {
	if cm := b.getActiveConn(); cm != nil {
		cm.SendBytes(eventData)
	}
}

func (b *ChatBroker) OnTextChunk(chunk thinkspace.NodeChunk) {
	if cm := b.getActiveConn(); cm != nil {
		cm.OnTextChunk(chunk)
	}
}

func (b *ChatBroker) GetChunkChannel() chan<- thinkspace.NodeChunk {
	if cm := b.getActiveConn(); cm != nil {
		return cm.GetChunkChannel()
	}
	return nil
}

func (b *ChatBroker) StreamGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node) {
	if b == nil || address == nil {
		return
	}
	cm := b.getActiveConn()
	if cm == nil {
		return
	}

	coordinate := ProjectionCoordinate{
		SpaceID:      address.ProjectID,
		ChatID:       address.ChatID,
		ProjectionID: address.SubGraph.Name,
	}

	data, err := MarshalStreamedGraphEvent(node, coordinate)
	if err != nil {
		b.logger.ErrorContext(b.ctx, "failed to marshal streamed graph event envelope", "error", err, "node_id", node.ID)
		return
	}
	cm.SendBytes(data)
}

func (b *ChatBroker) ConfirmTransition(targetThinkState string, reasoning string) bool {
	data, err := MarshalRequestTransition(targetThinkState, reasoning)
	if err != nil {
		b.logger.ErrorContext(b.ctx, "failed marshaling request transition", "error", err)
		return false
	}
	select {
	case <-b.transitionChan:
	default:
	}
	b.setPendingAndSend(data)
	defer b.clearPending()

	select {
	case approved := <-b.transitionChan:
		return approved
	case <-b.ctx.Done():
		return false
	}
}

func (b *ChatBroker) ReviewContext(ctxData turn.TurnContext) turn.ContextApprovalDecision {
	data, err := MarshalPreviewContext(ctxData)
	if err != nil {
		b.logger.ErrorContext(b.ctx, "failed marshaling preview context for review", "error", err)
		return turn.ContextApprovalDecision{Approved: false}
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
	case <-b.ctx.Done():
		return turn.ContextApprovalDecision{Approved: false}
	}
}

func (b *ChatBroker) ChooseNextStep() (flows.FlowStrategy, bool) {
	data, err := MarshalRequestStrategy()
	if err != nil {
		b.logger.ErrorContext(b.ctx, "failed marshaling request strategy", "error", err)
		return flows.StrategySkip, false
	}
	select {
	case <-b.strategyChan:
	default:
	}
	b.setPendingAndSend(data)
	defer b.clearPending()

	select {
	case sel := <-b.strategyChan:
		return sel.strategy, sel.autoAccept
	case <-b.ctx.Done():
		return flows.StrategySkip, false
	}
}

func (b *ChatBroker) ReviewCandidateRoster(prompt string, options []turn.CandidateReviewOption) turn.CandidateReviewSelection {
	apiOpts := make([]CandidateReviewOption, 0, len(options))
	for _, o := range options {
		apiOpts = append(apiOpts, CandidateReviewOption{
			CandidateID:       o.CandidateID,
			BranchRef:         o.BranchRef,
			AgentID:           o.AgentID,
			Passed:            o.Passed,
			IsSynthesis:       o.IsSynthesis,
			VerificationTrace: o.VerificationTrace,
			Files:             o.Files,
		})
	}
	data, err := MarshalRequestReview(prompt, apiOpts)
	if err != nil {
		b.logger.ErrorContext(b.ctx, "failed marshaling request review roster", "error", err)
		return turn.CandidateReviewSelection{Accepted: false, Reason: "Failed to marshal review request"}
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
	case <-b.ctx.Done():
		return turn.CandidateReviewSelection{Accepted: false, Reason: "Server shutting down during review"}
	}
}

func (b *ChatBroker) PushStrategy(strategy flows.FlowStrategy, autoAccept bool) {
	select {
	case b.strategyChan <- strategySelection{strategy: strategy, autoAccept: autoAccept}:
	case <-b.ctx.Done():
	default:
		b.logger.WarnContext(b.ctx, "dropped unsolicited strategy selection")
	}
}

func (b *ChatBroker) PushReviewDecision(selectedBranch string, accepted bool, reason string) {
	select {
	case b.reviewChan <- turn.CandidateReviewSelection{SelectedBranch: selectedBranch, Accepted: accepted, Reason: reason}:
	case <-b.ctx.Done():
	default:
		b.logger.WarnContext(b.ctx, "dropped unsolicited review decision")
	}
}

func (b *ChatBroker) PushContextApproval(decision turn.ContextApprovalDecision) {
	select {
	case b.approveChan <- decision:
	case <-b.ctx.Done():
	default:
		b.logger.WarnContext(b.ctx, "dropped unsolicited context approval")
	}
}

func (b *ChatBroker) PushTransitionDecision(approved bool) {
	select {
	case b.transitionChan <- approved:
	case <-b.ctx.Done():
	default:
		b.logger.WarnContext(b.ctx, "dropped unsolicited transition decision")
	}
}
