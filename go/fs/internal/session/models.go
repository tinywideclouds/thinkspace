package session

import (
	"context"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

type ContextStage int

const (
	ContextStageUnspecified ContextStage = iota
	ContextStageManager
	ContextStageWorker
)

type TurnContext struct {
	SpaceID             string
	ChatID              string
	ResponseID          uuid.UUID
	PreviewID           string
	PreviewMarkdown     string
	Stage               ContextStage
	ManagerSystemPrompt string
	LongTermMemory      []string
	RecentHistory       []string
	FileContexts        []FileContext
	Focus               thinkgraph.AttentionFocus
}

type FileContext struct {
	Path       string
	Level      string
	TokenCount int
}

type ContextApprovalDecision struct {
	Approved               bool
	RetainedFilePaths      []string
	RetainedHistoryIndices []int
}

// EventSink is a non-blocking output transport for streaming text chunks and graph node updates.
type EventSink interface {
	OnTextChunk(chunk workspace.NodeChunk)
	StreamGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node)
	GetChunkChannel() chan<- workspace.NodeChunk
}

// Gatekeeper controls blocking human-in-the-loop or policy-driven checkpoints during turn execution.
type Gatekeeper interface {
	tools.TransitionGate
	ReviewContext(turnContext TurnContext) ContextApprovalDecision
	ChooseNextStep() (flows.FlowStrategy, bool)
	ReviewCandidate(branch string) (accepted bool, reason string)
}

type ContextReviewPolicy interface {
	ShouldReview(policy workspace.ReviewPolicySettings, turnContext TurnContext) bool
}

// TurnEngine represents a polymorphic execution block orchestrated by the ChatSession.
type TurnEngine interface {
	Execute(ctx context.Context, address *thinkgraph.ChatAddress, turnID uuid.UUID, catalystID uuid.UUID, signal signals.EngineSignal, sink EventSink, gatekeeper Gatekeeper, emitter telemetry.Emitter) (signals.EngineSignal, error)
}
