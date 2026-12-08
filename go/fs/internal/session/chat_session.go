package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// TurnOptions configures explicit turn-level role/flow overrides, shortcut context notes, and bang-attached web sources.
type TurnOptions struct {
	FlowOverride      string
	RoleOverride      string
	AdditionalContext string
	ContextSources    []cognition.ContextSource
}

type ChatSession struct {
	mu      sync.RWMutex
	SpaceID string
	ChatID  string
	Meta    thinkspace.ChatMeta

	logger             *slog.Logger
	registry           *config.Registry
	workspaceManager   *thinkspace.ServiceManager
	workspaceService   *thinkspace.Service
	bundleAssembler    *bundle.BundleAssembler
	subGraphs          *SubGraphResolver
	turnFactory        *TurnRunnerFactory
	systemEngine       *SystemEngine
	orphanRecoverer    *OrphanRecoverer
	broadcaster        *topology.Broadcaster
	reviewPolicy       gate.ContextReviewPolicy
	workerReviewPolicy gate.ContextReviewPolicy
}

func NewChatSession(
	ctx context.Context,
	logger *slog.Logger,
	registry *config.Registry,
	workspaceManager *thinkspace.ServiceManager,
	modelClient llm.ModelClient,
	fanOutFlow flows.Flow,
	digestManager *DigestManager,
	spaceID string,
	chatID string,
) (*ChatSession, error) {
	meta, err := workspaceManager.GetChatMeta(spaceID, chatID)
	if err != nil {
		return nil, fmt.Errorf("loading chat meta: %w", err)
	}

	if meta.ActiveThinkState == "" {
		spaceState, stateErr := workspaceManager.GetSpaceState(spaceID)
		if stateErr != nil && !errors.Is(stateErr, os.ErrNotExist) {
			return nil, fmt.Errorf("loading space state: %w", stateErr)
		}
		if stateErr == nil && spaceState.ThinkState != "" {
			meta.ActiveThinkState = spaceState.ThinkState
		} else {
			meta.ActiveThinkState = "intake"
		}
		if err := workspaceManager.UpdateChatMeta(spaceID, chatID, func(m *thinkspace.ChatMeta) {
			m.ActiveThinkState = meta.ActiveThinkState
		}); err != nil {
			return nil, fmt.Errorf("persisting initial chat think state: %w", err)
		}
	}

	workspaceService := workspaceManager.GetService(spaceID)
	broadcaster := topology.NewBroadcasterFromService(logger, workspaceService)

	session := &ChatSession{
		SpaceID:            spaceID,
		ChatID:             chatID,
		Meta:               meta,
		logger:             logger,
		registry:           registry,
		workspaceManager:   workspaceManager,
		workspaceService:   workspaceService,
		broadcaster:        broadcaster,
		orphanRecoverer:    NewOrphanRecoverer(logger, spaceID, chatID, workspaceService, broadcaster),
		reviewPolicy:       gate.NewTokenThresholdPolicy(),
		workerReviewPolicy: gate.NewTokenThresholdPolicy(),
	}

	resolver, err := NewSubGraphResolver(
		logger,
		spaceID,
		chatID,
		workspaceService.WorkspaceRoot(),
		meta.BranchGraphIDs,
		func(branch, graphID string) error {
			session.mu.Lock()
			defer session.mu.Unlock()
			if session.Meta.BranchGraphIDs == nil {
				session.Meta.BranchGraphIDs = make(map[string]string)
			}
			session.Meta.BranchGraphIDs[branch] = graphID
			return session.flushMetaLocked()
		},
	)
	if err != nil {
		return nil, err
	}
	session.subGraphs = resolver

	address, err := resolver.ResolveBranch(meta.ActiveBranch)
	if err != nil {
		return nil, fmt.Errorf("resolving active chat address: %w", err)
	}
	if err := workspaceService.InitializeChat(ctx, address); err != nil {
		return nil, fmt.Errorf("initializing chat boundaries: %w", err)
	}

	assembler := bundle.NewBundleAssemblerWithWorkspaceFS(
		logger,
		workspaceManager.GraphRepository(),
		thinkgraph.NewContextProjecter(),
		registry,
		workspaceService.WorkspaceRoot(),
		workspaceService.WorkspaceFS,
	)
	assembler.SetRepoMountsResolver(func(projectID string) []workbench.RepoMount {
		repos, _ := workspaceManager.ListRepos(projectID)
		return repos
	})
	session.bundleAssembler = assembler

	turnExecutor := turn.NewTurnExecutor(logger, modelClient, workspaceService)
	var sessionDigestor *SessionDigestor
	if digestManager != nil {
		sessionDigestor = digestManager.ForSession(session, registry, workspaceService)
	}

	session.turnFactory = NewTurnRunnerFactory(
		logger,
		session,
		registry,
		workspaceService,
		assembler,
		turnExecutor,
		sessionDigestor,
		sessionDigestor,
		fanOutFlow,
	)
	session.systemEngine = NewSystemEngine(logger, session, registry, workspaceService)

	return session, nil
}

func (s *ChatSession) RepoMounts() []workbench.RepoMount {
	if s == nil || s.workspaceManager == nil || s.SpaceID == "" {
		return nil
	}
	repos, err := s.workspaceManager.ListRepos(s.SpaceID)
	if err != nil {
		return nil
	}
	return repos
}

func (s *ChatSession) Mu() *sync.RWMutex {
	return &s.mu
}

func (s *ChatSession) ActiveThinkState() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Meta.ActiveThinkState
}

func (s *ChatSession) DigestionHorizon() uuid.UUID {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Meta.DigestionHorizon
}

func (s *ChatSession) EvaluationHorizon() uuid.UUID {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Meta.EvaluationHorizon
}

func (s *ChatSession) SetEvaluationHorizon(ctx context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Meta.EvaluationHorizon = id
	return s.flushMetaLocked()
}

func (s *ChatSession) SetDigestionHorizon(ctx context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Meta.DigestionHorizon = id
	return s.flushMetaLocked()
}

func (s *ChatSession) ActiveBranch() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Meta.ActiveBranch
}

func (s *ChatSession) AllowGuidedEpic() bool {
	if s.workspaceManager == nil || s.SpaceID == "" {
		return true
	}
	settings, err := s.workspaceManager.GetSpaceSettings(s.SpaceID)
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("failed loading space settings for AllowGuidedEpic; defaulting true", "space_id", s.SpaceID, "error", err)
		}
		return true
	}
	return settings.AllowGuidedEpic
}

func (s *ChatSession) AllowAgenticEpic() bool {
	if s.workspaceManager == nil || s.SpaceID == "" {
		return false
	}
	settings, err := s.workspaceManager.GetSpaceSettings(s.SpaceID)
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("failed loading space settings for AllowAgenticEpic; defaulting false", "space_id", s.SpaceID, "error", err)
		}
		return false
	}
	return settings.AllowAgenticEpic
}

func (s *ChatSession) WrapPolicyGatekeeper(gatekeeper gate.Gatekeeper) gate.Gatekeeper {
	if gatekeeper == nil {
		return nil
	}
	if _, alreadyWrapped := gatekeeper.(*gate.PolicyGatekeeper); alreadyWrapped {
		return gatekeeper
	}
	s.mu.RLock()
	managerPolicy := s.reviewPolicy
	workerPolicy := s.workerReviewPolicy
	s.mu.RUnlock()
	return gate.NewPolicyGatekeeper(s.logger, s.workspaceManager, s.workspaceService, managerPolicy, workerPolicy, gatekeeper)
}

func (s *ChatSession) SetReviewPolicy(policy gate.ContextReviewPolicy) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if policy == nil {
		policy = gate.NewTokenThresholdPolicy()
	}
	s.reviewPolicy = policy
}

func (s *ChatSession) SetWorkerReviewPolicy(policy gate.ContextReviewPolicy) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if policy == nil {
		policy = gate.NewTokenThresholdPolicy()
	}
	s.workerReviewPolicy = policy
}

func (s *ChatSession) WorkerReviewPolicy() gate.ContextReviewPolicy {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.workerReviewPolicy == nil {
		return gate.NewTokenThresholdPolicy()
	}
	return s.workerReviewPolicy
}

func (s *ChatSession) EvictSubGraph(branch string) {
	if s.subGraphs != nil {
		s.subGraphs.Evict(branch)
	}
}

func (s *ChatSession) GetActiveAddress() *thinkgraph.ChatAddress {
	addr, err := s.subGraphs.ResolveBranch(s.ActiveBranch())
	if err != nil {
		if s.logger != nil {
			s.logger.Error("failed resolving active chat address", "chat_id", s.ChatID, "error", err)
		}
		return nil
	}
	return addr
}

func (s *ChatSession) GetSystemAddress() *thinkgraph.ChatAddress {
	addr, err := s.subGraphs.SystemAddress()
	if err != nil {
		if s.logger != nil {
			s.logger.Error("failed resolving system chat address", "chat_id", s.ChatID, "error", err)
		}
		return nil
	}
	return addr
}

func (s *ChatSession) GetGraphData(ctx context.Context) (*thinkgraph.GraphData, error) {
	address, err := s.subGraphs.ResolveBranch(s.ActiveBranch())
	if err != nil {
		return nil, fmt.Errorf("resolving active address for graph data: %w", err)
	}

	s.mu.RLock()
	activeThinkState := s.Meta.ActiveThinkState
	digestionHorizon := s.Meta.DigestionHorizon
	s.mu.RUnlock()

	thinkState, ok := s.registry.GetThinkState(activeThinkState)
	if !ok && s.logger != nil {
		s.logger.WarnContext(ctx, "failed resolving think state for graph data", "thinkState", activeThinkState)
	}

	_, graphData, err := s.bundleAssembler.Assemble(ctx, address, digestionHorizon, uuid.Nil(), activeThinkState, thinkState)
	return graphData, err
}

func (s *ChatSession) FindOrphanedFlow(ctx context.Context, timeline []thinkgraph.Node) (*OrphanedFlow, bool) {
	if s == nil || s.orphanRecoverer == nil {
		return nil, false
	}
	return s.orphanRecoverer.Find(ctx, timeline)
}

func (s *ChatSession) RecoverOrphanedFlow(
	ctx context.Context,
	orphan *OrphanedFlow,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
) error {
	if s == nil || s.orphanRecoverer == nil {
		return nil
	}
	return s.orphanRecoverer.Recover(ctx, s.GetActiveAddress(), orphan, sink, gatekeeper)
}

func (s *ChatSession) resolveEffectiveRegistry(address *thinkgraph.ChatAddress) *config.Registry {
	if s.registry == nil {
		return nil
	}
	if s.workspaceService != nil && address != nil {
		if resolved, err := s.registry.ResolveForChat(s.workspaceService.WorkspaceRoot(), address.ProjectID, address.ChatID); err == nil && resolved != nil {
			return resolved
		}
	}
	return s.registry
}

func (s *ChatSession) activeThinkStateHasChatRole(address *thinkgraph.ChatAddress) bool {
	effective := s.resolveEffectiveRegistry(address)
	if effective == nil {
		return false
	}
	cfg, ok := effective.GetConfig(s.ActiveThinkState())
	return ok && cfg.HasChatRole()
}

func (s *ChatSession) resolveChallengePolicy(address *thinkgraph.ChatAddress) (autoBeforeReview bool, retention string) {
	effective := s.resolveEffectiveRegistry(address)
	if effective == nil {
		return false, ""
	}
	ts, ok := effective.GetThinkState(s.ActiveThinkState())
	if !ok || thinkstate.ResolveChallenger(ts) == nil {
		return false, ""
	}

	chalCfg := ts.Config().Challenge
	trigger := chalCfg.DefaultTrigger
	if trigger == "" {
		trigger = thinkstate.ChallengeTriggerOnDemand
	}
	ret := chalCfg.DefaultRetention
	if ret == "" {
		ret = thinkstate.ChallengeRetentionKeepOnFix
	}

	if s.workspaceManager != nil && s.SpaceID != "" {
		if settings, err := s.workspaceManager.GetSpaceSettings(s.SpaceID); err == nil {
			if overrideTrig := thinkstate.NormalizeChallengeTrigger(thinkstate.ChallengeTrigger(settings.ChallengeTrigger)); overrideTrig != "" {
				trigger = overrideTrig
			}
			if overrideRet := thinkstate.NormalizeChallengeRetention(thinkstate.ChallengeRetention(settings.ChallengeRetention)); overrideRet != "" {
				ret = overrideRet
			}
		}
	}

	return trigger == thinkstate.ChallengeTriggerAutoBeforeReview, string(ret)
}

func (s *ChatSession) RunTurn(ctx context.Context, promptText string, sink gate.EventSink, gatekeeper gate.Gatekeeper, emitter telemetry.Emitter) error {
	return s.RunTurnWithOptions(ctx, promptText, TurnOptions{}, sink, gatekeeper, emitter)
}

func (s *ChatSession) RunTurnWithOptions(ctx context.Context, promptText string, opts TurnOptions, sink gate.EventSink, gatekeeper gate.Gatekeeper, emitter telemetry.Emitter) error {
	address, err := s.subGraphs.ResolveBranch(s.ActiveBranch())
	if err != nil {
		return fmt.Errorf("resolving active address for turn: %w", err)
	}

	s.clearRecentFailedPrompts(ctx, address, sink)

	initialReg := s.resolveEffectiveRegistry(address)
	var slashReg *flows.SlashRegistry
	if initialReg != nil {
		slashReg = initialReg.SlashRegistryForThinkState(s.ActiveThinkState())
	}

	prep := prepareTurnPrompt(slashReg, promptText, opts)

	if err := s.workspaceService.AppendUserPromptWithMeta(ctx, address, prep.persistedPrompt, prep.promptMeta); err != nil {
		if s.logger != nil {
			s.logger.ErrorContext(ctx, "failed appending user prompt to ledger", "chat_id", s.ChatID, "error", err)
		}
		return fmt.Errorf("appending user prompt: %w", err)
	}

	traversalEngine := thinkgraph.NewTraversalEngine(s.workspaceManager.GraphRepository())
	timeline, _, _, err := traversalEngine.GetTimelinePage(ctx, address, "", 1)
	if err != nil {
		return fmt.Errorf("querying catalyst prompt from graph: %w", err)
	}
	if len(timeline) == 0 {
		return fmt.Errorf("catalyst prompt not found on graph timeline after append")
	}

	if sink != nil {
		sink.StreamGraphEvent(address, timeline[0])
	}
	catalystID := timeline[0].ID

	return s.executeTurnOnCatalyst(ctx, address, catalystID, prep.cleanPrompt, prep.persistedPrompt, prep.effectiveOpts, sink, gatekeeper, emitter)
}

func (s *ChatSession) RetryTurn(
	ctx context.Context,
	catalystID uuid.UUID,
	opts TurnOptions,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
	emitter telemetry.Emitter,
) error {
	address, err := s.subGraphs.ResolveBranch(s.ActiveBranch())
	if err != nil {
		return fmt.Errorf("resolving active address for retry: %w", err)
	}
	if s.workspaceManager == nil || s.workspaceManager.GraphRepository() == nil {
		return fmt.Errorf("graph repository unavailable for retry")
	}

	nodes, err := s.workspaceManager.GraphRepository().GetNodes(ctx, address, []string{catalystID.String()})
	if err != nil {
		return fmt.Errorf("loading target prompt %s for retry: %w", catalystID, err)
	}
	if len(nodes) == 0 {
		return fmt.Errorf("target prompt %s not found on active graph", catalystID)
	}
	targetNode := nodes[0]
	if targetNode.Type != thinkgraph.EventPrompt {
		return fmt.Errorf("cannot retry non-prompt event %s (type=%s)", catalystID, targetNode.Type)
	}

	if targetNode.Metadata["delivery_status"] != "" || targetNode.Metadata["delivery_error"] != "" {
		s.setPromptDeliveryMetadata(ctx, address, catalystID, "", "", sink)
	}

	initialReg := s.resolveEffectiveRegistry(address)
	var slashReg *flows.SlashRegistry
	if initialReg != nil {
		slashReg = initialReg.SlashRegistryForThinkState(s.ActiveThinkState())
	}

	cleanPrompt, effectiveOpts := applySlashCommandFromRegistry(slashReg, targetNode.Content, opts)
	cleanPrompt = composePromptWithAdditionalContext(cleanPrompt, effectiveOpts.AdditionalContext)

	return s.executeTurnOnCatalyst(ctx, address, catalystID, cleanPrompt, targetNode.Content, effectiveOpts, sink, gatekeeper, emitter)
}

func (s *ChatSession) executeTurnOnCatalyst(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	catalystID uuid.UUID,
	cleanPrompt string,
	persistedPrompt string,
	effectiveOpts TurnOptions,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
	emitter telemetry.Emitter,
) error {
	if s.workspaceManager != nil && s.SpaceID != "" {
		if settings, sErr := s.workspaceManager.GetSpaceSettings(s.SpaceID); sErr == nil && settings.LLMFallback.Disabled {
			ctx = turn.WithFallbackDisabled(ctx, true)
		}
	}

	effectiveGatekeeper := s.WrapPolicyGatekeeper(gatekeeper)
	turnID := uuid.NewV7()

	const maxTransitions = 5
	for transitionHop := 0; transitionHop < maxTransitions; transitionHop++ {
		effectiveReg := s.resolveEffectiveRegistry(address)
		var flowResolver flows.FlowResolver
		if effectiveReg != nil {
			flowResolver = effectiveReg.ResolveFlow
		}

		hasChatRole := s.activeThinkStateHasChatRole(address)
		autoChallenge, challengeRetention := s.resolveChallengePolicy(address)

		convFlow := flows.NewConversationalFlow(
			s.turnFactory.ResolveDelegateFlowWithRegistry(effectiveReg),
			flowResolver,
		).WithChatRole(hasChatRole)
		runner := s.turnFactory.NewRunner(address, nil, nil, nil, sink, effectiveGatekeeper)
		summary := cleanPrompt
		if summary == "" {
			summary = persistedPrompt
		}
		execCtx := &flows.ExecutionContext{
			ParentAddress: address,
			TurnID:        turnID,
			CatalystID:    catalystID,
			FlowContext: flows.FlowContext{
				SpaceID:     s.SpaceID,
				FlowSummary: summary,
			},
			Emitter:       emitter,
			EmitLifecycle: false,
		}

		res, runErr := runner.Run(ctx, convFlow, execCtx, flows.FlowState{
			Prompt:                    cleanPrompt,
			RoleOverride:              effectiveOpts.RoleOverride,
			FlowOverride:              effectiveOpts.FlowOverride,
			AdditionalContext:         effectiveOpts.AdditionalContext,
			AutoChallengeBeforeReview: autoChallenge,
			ChallengeRetention:        challengeRetention,
		})
		if runErr != nil {
			s.recordTurnFailure(ctx, address, catalystID, runErr, sink)
			return runErr
		}

		if res.State.LastStep != nil && res.State.LastStep.YieldedKind == "transition" {
			transSig, ok := res.State.LastStep.YieldedData.(*signals.SignalTransition)
			if !ok {
				return fmt.Errorf("unexpected transition payload type %T", res.State.LastStep.YieldedData)
			}
			if _, sysErr := s.systemEngine.Execute(ctx, address, turnID, catalystID, transSig, sink, effectiveGatekeeper, emitter); sysErr != nil {
				return sysErr
			}
			continue
		}

		return nil
	}

	return fmt.Errorf("turn exceeded maximum thinkstate transitions (%d)", maxTransitions)
}

func (s *ChatSession) CanChallenge(address *thinkgraph.ChatAddress) bool {
	effective := s.resolveEffectiveRegistry(address)
	if effective == nil {
		return false
	}
	ts, ok := effective.GetThinkState(s.ActiveThinkState())
	if !ok || thinkstate.ResolveChallenger(ts) == nil {
		return false
	}
	if s.workspaceManager != nil && s.SpaceID != "" {
		if settings, err := s.workspaceManager.GetSpaceSettings(s.SpaceID); err == nil {
			if thinkstate.NormalizeChallengeTrigger(thinkstate.ChallengeTrigger(settings.ChallengeTrigger)) == thinkstate.ChallengeTriggerOff {
				return false
			}
		}
	}
	return ts.Config().Challenge.DefaultTrigger != thinkstate.ChallengeTriggerOff
}

func (s *ChatSession) flushMetaLocked() error {
	activeThinkState := s.Meta.ActiveThinkState
	initializedThinkStates := s.Meta.InitializedThinkStates
	digestionHorizon := s.Meta.DigestionHorizon
	evaluationHorizon := s.Meta.EvaluationHorizon
	branchGraphIDs := make(map[string]string, len(s.Meta.BranchGraphIDs))
	for k, v := range s.Meta.BranchGraphIDs {
		branchGraphIDs[k] = v
	}

	return s.workspaceManager.UpdateChatMeta(s.SpaceID, s.ChatID, func(m *thinkspace.ChatMeta) {
		m.ActiveThinkState = activeThinkState
		m.InitializedThinkStates = initializedThinkStates
		m.DigestionHorizon = digestionHorizon
		m.EvaluationHorizon = evaluationHorizon
		m.BranchGraphIDs = branchGraphIDs
	})
}
