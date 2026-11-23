package api

import (
	"context"
	"log/slog"
	"sync"

	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

// ChatBroker implements session.EventSink and session.Gatekeeper for a chat session,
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
	reviewChan     chan reviewSelection
	approveChan    chan session.ContextApprovalDecision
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
		reviewChan:     make(chan reviewSelection, 1),
		approveChan:    make(chan session.ContextApprovalDecision, 1),
		transitionChan: make(chan bool, 1),
	}
}

// Attach binds a live WebSocket ConnectionManager to this chat broker and immediately
// replays any pending human-in-the-loop prompt (e.g., after a page refresh).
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

// Detach unbinds a closed WebSocket ConnectionManager without cancelling in-flight turns.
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

// TryStartTurn marks a turn as active if none is currently running for this chat.
func (b *ChatBroker) TryStartTurn() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.activeTurn {
		return false
	}
	b.activeTurn = true
	return true
}

// FinishTurn clears the active turn flag and any unconsumed prompt state.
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

func (b *ChatBroker) OnTextChunk(chunk workspace.NodeChunk) {
	if cm := b.getActiveConn(); cm != nil {
		cm.OnTextChunk(chunk)
	}
}

func (b *ChatBroker) GetChunkChannel() chan<- workspace.NodeChunk {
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

func (b *ChatBroker) ReviewContext(ctxData session.TurnContext) session.ContextApprovalDecision {
	data, err := MarshalPreviewContext(ctxData)
	if err != nil {
		b.logger.ErrorContext(b.ctx, "failed marshaling preview context for review", "error", err)
		return session.ContextApprovalDecision{Approved: false}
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
		return session.ContextApprovalDecision{Approved: false}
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

func (b *ChatBroker) ReviewCandidate(branch string) (bool, string) {
	data, err := MarshalRequestReview(branch)
	if err != nil {
		b.logger.ErrorContext(b.ctx, "failed marshaling request review", "error", err)
		return false, "Failed to marshal review request"
	}
	select {
	case <-b.reviewChan:
	default:
	}
	b.setPendingAndSend(data)
	defer b.clearPending()

	select {
	case sel := <-b.reviewChan:
		return sel.accepted, sel.reason
	case <-b.ctx.Done():
		return false, "Server shutting down during review"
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

func (b *ChatBroker) PushReviewDecision(accepted bool, reason string) {
	select {
	case b.reviewChan <- reviewSelection{accepted: accepted, reason: reason}:
	case <-b.ctx.Done():
	default:
		b.logger.WarnContext(b.ctx, "dropped unsolicited review decision")
	}
}

func (b *ChatBroker) PushContextApproval(decision session.ContextApprovalDecision) {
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
