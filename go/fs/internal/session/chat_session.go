package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// TurnOptions configures explicit turn-level role/flow overrides and shortcut context notes.
type TurnOptions struct {
	FlowOverride      string
	RoleOverride      string
	AdditionalContext string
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
	bundleAssembler    *turn.BundleAssembler
	subGraphs          *SubGraphResolver
	turnFactory        *TurnRunnerFactory
	systemEngine       *SystemEngine
	reviewPolicy       turn.ContextReviewPolicy
	workerReviewPolicy turn.ContextReviewPolicy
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

	session := &ChatSession{
		SpaceID:            spaceID,
		ChatID:             chatID,
		Meta:               meta,
		logger:             logger,
		registry:           registry,
		workspaceManager:   workspaceManager,
		workspaceService:   workspaceService,
		reviewPolicy:       turn.NewTokenThresholdPolicy(),
		workerReviewPolicy: turn.NewTokenThresholdPolicy(),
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

	assembler := turn.NewBundleAssembler(
		logger,
		workspaceManager.GraphRepository(),
		thinkgraph.NewContextProjecter(),
		registry,
		workspaceService.WorkspaceRoot(),
	)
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

// AllowGuidedEpic implements turn.SessionState, checking SpaceSettings.AllowGuidedEpic (true by default).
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

// AllowAgenticEpic implements turn.SessionState, checking SpaceSettings.AllowAgenticEpic (false by default).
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

func (s *ChatSession) WrapPolicyGatekeeper(gatekeeper turn.Gatekeeper) turn.Gatekeeper {
	if gatekeeper == nil {
		return nil
	}
	if _, alreadyWrapped := gatekeeper.(*turn.PolicyGatekeeper); alreadyWrapped {
		return gatekeeper
	}
	s.mu.RLock()
	managerPolicy := s.reviewPolicy
	workerPolicy := s.workerReviewPolicy
	s.mu.RUnlock()
	return turn.NewPolicyGatekeeper(s.logger, s.workspaceManager, s.workspaceService, managerPolicy, workerPolicy, gatekeeper)
}

func (s *ChatSession) SetReviewPolicy(policy turn.ContextReviewPolicy) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if policy == nil {
		policy = turn.NewTokenThresholdPolicy()
	}
	s.reviewPolicy = policy
}

func (s *ChatSession) SetWorkerReviewPolicy(policy turn.ContextReviewPolicy) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if policy == nil {
		policy = turn.NewTokenThresholdPolicy()
	}
	s.workerReviewPolicy = policy
}

func (s *ChatSession) WorkerReviewPolicy() turn.ContextReviewPolicy {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.workerReviewPolicy == nil {
		return turn.NewTokenThresholdPolicy()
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

// resolveChallengePolicy determines whether adversarial testing should auto-run before final review
// and which retention policy applies, strictly returning (false, "") when the active ThinkState
// does not implement thinkstate.Challenger (preserving ThinkState neutrality).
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

func parseSlashCommandOverride(promptText string, opts TurnOptions) (cleanPrompt string, effectiveOpts TurnOptions) {
	effectiveOpts = opts
	trimmed := strings.TrimSpace(promptText)
	if effectiveOpts.FlowOverride == "" {
		switch {
		case trimmed == "/epic":
			effectiveOpts.FlowOverride = "epic"
			return "", effectiveOpts
		case strings.HasPrefix(trimmed, "/epic "):
			effectiveOpts.FlowOverride = "epic"
			return strings.TrimSpace(strings.TrimPrefix(trimmed, "/epic ")), effectiveOpts
		case trimmed == "/guided":
			effectiveOpts.FlowOverride = "guided_epic"
			return "", effectiveOpts
		case strings.HasPrefix(trimmed, "/guided "):
			effectiveOpts.FlowOverride = "guided_epic"
			return strings.TrimSpace(strings.TrimPrefix(trimmed, "/guided ")), effectiveOpts
		}
	}
	if effectiveOpts.RoleOverride == "" {
		switch {
		case strings.HasPrefix(trimmed, "/architect "):
			effectiveOpts.RoleOverride = "manager"
			return strings.TrimSpace(strings.TrimPrefix(trimmed, "/architect ")), effectiveOpts
		case strings.HasPrefix(trimmed, "/plan "):
			effectiveOpts.RoleOverride = "manager"
			return strings.TrimSpace(strings.TrimPrefix(trimmed, "/plan ")), effectiveOpts
		}
	}
	return promptText, effectiveOpts
}

func composePromptWithAdditionalContext(base string, additional string) string {
	extra := strings.TrimSpace(additional)
	if extra == "" {
		return base
	}
	if strings.TrimSpace(base) == "" {
		return extra
	}
	return fmt.Sprintf("%s\n\nAdditional Context:\n%s", strings.TrimSpace(base), extra)
}

func (s *ChatSession) RunTurn(ctx context.Context, promptText string, sink turn.EventSink, gatekeeper turn.Gatekeeper, emitter telemetry.Emitter) error {
	return s.RunTurnWithOptions(ctx, promptText, TurnOptions{}, sink, gatekeeper, emitter)
}

func (s *ChatSession) RunTurnWithOptions(ctx context.Context, promptText string, opts TurnOptions, sink turn.EventSink, gatekeeper turn.Gatekeeper, emitter telemetry.Emitter) error {
	address, err := s.subGraphs.ResolveBranch(s.ActiveBranch())
	if err != nil {
		return fmt.Errorf("resolving active address for turn: %w", err)
	}

	cleanPrompt, effectiveOpts := parseSlashCommandOverride(promptText, opts)
	cleanPrompt = composePromptWithAdditionalContext(cleanPrompt, effectiveOpts.AdditionalContext)

	persistedPrompt := composePromptWithAdditionalContext(promptText, effectiveOpts.AdditionalContext)
	if strings.TrimSpace(persistedPrompt) == "" && effectiveOpts.FlowOverride != "" {
		persistedPrompt = "/" + effectiveOpts.FlowOverride
	}

	if err := s.workspaceService.AppendUserPrompt(ctx, address, persistedPrompt); err != nil {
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

	effectiveGatekeeper := s.WrapPolicyGatekeeper(gatekeeper)
	turnID := uuid.NewV7()

	var flowResolver flows.FlowResolver
	if s.registry != nil {
		flowResolver = s.registry.ResolveFlow
	}

	const maxTransitions = 5
	for transitionHop := 0; transitionHop < maxTransitions; transitionHop++ {
		hasChatRole := s.activeThinkStateHasChatRole(address)
		autoChallenge, challengeRetention := s.resolveChallengePolicy(address)

		convFlow := flows.NewConversationalFlow(s.turnFactory.ResolveDelegateFlow(), flowResolver).WithChatRole(hasChatRole)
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

// CanChallenge implements turn.ChallengeCapabilityProvider, returning true only when the active
// ThinkState implements thinkstate.Challenger and has Challenge.Enabled=true (and SpaceSettings != "off").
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
