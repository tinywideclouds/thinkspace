package session

import (
	"log/slog"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

type ContextStage = turn.ContextStage

const (
	ContextStageUnspecified = turn.ContextStageUnspecified
	ContextStageManager     = turn.ContextStageManager
	ContextStageWorker      = turn.ContextStageWorker
)

type TurnContext = turn.TurnContext
type FileContext = turn.FileContext
type ContextApprovalDecision = turn.ContextApprovalDecision
type EventSink = turn.EventSink
type Gatekeeper = turn.Gatekeeper
type ContextReviewPolicy = turn.ContextReviewPolicy
type PolicyGatekeeper = turn.PolicyGatekeeper
type TokenThresholdPolicy = turn.TokenThresholdPolicy
type TurnExecutor = turn.TurnExecutor
type BundleAssembler = turn.BundleAssembler
type SubAgentRunner = turn.SubAgentRunner
type SubAgentRunRequest = turn.SubAgentRunRequest
type SubAgentResult = turn.SubAgentResult
type CandidateTracker = turn.CandidateTracker

func NewPolicyGatekeeper(
	logger *slog.Logger,
	workspaceManager *workspace.ServiceManager,
	workspaceService *workspace.Service,
	managerPolicy ContextReviewPolicy,
	workerPolicy ContextReviewPolicy,
	next Gatekeeper,
) *PolicyGatekeeper {
	return turn.NewPolicyGatekeeper(logger, workspaceManager, workspaceService, managerPolicy, workerPolicy, next)
}

func NewTokenThresholdPolicy() *TokenThresholdPolicy {
	return turn.NewTokenThresholdPolicy()
}

func NewTurnExecutor(logger *slog.Logger, modelClient llm.ModelClient, wsService *workspace.Service) *TurnExecutor {
	return turn.NewTurnExecutor(logger, modelClient, wsService)
}

func NewBundleAssembler(
	logger *slog.Logger,
	graphRepo thinkgraph.GraphRepository,
	projecter *thinkgraph.ContextProjecter,
	registry *config.Registry,
	workspaceRoot string,
) *BundleAssembler {
	return turn.NewBundleAssembler(logger, graphRepo, projecter, registry, workspaceRoot)
}

func NewSubAgentRunner(
	logger *slog.Logger,
	service *workspace.Service,
	turnExecutor *TurnExecutor,
	bundleAssembler *BundleAssembler,
	broadcaster *topology.Broadcaster,
) *SubAgentRunner {
	return turn.NewSubAgentRunner(logger, service, turnExecutor, bundleAssembler, broadcaster)
}

func NewCandidateTracker(service *workspace.Service, chatAddress *thinkgraph.ChatAddress) *CandidateTracker {
	return turn.NewCandidateTracker(service, chatAddress)
}

func ProjectTurnContext(spaceID, chatID string, responseID uuid.UUID, stage ContextStage, bundle *cognition.ThinkBundle, focus thinkgraph.AttentionFocus) TurnContext {
	return turn.ProjectTurnContext(spaceID, chatID, responseID, stage, bundle, focus)
}

func BuildBundledWorkerThinkBundle(tasks []flows.SubAgentTask, bundles []*cognition.ThinkBundle) cognition.ThinkBundle {
	return turn.BuildBundledWorkerThinkBundle(tasks, bundles)
}

func FormatBundlePreviewMarkdown(title string, bundle *cognition.ThinkBundle) string {
	return turn.FormatBundlePreviewMarkdown(title, bundle)
}
