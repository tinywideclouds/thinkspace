package session

import (
	"log/slog"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

// TurnRunnerFactory resolves the active ThinkState's delegation flow and constructs
// a flows.FlowRunner wired with concrete turn StepExecutors.
type TurnRunnerFactory struct {
	logger           *slog.Logger
	session          turn.SessionState
	registry         *config.Registry
	workspaceService *thinkspace.Service
	bundleAssembler  *turn.BundleAssembler
	turnExecutor     *turn.TurnExecutor
	digestCommitter  turn.DigestCommitter
	digestionTrigger turn.DigestionTrigger
	fallbackFlow     flows.Flow
}

func NewTurnRunnerFactory(
	logger *slog.Logger,
	session turn.SessionState,
	registry *config.Registry,
	workspaceService *thinkspace.Service,
	bundleAssembler *turn.BundleAssembler,
	turnExecutor *turn.TurnExecutor,
	digestCommitter turn.DigestCommitter,
	digestionTrigger turn.DigestionTrigger,
	fallbackFlow flows.Flow,
) *TurnRunnerFactory {
	return &TurnRunnerFactory{
		logger:           logger,
		session:          session,
		registry:         registry,
		workspaceService: workspaceService,
		bundleAssembler:  bundleAssembler,
		turnExecutor:     turnExecutor,
		digestCommitter:  digestCommitter,
		digestionTrigger: digestionTrigger,
		fallbackFlow:     fallbackFlow,
	}
}

// ResolveDelegateFlow selects the sub-flow to invoke when the Manager delegates work,
// preferring the active ThinkState's configured `default_flow` before falling back.
func (f *TurnRunnerFactory) ResolveDelegateFlow() flows.Flow {
	if f.session != nil && f.registry != nil {
		activeState := f.session.ActiveThinkState()
		if cfg, ok := f.registry.GetConfig(activeState); ok && strings.TrimSpace(cfg.DefaultFlow) != "" {
			if resolved, err := f.registry.ResolveFlow(cfg.DefaultFlow); err == nil && resolved != nil {
				return resolved
			} else if err != nil && f.logger != nil {
				f.logger.Warn("failed resolving thinkstate default_flow; falling back", "think_state", activeState, "default_flow", cfg.DefaultFlow, "error", err)
			}
		}
	}
	if f.fallbackFlow != nil {
		return f.fallbackFlow
	}
	if f.registry != nil {
		if resolved, err := f.registry.ResolveFlow("fanout"); err == nil {
			return resolved
		}
	}
	return nil
}

// NewRunner builds a FlowRunner scoped to parentAddress and optional child flowAddress.
func (f *TurnRunnerFactory) NewRunner(
	parentAddress *thinkgraph.ChatAddress,
	flowAddress *thinkgraph.ChatAddress,
	tracker *turn.CandidateTracker,
	diamond *topology.DiamondObserver,
	sink turn.EventSink,
	gatekeeper turn.Gatekeeper,
) *flows.FlowRunner {
	broadcaster := topology.NewBroadcasterFromService(f.logger, f.workspaceService)
	subAgentRunner := turn.NewSubAgentRunner(f.logger, f.workspaceService, f.turnExecutor, f.bundleAssembler, broadcaster)

	var observer flows.TopologyObserver
	if diamond != nil {
		observer = diamond
	}

	cognitionStep := turn.NewCognitionStep(
		f.logger,
		f.session,
		f.registry,
		f.workspaceService,
		f.bundleAssembler,
		f.digestCommitter,
		f.digestionTrigger,
		f.turnExecutor,
		sink,
		gatekeeper,
	)
	sandboxStep := turn.NewSandboxStep(
		f.logger,
		f.session,
		f.registry,
		f.workspaceService,
		f.bundleAssembler,
		subAgentRunner,
		tracker,
		diamond,
		sink,
		gatekeeper,
	)
	gateStep := turn.NewGateStep(flows.ActionGate, f.session, tracker, diamond, sink, gatekeeper)
	strategyGateStep := turn.NewGateStep(flows.ActionRequestStrategy, f.session, tracker, diamond, sink, gatekeeper)
	manualReviewGateStep := turn.NewGateStep(flows.ActionManualReview, f.session, tracker, diamond, sink, gatekeeper)
	resolutionStep := turn.NewResolutionStepWithService(tracker, f.workspaceService)
	waveReviewStep := turn.NewWaveReviewStep(
		f.logger,
		f.session,
		f.registry,
		f.workspaceService,
		f.bundleAssembler,
		f.turnExecutor,
		broadcaster,
		tracker,
		diamond,
		sink,
		gatekeeper,
	)
	challengeStep := turn.NewChallengeStep(
		f.logger,
		f.session,
		f.registry,
		f.workspaceService,
		f.bundleAssembler,
		f.turnExecutor,
		broadcaster,
		tracker,
		diamond,
		sink,
		gatekeeper,
	)
	synthesisStep := turn.NewSynthesisStep(
		f.logger,
		f.registry,
		f.workspaceService,
		f.turnExecutor,
		f.session,
		f.bundleAssembler,
		broadcaster,
		subAgentRunner,
		tracker,
		diamond,
		sink,
		gatekeeper,
	)
	subFlowStep := turn.NewSubFlowStep(
		f.logger,
		f.session,
		f.workspaceService,
		sink,
		func(pAddr, fAddr *thinkgraph.ChatAddress, tr *turn.CandidateTracker, dm *topology.DiamondObserver) *flows.FlowRunner {
			return f.NewRunner(pAddr, fAddr, tr, dm, sink, gatekeeper)
		},
	)

	return flows.NewFlowRunner(
		f.logger,
		observer,
		cognitionStep,
		sandboxStep,
		gateStep,
		strategyGateStep,
		manualReviewGateStep,
		resolutionStep,
		waveReviewStep,
		challengeStep,
		synthesisStep,
		subFlowStep,
	)
}
