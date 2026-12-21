package session

import (
	"log/slog"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/steps"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

// TurnRunnerFactory resolves the active ThinkState's delegation flow and constructs
// a flows.FlowRunner wired with concrete steps StepExecutors.
type TurnRunnerFactory struct {
	logger           *slog.Logger
	session          steps.SessionState
	registry         *config.Registry
	workspaceService *thinkspace.Service
	bundleAssembler  *bundle.BundleAssembler
	turnExecutor     *turn.TurnExecutor
	digestCommitter  steps.DigestCommitter
	digestionTrigger steps.DigestionTrigger
	fallbackFlow     flows.Flow
}

func NewTurnRunnerFactory(
	logger *slog.Logger,
	session steps.SessionState,
	registry *config.Registry,
	workspaceService *thinkspace.Service,
	bundleAssembler *bundle.BundleAssembler,
	turnExecutor *turn.TurnExecutor,
	digestCommitter steps.DigestCommitter,
	digestionTrigger steps.DigestionTrigger,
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

func (f *TurnRunnerFactory) ResolveDelegateFlow() flows.Flow {
	return f.ResolveDelegateFlowWithRegistry(f.registry)
}

func (f *TurnRunnerFactory) ResolveDelegateFlowWithRegistry(reg *config.Registry) flows.Flow {
	effectiveReg := reg
	if effectiveReg == nil {
		effectiveReg = f.registry
	}
	if f.session != nil && effectiveReg != nil {
		activeState := f.session.ActiveThinkState()
		if cfg, ok := effectiveReg.GetConfig(activeState); ok && strings.TrimSpace(cfg.DefaultFlow) != "" {
			if resolved, err := effectiveReg.ResolveFlow(cfg.DefaultFlow); err == nil && resolved != nil {
				return resolved
			} else if err != nil && f.logger != nil {
				f.logger.Warn("failed resolving thinkstate default_flow; falling back", "think_state", activeState, "default_flow", cfg.DefaultFlow, "error", err)
			}
		}
	}
	if f.fallbackFlow != nil {
		return f.fallbackFlow
	}
	if effectiveReg != nil {
		if resolved, err := effectiveReg.ResolveFlow("fanout"); err == nil {
			return resolved
		}
	}
	return nil
}

func (f *TurnRunnerFactory) NewRunner(
	parentAddress *thinkgraph.ChatAddress,
	flowAddress *thinkgraph.ChatAddress,
	tracker *candidate.CandidateTracker,
	diamond *topology.DiamondObserver,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
) *flows.FlowRunner {
	broadcaster := topology.NewBroadcasterFromService(f.logger, f.workspaceService)
	subAgentRunner := turn.NewSubAgentRunner(f.logger, f.workspaceService, f.turnExecutor, f.bundleAssembler, broadcaster)

	var observer flows.TopologyObserver
	if diamond != nil {
		observer = diamond
	}

	cognitionStep := steps.NewCognitionStep(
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
	sandboxStep := steps.NewSandboxStep(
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
	gateStep := steps.NewGateStepWithService(f.logger, flows.ActionGate, f.session, f.registry, f.workspaceService, tracker, diamond, sink, gatekeeper)
	strategyGateStep := steps.NewGateStepWithService(f.logger, flows.ActionRequestStrategy, f.session, f.registry, f.workspaceService, tracker, diamond, sink, gatekeeper)
	manualReviewGateStep := steps.NewGateStepWithService(f.logger, flows.ActionManualReview, f.session, f.registry, f.workspaceService, tracker, diamond, sink, gatekeeper)
	resolutionStep := steps.NewResolutionStepWithDomain(f.logger, f.session, f.registry, tracker, f.workspaceService)
	waveReviewStep := steps.NewWaveReviewStep(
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
	challengeStep := steps.NewChallengeStep(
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
	synthesisStep := steps.NewSynthesisStep(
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
	subFlowStep := steps.NewSubFlowStep(
		f.logger,
		f.session,
		f.workspaceService,
		sink,
		func(pAddr, fAddr *thinkgraph.ChatAddress, tr *candidate.CandidateTracker, dm *topology.DiamondObserver) *flows.FlowRunner {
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
