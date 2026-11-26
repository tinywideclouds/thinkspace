package turn

import (
	"context"
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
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
	OnTextChunk(chunk thinkspace.NodeChunk)
	StreamGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node)
	GetChunkChannel() chan<- thinkspace.NodeChunk
}

// Gatekeeper controls blocking human-in-the-loop or policy-driven checkpoints during turn execution.
type Gatekeeper interface {
	tools.TransitionGate
	ReviewContext(turnContext TurnContext) ContextApprovalDecision
	ChooseNextStep() (flows.FlowStrategy, bool)
	ReviewCandidate(branch string) (accepted bool, reason string)
}

// PlanReviewGatekeeper is optionally implemented by a Gatekeeper to support interactive
// tuning of an EpicGraphPlan (adjusting agent counts, pinned gates, or instructions).
type PlanReviewGatekeeper interface {
	ReviewEpicPlan(plan *flows.EpicGraphPlan) (approved bool, tunedPlan *flows.EpicGraphPlan, reason string)
}

// NodeRecoveryGatekeeper is optionally implemented by a Gatekeeper to resolve stalled or
// failed work packages in an EpicFlow without invalidating completed waves.
type NodeRecoveryGatekeeper interface {
	RecoverEpicNodes(failedPackages []flows.WorkPackage, prompt string) flows.NodeRecoveryDecision
}

type ContextReviewPolicy interface {
	ShouldReview(policy thinkspace.ReviewPolicySettings, turnContext TurnContext) bool
}

// SessionState exposes minimal read/eviction hooks on an active session without coupling steps to ChatSession.
type SessionState interface {
	ActiveThinkState() string
	DigestionHorizon() uuid.UUID
	ActiveBranch() string
	AllowAgentEpic() bool
	WrapPolicyGatekeeper(gatekeeper Gatekeeper) Gatekeeper
	EvictSubGraph(branch string)
}

// DigestionTrigger evaluates working memory growth after a manager turn and schedules background digestion.
type DigestionTrigger interface {
	EvaluateAndTrigger(ctx context.Context, address *thinkgraph.ChatAddress, memoryConfig thinkstate.MemoryConfig)
}

// RunnerFactory constructs a FlowRunner scoped to a child flow subgraph.
type RunnerFactory func(
	parentAddress *thinkgraph.ChatAddress,
	flowAddress *thinkgraph.ChatAddress,
	tracker *CandidateTracker,
	diamond *topology.DiamondObserver,
) *flows.FlowRunner

// resolveEffectiveRegistry overlays <spaceID>/chats/configs/ and optional <spaceID>/chats/<chatID>/configs/
// onto base so mid-chat YAML edits take effect immediately without restarting the process.
func resolveEffectiveRegistry(base *config.Registry, svc *thinkspace.Service, addr *thinkgraph.ChatAddress) *config.Registry {
	if base == nil || svc == nil || addr == nil {
		return base
	}
	resolved, err := base.ResolveForChat(svc.WorkspaceRoot(), addr.ProjectID, addr.ChatID)
	if err != nil || resolved == nil {
		return base
	}
	return resolved
}

// leanAgentRecords strips heavy transient payloads (StateDelta and RawPayload) before persisting
// AgentRecord manifests onto graph nodes or ledger mutations while retaining VCS pointer metadata.
func leanAgentRecords(records []flows.AgentRecord) []flows.AgentRecord {
	if records == nil {
		return nil
	}
	lean := make([]flows.AgentRecord, len(records))
	for i, r := range records {
		var filesCopy []workbench.FileChangeRef
		if len(r.Files) > 0 {
			filesCopy = append([]workbench.FileChangeRef(nil), r.Files...)
		}
		lean[i] = flows.AgentRecord{
			AgentID:           r.AgentID,
			CandidateID:       r.CandidateID,
			Passed:            r.Passed,
			Instruction:       r.Instruction,
			VerificationTrace: r.VerificationTrace,
			BaseRef:           r.BaseRef,
			TargetRef:         r.TargetRef,
			Files:             filesCopy,
		}
	}
	return lean
}

// streamMultiplexer buffers generated text for internal subgraph turns while forwarding
// persisted graph nodes so subgraph views stay live without leaking raw patches into the chat stream.
type streamMultiplexer struct {
	buffer           strings.Builder
	sink             EventSink
	streamTextChunks bool
}

func (m *streamMultiplexer) OnTextChunk(chunk thinkspace.NodeChunk) {
	m.buffer.WriteString(chunk.Text)
	if m.streamTextChunks && m.sink != nil {
		m.sink.OnTextChunk(chunk)
	}
}

func (m *streamMultiplexer) StreamGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node) {
	if m.sink != nil {
		m.sink.StreamGraphEvent(address, node)
	}
}

func (m *streamMultiplexer) GetChunkChannel() chan<- thinkspace.NodeChunk {
	if m.sink != nil {
		return m.sink.GetChunkChannel()
	}
	return nil
}
