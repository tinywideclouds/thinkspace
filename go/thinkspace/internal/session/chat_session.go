package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/router"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// TurnOptions configures explicit turn-level role/flow/strategy/model overrides, shortcut context notes, and bang-attached context sources.
type TurnOptions struct {
	FlowOverride      string
	RoleOverride      string
	ContextStrategy   string
	ModelOverride     string
	ThinkingOverride  string
	AdditionalContext string
	ContextSources    []cognition.ContextSource
}

// AsideRejoinResult summarizes the graph artifacts created when closing an Aside diamond.
type AsideRejoinResult struct {
	JoinNodeID   uuid.UUID
	JoinedBranch string
	ParentBranch string
	ForkPoint    uuid.UUID
	TipNodeID    uuid.UUID
	Mode         thinkgraph.BranchJoinMode
	Digests      []thinkgraph.DigestMeta
}

type primaryTurnActivityChecker interface {
	IsTurnActive() bool
}

type asideGatekeeperWrapper struct {
	delegate    gate.Gatekeeper
	rawDelegate gate.Gatekeeper
}

func newAsideGatekeeper(wrapped, raw gate.Gatekeeper) gate.Gatekeeper {
	return asideGatekeeperWrapper{
		delegate:    wrapped,
		rawDelegate: raw,
	}
}

func (g asideGatekeeperWrapper) ConfirmTransition(string, string) bool { return false }

func (g asideGatekeeperWrapper) ChooseNextStep() (flows.FlowStrategy, bool) {
	return flows.StrategySkip, false
}

func (g asideGatekeeperWrapper) ReviewCandidateRoster(string, []gate.CandidateReviewOption) gate.CandidateReviewSelection {
	return gate.CandidateReviewSelection{Accepted: false}
}

func (g asideGatekeeperWrapper) ReviewContext(tc gate.TurnContext) gate.ContextApprovalDecision {
	if g.delegate == nil {
		return gate.ContextApprovalDecision{Approved: true}
	}
	if checker, ok := g.rawDelegate.(primaryTurnActivityChecker); ok && checker.IsTurnActive() {
		return gate.ContextApprovalDecision{Approved: true}
	}
	return g.delegate.ReviewContext(tc)
}

func (g asideGatekeeperWrapper) ResolveModelFallback(req gate.ModelFallbackRequest) gate.ModelFallbackDecision {
	if checker, ok := g.rawDelegate.(primaryTurnActivityChecker); ok && checker.IsTurnActive() {
		if strings.TrimSpace(req.FallbackModel) != "" {
			return gate.ModelFallbackDecision{Action: gate.ModelFallbackUseFallback}
		}
		return gate.ModelFallbackDecision{Action: gate.ModelFallbackCancel}
	}
	if fb, ok := g.delegate.(gate.ModelFallbackGatekeeper); ok {
		return fb.ResolveModelFallback(req)
	}
	if fb, ok := g.rawDelegate.(gate.ModelFallbackGatekeeper); ok {
		return fb.ResolveModelFallback(req)
	}
	return gate.ModelFallbackDecision{Action: gate.ModelFallbackCancel}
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
	digestManager      *DigestManager
	sessionDigestor    *SessionDigestor
	tagCoordinator     *TagCoordinator
	subGraphs          *SubGraphResolver
	turnFactory        *TurnRunnerFactory
	systemEngine       *SystemEngine
	orphanRecoverer    *OrphanRecoverer
	activator          *SessionActivator
	auditor            *TurnAuditor
	brancher           *SessionBrancher
	broadcaster        *topology.Broadcaster
	reviewPolicy       gate.ContextReviewPolicy
	workerReviewPolicy gate.ContextReviewPolicy
	containerInspector thinkspace.ContainerInspector
	turnRouterOverride router.TurnRouter
	warmPrefixes       map[string]router.WarmPrefixHint
	inFlightTurns      atomic.Int32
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

	rootID := meta.EffectiveSourceRoot()
	workspaceService := workspaceManager.GetServiceForRoot(spaceID, rootID)
	broadcaster := topology.NewBroadcasterFromService(logger, workspaceService)
	graphRepo := workspaceManager.GraphRepository()

	session := &ChatSession{
		SpaceID:            spaceID,
		ChatID:             chatID,
		Meta:               meta,
		logger:             logger,
		registry:           registry,
		workspaceManager:   workspaceManager,
		workspaceService:   workspaceService,
		digestManager:      digestManager,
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

	session.auditor = NewTurnAuditor(
		logger,
		graphRepo,
		broadcaster,
		session.GetSystemAddress,
		session.ActiveThinkState,
	)
	session.brancher = NewSessionBrancher(
		logger,
		spaceID,
		chatID,
		session,
		registry,
		workspaceService,
		graphRepo,
		digestManager,
		resolver,
		broadcaster,
	)

	address, err := resolver.ResolveBranch(meta.ActiveBranch)
	if err != nil {
		return nil, fmt.Errorf("resolving active chat address: %w", err)
	}
	if !chatLedgerDirectoriesExist(workspaceService.WorkspaceRoot(), spaceID, chatID) {
		if err := workspaceService.InitializeChat(ctx, address); err != nil {
			return nil, fmt.Errorf("initializing chat boundaries: %w", err)
		}
	}

	var sessionDigestor *SessionDigestor
	if digestManager != nil {
		sessionDigestor = digestManager.ForSession(session, registry, workspaceService)
	}
	session.sessionDigestor = sessionDigestor
	session.tagCoordinator = NewTagCoordinator(
		spaceID,
		chatID,
		session,
		sessionDigestor,
		broadcaster,
	)

	assembler := bundle.NewBundleAssemblerWithWorkspaceFS(
		logger,
		graphRepo,
		thinkgraph.NewContextProjecter(),
		registry,
		workspaceService.WorkspaceRoot(),
		workspaceService.WorkspaceFS,
	)
	assembler.SetRootThinkStatesResolver(func(projectID string) []string {
		st, stateErr := workspaceManager.GetSpaceState(projectID)
		if stateErr != nil {
			if logger != nil && !errors.Is(stateErr, os.ErrNotExist) {
				logger.Warn("failed loading space state for bundle mapbook assembly", "space_id", projectID, "root_id", rootID, "error", stateErr)
			}
			return nil
		}
		return st.EffectiveRoot(rootID).ThinkStates
	})
	assembler.SetActiveSourceRoot(rootID)
	assembler.SetVirtualRegistry(workspaceManager.VirtualRegistry())
	assembler.SetSourceResolver(workspaceManager.SourceResolver(spaceID, rootID))
	session.bundleAssembler = assembler

	session.activator = NewSessionActivator(
		logger,
		spaceID,
		chatID,
		session,
		registry,
		workspaceService,
		graphRepo,
		assembler,
		session.orphanRecoverer,
	)

	turnExecutor := turn.NewTurnExecutor(logger, modelClient, workspaceService)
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
	session.orphanRecoverer.SetResumeExecutor(session.executeInterruptedFlowResume)

	return session, nil
}

func (s *ChatSession) GetGraphDataForBranch(ctx context.Context, branch string) (*thinkgraph.GraphData, error) {
	address, err := s.subGraphs.ResolveBranch(branch)
	if err != nil {
		return nil, fmt.Errorf("resolving address for graph data (%s): %w", branch, err)
	}

	activeThinkState := s.ActiveThinkState()
	focusDepth := 3
	if effectiveReg := s.resolveEffectiveRegistry(address); effectiveReg != nil {
		if cfg, ok := effectiveReg.GetConfig(activeThinkState); ok && cfg.Memory.FocusDepth > 0 {
			focusDepth = cfg.Memory.FocusDepth
		}
	}

	return s.bundleAssembler.ProjectGraphData(ctx, address, uuid.Nil(), focusDepth)
}

// DigestionHorizon computes the active branch's current digestion horizon directly from persisted graph digests.
func (s *ChatSession) DigestionHorizon(ctx context.Context) uuid.UUID {
	if s == nil {
		return uuid.Nil()
	}
	if gd, err := s.GetGraphData(ctx); err == nil && gd != nil {
		return gd.TagState.DigestionHorizonEvent
	}
	return uuid.Nil()
}

// TagWarmTurns computes the remaining `/tag warm` turns on the active branch directly from the graph timeline.
func (s *ChatSession) TagWarmTurns(ctx context.Context) int {
	if s == nil {
		return 0
	}
	if gd, err := s.GetGraphData(ctx); err == nil && gd != nil {
		return gd.TagState.WarmTurnsRemaining
	}
	return 0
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
	s.inFlightTurns.Add(1)
	defer s.inFlightTurns.Add(-1)

	if s.workspaceManager != nil && s.SpaceID != "" {
		if settings, sErr := s.workspaceManager.GetSpaceSettings(s.SpaceID); sErr == nil && settings.LLMFallback.Disabled {
			ctx = turn.WithFallbackDisabled(ctx, true)
		}
	}

	isAside := address != nil && thinkgraph.IsAsideSubGraph(address.SubGraph.Name)
	wrappedGatekeeper := s.WrapPolicyGatekeeper(gatekeeper)
	effectiveGatekeeper := wrappedGatekeeper
	if isAside {
		effectiveGatekeeper = newAsideGatekeeper(wrappedGatekeeper, gatekeeper)
	}

	currentPrompt := cleanPrompt

	const maxTransitions = 5
	for transitionHop := 0; transitionHop < maxTransitions; transitionHop++ {
		turnID := uuid.NewV7()
		effectiveReg := s.resolveEffectiveRegistry(address)
		hopCtx := thinkstate.WithVerifyLevel(ctx, s.effectiveVerifyLevel(effectiveReg))

		var flowResolver flows.FlowResolver
		if effectiveReg != nil && !isAside {
			flowResolver = effectiveReg.ResolveFlow
		}

		hasChatRole := s.activeThinkStateHasChatRole(address)
		autoChallenge, challengeRetention := false, ""
		if !isAside {
			autoChallenge, challengeRetention = s.resolveChallengePolicy(address)
		}

		var delegateFlow flows.Flow
		if !isAside {
			delegateFlow = s.turnFactory.ResolveDelegateFlowWithRegistry(effectiveReg)
		}

		convFlow := flows.NewConversationalFlow(
			delegateFlow,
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

		roleOverride := effectiveOpts.RoleOverride
		flowOverride := effectiveOpts.FlowOverride
		var routedIntention, routerMode, routingReason string
		var cacheAffinityHit bool

		if isAside {
			flowOverride = ""
			if hasChatRole {
				roleOverride = "chat"
			} else {
				roleOverride = "manager"
			}
		} else if hasExplicitManualTurnOverrides(effectiveOpts) {
			routerMode = router.ModeManual
		} else {
			activeRouter := s.resolveTurnRouter(effectiveReg)
			if activeRouter != nil && activeRouter.Mode() != router.ModeOff {
				var modelsCfg config.ModelsConfig
				if effectiveReg != nil {
					modelsCfg = effectiveReg.ModelsConfig()
				}
				var branchName string
				if address != nil {
					branchName = address.SubGraph.Name
				}
				dec := activeRouter.Route(hopCtx, router.RouteRequest{
					Prompt:         currentPrompt,
					ThinkState:     s.ActiveThinkState(),
					HasChatRole:    hasChatRole,
					ContextSources: effectiveOpts.ContextSources,
					Models:         modelsCfg,
					LastTurn:       s.warmPrefixForBranch(branchName),
				})
				routedIntention = dec.Intention
				routerMode = dec.RouterMode
				routingReason = dec.Reason
				cacheAffinityHit = dec.CacheAffinityHit
				if roleOverride == "" && dec.Role != "" {
					roleOverride = dec.Role
				}
			}
		}

		res, runErr := runner.Run(hopCtx, convFlow, execCtx, flows.FlowState{
			Prompt:                    currentPrompt,
			RoleOverride:              roleOverride,
			FlowOverride:              flowOverride,
			ContextStrategy:           effectiveOpts.ContextStrategy,
			ModelOverride:             effectiveOpts.ModelOverride,
			ThinkingOverride:          effectiveOpts.ThinkingOverride,
			RoutedIntention:           routedIntention,
			RouterMode:                routerMode,
			RoutingReason:             routingReason,
			CacheAffinityHit:          cacheAffinityHit,
			AdditionalContext:         effectiveOpts.AdditionalContext,
			AutoChallengeBeforeReview: autoChallenge,
			ChallengeRetention:        challengeRetention,
		})
		if runErr != nil {
			s.auditor.RecordTurnFailure(ctx, address, catalystID, runErr, sink)
			return runErr
		}

		if !isAside && res.State.LastStep != nil && res.State.LastStep.YieldedKind == "transition" {
			transSig, ok := res.State.LastStep.YieldedData.(*signals.SignalTransition)
			if !ok {
				return fmt.Errorf("unexpected transition payload type %T", res.State.LastStep.YieldedData)
			}
			proposalNodeID := res.State.LastStep.NodeID
			if proposalNodeID == uuid.Nil() {
				proposalNodeID = turnID
			}
			if _, sysErr := s.systemEngine.Execute(ctx, address, proposalNodeID, catalystID, transSig, sink, effectiveGatekeeper, emitter); sysErr != nil {
				return sysErr
			}
			if transSig.PendingDispatch != nil {
				dispRes, postReg, dispErr := s.executePendingDispatchAfterTransition(
					ctx,
					address,
					proposalNodeID,
					catalystID,
					cleanPrompt,
					persistedPrompt,
					transSig.PendingDispatch,
					sink,
					effectiveGatekeeper,
					emitter,
				)
				if dispErr != nil {
					s.auditor.RecordTurnFailure(ctx, address, catalystID, dispErr, sink)
					return dispErr
				}
				if !dispRes.State.Aborted {
					s.triggerPostTurnDigestion(ctx, address, postReg)
				}
				return nil
			}

			effectiveOpts.RoleOverride = "manager"
			if escNote := extractEscalationContextNote(res.State); escNote != "" && !strings.Contains(currentPrompt, escNote) {
				effectiveOpts.AdditionalContext = composePromptWithAdditionalContext(effectiveOpts.AdditionalContext, escNote)
				currentPrompt = composePromptWithAdditionalContext(cleanPrompt, effectiveOpts.AdditionalContext)
			}
			continue
		}

		if !isAside && !res.State.Aborted {
			s.recordCompletedTurnWarmPrefix(address, res)
			s.triggerPostTurnDigestion(ctx, address, effectiveReg)
		}

		return nil
	}

	return fmt.Errorf("turn exceeded maximum thinkstate transitions (%d)", maxTransitions)
}

func (s *ChatSession) ApplyWarmFocusUpdate(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	update tools.FocusTagsUpdate,
	sink gate.EventSink,
) error {
	if s == nil || s.tagCoordinator == nil {
		return nil
	}
	return s.tagCoordinator.ApplyWarmFocusUpdate(ctx, address, update, sink)
}

func (s *ChatSession) flushMetaLocked() error {
	activeBranch := s.Meta.ActiveBranch
	if activeBranch == "" {
		activeBranch = thinkgraph.MainSubGraphName
	}
	sourceRoot := s.Meta.SourceRoot
	activeThinkState := s.Meta.ActiveThinkState
	initializedThinkStates := s.Meta.InitializedThinkStates
	branchGraphIDs := make(map[string]string, len(s.Meta.BranchGraphIDs))
	for k, v := range s.Meta.BranchGraphIDs {
		branchGraphIDs[k] = v
	}

	return s.workspaceManager.UpdateChatMeta(s.SpaceID, s.ChatID, func(m *thinkspace.ChatMeta) {
		if sourceRoot != "" {
			m.SourceRoot = sourceRoot
		}
		m.ActiveBranch = activeBranch
		m.ActiveThinkState = activeThinkState
		m.InitializedThinkStates = initializedThinkStates
		m.BranchGraphIDs = branchGraphIDs
	})
}

func chatLedgerDirectoriesExist(workspaceRoot, spaceID, chatID string) bool {
	if strings.TrimSpace(workspaceRoot) == "" || strings.TrimSpace(spaceID) == "" || strings.TrimSpace(chatID) == "" {
		return false
	}
	logsDir := filepath.Join(workspaceRoot, spaceID, "chats", chatID, "ledger", "logs")
	info, err := os.Stat(logsDir)
	return err == nil && info.IsDir()
}

func (s *ChatSession) Activate(
	ctx context.Context,
	opts ActivationOptions,
	emitter telemetry.Emitter,
) (ActivationSnapshot, error) {
	if s == nil || s.activator == nil {
		return ActivationSnapshot{}, fmt.Errorf("chat session activator is not initialized")
	}
	return s.activator.Activate(ctx, opts, emitter)
}

func (s *ChatSession) SetDigestionRunner(launchFn func(func())) {
	if s != nil && s.sessionDigestor != nil {
		s.sessionDigestor.SetRunner(launchFn)
	}
}

func (s *ChatSession) SetContainerInspector(inspector thinkspace.ContainerInspector) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.containerInspector = inspector
	s.mu.Unlock()
}

func (s *ChatSession) ContainerInspector() thinkspace.ContainerInspector {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.containerInspector
}

// SourceRoot returns the SourceRoot ID bound to this ChatSession (defaulting to "main").
func (s *ChatSession) SourceRoot() string {
	if s == nil {
		return thinkspace.DefaultSourceRootID
	}
	s.mu.RLock()
	rootID := s.Meta.EffectiveSourceRoot()
	s.mu.RUnlock()
	if rootID != "" {
		return rootID
	}
	if s.workspaceService != nil {
		return s.workspaceService.SourceRoot()
	}
	return thinkspace.DefaultSourceRootID
}

// Deprecated: RepoMounts is superseded by SourceRoots on SpaceState.
func (s *ChatSession) RepoMounts() []workbench.RepoMount {
	if s == nil || s.workspaceManager == nil || s.SpaceID == "" {
		return nil
	}
	repos, err := s.workspaceManager.ListRepos(s.SpaceID)
	if err != nil {
		if s.logger != nil && !errors.Is(err, os.ErrNotExist) {
			s.logger.Warn("failed listing repos on session", "space_id", s.SpaceID, "error", err)
		}
		return nil
	}
	return repos
}

func (s *ChatSession) ChallengeRetention() thinkstate.ChallengeRetention {
	if s == nil || s.workspaceManager == nil || s.SpaceID == "" {
		return ""
	}
	settings, err := s.workspaceManager.GetSpaceSettings(s.SpaceID)
	if err != nil {
		if s.logger != nil && !errors.Is(err, os.ErrNotExist) {
			s.logger.Warn("failed loading space settings for ChallengeRetention", "space_id", s.SpaceID, "error", err)
		}
		return ""
	}
	return thinkstate.NormalizeChallengeRetention(thinkstate.ChallengeRetention(settings.ChallengeRetention))
}

func (s *ChatSession) Mu() *sync.RWMutex {
	return &s.mu
}

func (s *ChatSession) ActiveThinkState() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Meta.ActiveThinkState
}

func (s *ChatSession) ActiveBranch() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.Meta.ActiveBranch == "" {
		return thinkgraph.MainSubGraphName
	}
	return s.Meta.ActiveBranch
}

func (s *ChatSession) SetActiveBranch(branch string) error {
	target := strings.TrimSpace(branch)
	if target == "" {
		target = thinkgraph.MainSubGraphName
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Meta.ActiveBranch = target
	return s.flushMetaLocked()
}

func (s *ChatSession) ResolveBranchAddress(branch string) (*thinkgraph.ChatAddress, error) {
	if s == nil || s.subGraphs == nil {
		return nil, fmt.Errorf("subgraph resolver is nil")
	}
	return s.subGraphs.ResolveBranch(branch)
}

func (s *ChatSession) LookupBranchAddress(branch string) (*thinkgraph.ChatAddress, bool, error) {
	if s == nil || s.subGraphs == nil {
		return nil, false, fmt.Errorf("subgraph resolver is nil")
	}
	return s.subGraphs.LookupExistingBranch(branch)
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
	return s.GetGraphDataForBranch(ctx, s.ActiveBranch())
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
	return s.RecoverOrphanedFlowWithEmitter(ctx, orphan, sink, gatekeeper, nil)
}

func (s *ChatSession) RecoverOrphanedFlowWithEmitter(
	ctx context.Context,
	orphan *OrphanedFlow,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
	emitter telemetry.Emitter,
) error {
	if s == nil || s.orphanRecoverer == nil {
		return nil
	}
	return s.orphanRecoverer.RecoverWithEmitter(ctx, s.GetActiveAddress(), orphan, sink, gatekeeper, emitter)
}

func (s *ChatSession) executeInterruptedFlowResume(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	orphan *OrphanedFlow,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
	emitter telemetry.Emitter,
) error {
	effectiveReg := s.resolveEffectiveRegistry(address)
	delegateFlow := s.turnFactory.ResolveDelegateFlowWithRegistry(effectiveReg)
	if delegateFlow == nil {
		return fmt.Errorf("no delegation flow available to resume interrupted flow %s", orphan.FlowID)
	}

	flowName := orphan.FlowID
	if flowName == "" {
		flowName = thinkgraph.FlowSubGraphName(orphan.FlowNodeID)
	}
	autoChallenge, challengeRetention := s.resolveChallengePolicy(address)
	wrappedGK := s.WrapPolicyGatekeeper(gatekeeper)
	runner := s.turnFactory.NewRunner(address, nil, nil, nil, sink, wrappedGK)

	resumeFlow := &inPlaceFlowResume{
		existingFlowID: orphan.FlowNodeID,
		subFlow:        delegateFlow,
		summary:        orphan.Summary,
		initialState: flows.FlowState{
			Prompt:                    orphan.CatalystPrompt,
			ExecutionMode:             orphan.ExecutionMode,
			InitialTasks:              orphan.PendingTasks,
			SpawnAttempts:             1,
			AutoRetryCount:            0,
			MaxAutoRetries:            1,
			AutoChallengeBeforeReview: autoChallenge,
			ChallengeRetention:        challengeRetention,
		},
	}

	turnID := orphan.ProposalNodeID
	if turnID == uuid.Nil() {
		turnID = orphan.CatalystID
	}

	runCtx := thinkstate.WithVerifyLevel(ctx, s.effectiveVerifyLevel(effectiveReg))
	res, err := runner.Run(runCtx, resumeFlow, &flows.ExecutionContext{
		ParentAddress: address,
		TurnID:        turnID,
		CatalystID:    orphan.CatalystID,
		FlowContext: flows.FlowContext{
			FlowID:      flowName,
			SpaceID:     s.SpaceID,
			FlowSummary: orphan.Summary,
		},
		Emitter:       emitter,
		EmitLifecycle: false,
	}, flows.FlowState{Prompt: orphan.CatalystPrompt})
	if err != nil {
		return err
	}
	if !res.State.Aborted {
		s.triggerPostTurnDigestion(ctx, address, effectiveReg)
	}
	return nil
}

func (s *ChatSession) StartAsideBranch(
	ctx context.Context,
	explicitForkPoint uuid.UUID,
	sink gate.EventSink,
) (*thinkgraph.ChatAddress, uuid.UUID, error) {
	if s == nil || s.brancher == nil {
		return nil, uuid.Nil(), fmt.Errorf("chat session brancher is not initialized")
	}
	return s.brancher.StartAsideBranch(ctx, explicitForkPoint, sink)
}

func (s *ChatSession) ParkAsideBranch(
	ctx context.Context,
	asideBranch string,
	sink gate.EventSink,
) error {
	if s == nil || s.brancher == nil {
		return fmt.Errorf("chat session brancher is not initialized")
	}
	return s.brancher.ParkAsideBranch(ctx, asideBranch, sink)
}

func (s *ChatSession) RunAsideTurn(
	ctx context.Context,
	asideBranch string,
	promptText string,
	opts TurnOptions,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
	emitter telemetry.Emitter,
) error {
	trimmed := strings.TrimSpace(asideBranch)
	if !thinkgraph.IsAsideSubGraph(trimmed) {
		return fmt.Errorf("RunAsideTurn requires an aside-* branch name, got %q", asideBranch)
	}
	if s == nil || s.brancher == nil {
		return fmt.Errorf("chat session brancher is not initialized")
	}
	if err := s.brancher.PrepareAsideTurn(ctx, trimmed, sink); err != nil {
		return err
	}
	opts.FlowOverride = ""
	return s.RunBranchTurnWithOptions(ctx, trimmed, promptText, opts, sink, gatekeeper, emitter)
}

func (s *ChatSession) RejoinAsideBranch(
	ctx context.Context,
	asideBranch string,
	mode thinkgraph.BranchJoinMode,
	sink gate.EventSink,
) (AsideRejoinResult, error) {
	if s == nil || s.brancher == nil {
		return AsideRejoinResult{}, fmt.Errorf("chat session brancher is not initialized")
	}
	return s.brancher.RejoinAsideBranch(ctx, asideBranch, mode, sink)
}

func (s *ChatSession) ForkMainTrack(
	ctx context.Context,
	targetEventID uuid.UUID,
	sink gate.EventSink,
) (string, *thinkgraph.ChatAddress, error) {
	if s == nil || s.brancher == nil {
		return "", nil, fmt.Errorf("chat session brancher is not initialized")
	}
	return s.brancher.ForkMainTrack(ctx, targetEventID, sink)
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

func (s *ChatSession) effectiveVerifyLevel(effectiveReg *config.Registry) thinkstate.LocalVerifyLevel {
	activeTS := s.ActiveThinkState()
	var cfg thinkstate.Config
	if effectiveReg != nil {
		if c, ok := effectiveReg.GetConfig(activeTS); ok {
			cfg = c
		}
	}
	if s == nil || s.workspaceManager == nil || s.SpaceID == "" {
		if cfg.HasToolchain() {
			return cfg.EffectiveDefaultLocalVerify()
		}
		return thinkstate.VerifyLevelFull
	}
	st, err := s.workspaceManager.GetSpaceState(s.SpaceID)
	if err != nil {
		if cfg.HasToolchain() {
			return cfg.EffectiveDefaultLocalVerify()
		}
		return thinkstate.VerifyLevelFull
	}
	return st.EffectiveRootVerifyLevel(s.SourceRoot(), activeTS, cfg)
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

	tsCfg := ts.Config()
	verifyLevel := s.effectiveVerifyLevel(effective)
	if !tsCfg.Challenge.CanRunAtLevel(verifyLevel) {
		return false, ""
	}

	chalCfg := tsCfg.Challenge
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
	return s.RunBranchTurnWithOptions(ctx, s.ActiveBranch(), promptText, opts, sink, gatekeeper, emitter)
}

func (s *ChatSession) RetryTurn(
	ctx context.Context,
	catalystID uuid.UUID,
	opts TurnOptions,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
	emitter telemetry.Emitter,
) error {
	return s.RetryTurnOnBranch(ctx, s.ActiveBranch(), catalystID, opts, sink, gatekeeper, emitter)
}

func (s *ChatSession) RetryTurnOnBranch(
	ctx context.Context,
	branch string,
	catalystID uuid.UUID,
	opts TurnOptions,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
	emitter telemetry.Emitter,
) error {
	address, err := s.subGraphs.ResolveBranch(branch)
	if err != nil {
		return fmt.Errorf("resolving branch %q address for retry: %w", branch, err)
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
		s.auditor.SetPromptDeliveryMetadata(ctx, address, catalystID, "", "", sink)
	}

	initialReg := s.resolveEffectiveRegistry(address)
	var slashReg *flows.SlashRegistry
	if initialReg != nil && !thinkgraph.IsAsideSubGraph(address.SubGraph.Name) {
		slashReg = initialReg.SlashRegistryForThinkState(s.ActiveThinkState())
	}

	cleanPrompt, effectiveOpts := applySlashCommandFromRegistry(slashReg, targetNode.Content, opts)
	cleanPrompt = composePromptWithAdditionalContext(cleanPrompt, effectiveOpts.AdditionalContext)

	return s.executeTurnOnCatalyst(ctx, address, catalystID, cleanPrompt, targetNode.Content, effectiveOpts, sink, gatekeeper, emitter)
}

func (s *ChatSession) triggerPostTurnDigestion(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	effectiveReg *config.Registry,
) {
	if s == nil || s.sessionDigestor == nil || address == nil || thinkgraph.IsAsideSubGraph(address.SubGraph.Name) {
		return
	}
	if ctx != nil && ctx.Err() != nil {
		return
	}
	var memCfg thinkstate.MemoryConfig
	if effectiveReg != nil {
		if ts, ok := effectiveReg.GetThinkState(s.ActiveThinkState()); ok && ts != nil {
			memCfg = ts.Config().Memory
		}
	}
	s.sessionDigestor.EvaluateAndTrigger(ctx, address, memCfg)
}

// SetTurnRouter installs an explicit TurnRouter on this session (overriding models.yaml default_router).
func (s *ChatSession) SetTurnRouter(tr router.TurnRouter) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.turnRouterOverride = tr
	s.mu.Unlock()
}

func (s *ChatSession) resolveTurnRouter(effectiveReg *config.Registry) router.TurnRouter {
	if s != nil {
		s.mu.RLock()
		ov := s.turnRouterOverride
		s.mu.RUnlock()
		if ov != nil {
			return ov
		}
	}
	if effectiveReg != nil {
		return router.Resolve(effectiveReg.DefaultRouterMode())
	}
	return router.NewNoopRouter()
}

func (s *ChatSession) warmPrefixForBranch(branch string) *router.WarmPrefixHint {
	if s == nil {
		return nil
	}
	key := strings.TrimSpace(branch)
	if key == "" {
		key = thinkgraph.MainSubGraphName
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.warmPrefixes) == 0 {
		return nil
	}
	hint, ok := s.warmPrefixes[key]
	if !ok {
		return nil
	}
	cp := hint
	return &cp
}

func (s *ChatSession) recordCompletedTurnWarmPrefix(address *thinkgraph.ChatAddress, res flows.FlowRunResult) {
	if s == nil || s.workspaceService == nil || address == nil || res.State.Aborted {
		return
	}
	store := s.workspaceService.RecipeStore(address)
	if store == nil {
		return
	}

	var targetNodeID uuid.UUID
	for i := len(res.State.StepHistory) - 1; i >= 0; i-- {
		step := res.State.StepHistory[i]
		if (step.StepID == "manager" || step.StepID == "chat") && step.NodeID != uuid.Nil() {
			targetNodeID = step.NodeID
			break
		}
	}
	if targetNodeID == uuid.Nil() {
		return
	}

	recipes, err := store.ListRecipesForNode(targetNodeID)
	if err != nil || len(recipes) == 0 {
		return
	}
	latest := recipes[len(recipes)-1]
	branchKey := strings.TrimSpace(address.SubGraph.Name)
	if branchKey == "" {
		branchKey = thinkgraph.MainSubGraphName
	}

	completedAt := latest.CreatedAt
	if completedAt.IsZero() {
		completedAt = time.Now().UTC()
	}

	s.mu.Lock()
	if s.warmPrefixes == nil {
		s.warmPrefixes = make(map[string]router.WarmPrefixHint)
	}
	s.warmPrefixes[branchKey] = router.WarmPrefixHint{
		Intention:       latest.Intention,
		Role:            latest.Role,
		Model:           latest.Model,
		ContextStrategy: latest.ContextStrategy,
		CompletedAt:     completedAt,
		CachedTokens:    latest.TokenSummary.CachedTokens,
	}
	s.mu.Unlock()
}

func hasExplicitManualTurnOverrides(opts TurnOptions) bool {
	if strings.TrimSpace(opts.RoleOverride) != "" ||
		strings.TrimSpace(opts.FlowOverride) != "" ||
		strings.TrimSpace(opts.ModelOverride) != "" ||
		strings.TrimSpace(opts.ThinkingOverride) != "" {
		return true
	}
	strat := thinkstate.NormalizeBundleStrategy(thinkstate.BundleStrategy(opts.ContextStrategy))
	return strat != thinkstate.BundleStrategyUnspecified && strat != thinkstate.BundleStrategyAuto
}

func (s *ChatSession) isThinkStateInitializedOnRoot(targetThinkState string) bool {
	if s == nil || targetThinkState == "" || targetThinkState == "intake" {
		return true
	}

	s.mu.RLock()
	inChatMeta := slices.Contains(s.Meta.InitializedThinkStates, targetThinkState)
	s.mu.RUnlock()
	if inChatMeta {
		return true
	}

	if s.workspaceManager != nil && s.SpaceID != "" {
		if st, err := s.workspaceManager.GetSpaceState(s.SpaceID); err == nil {
			root := st.EffectiveRoot(s.SourceRoot())
			if slices.Contains(root.ThinkStates, targetThinkState) {
				return true
			}
			if s.SourceRoot() == thinkspace.DefaultSourceRootID && strings.TrimSpace(st.ThinkState) == targetThinkState {
				return true
			}
		}
	}
	return false
}

// NeedsToolchainScaffold reports true when targetThinkState declares a software toolchain
// (HasToolchain() == true) and has not yet been initialized on this session's SourceRoot.
func (s *ChatSession) NeedsToolchainScaffold(address *thinkgraph.ChatAddress, targetThinkState string) bool {
	target := strings.TrimSpace(targetThinkState)
	if s == nil || target == "" || target == "intake" {
		return false
	}
	effectiveReg := s.resolveEffectiveRegistry(address)
	if effectiveReg == nil {
		return false
	}
	cfg, ok := effectiveReg.GetConfig(target)
	if !ok || !cfg.HasToolchain() {
		return false
	}
	return !s.isThinkStateInitializedOnRoot(target)
}

func (s *ChatSession) buildSessionScaffoldSpec(
	ctx context.Context,
	effectiveReg *config.Registry,
	stateName string,
) thinkspace.ScaffoldSpec {
	var wsRoot string
	sourceRoot := s.SourceRoot()
	if s.workspaceService != nil {
		wsRoot = s.workspaceService.WorkspaceRoot()
	}

	var baseCfg, effCfg thinkstate.Config
	if s.registry != nil {
		baseCfg, _ = s.registry.GetConfig(stateName)
	}
	if effectiveReg != nil {
		if c, ok := effectiveReg.GetConfig(stateName); ok {
			effCfg = c
		}
	}
	if baseCfg.Name == "" {
		baseCfg = effCfg
	}

	var defaultYAML string
	if effectiveReg != nil {
		defaultYAML, _ = effectiveReg.DefaultThinkStateYAML(stateName)
		if strings.TrimSpace(defaultYAML) == "" {
			if prov, ok := effectiveReg.GetProvenance(stateName); ok {
				defaultYAML = prov.RawYAML
			}
		}
	}

	var spaceState thinkspace.SpaceState
	if s.workspaceManager != nil && s.SpaceID != "" {
		if loaded, err := s.workspaceManager.GetSpaceState(s.SpaceID); err == nil {
			spaceState = loaded
		}
	}

	supportsChallenger := false
	if effectiveReg != nil {
		if ts, ok := effectiveReg.GetThinkState(stateName); ok && thinkstate.ResolveChallenger(ts) != nil {
			supportsChallenger = true
		}
	}

	return thinkspace.EvaluateScaffoldSpec(ctx, thinkspace.EvaluateScaffoldInput{
		WorkspaceRoot:      wsRoot,
		SpaceID:            s.SpaceID,
		SourceRoot:         sourceRoot,
		ThinkState:         stateName,
		BaseConfig:         baseCfg,
		EffectiveConfig:    effCfg,
		DefaultConfigYAML:  defaultYAML,
		SpaceState:         spaceState,
		SupportsChallenger: supportsChallenger,
		InspectContainer:   s.ContainerInspector(),
	})
}

// EnsureToolchainProvisioned prompts the user via the scaffold gate when targetThinkState is an
// uninitialized toolchain ThinkState, runs SystemEngine.Execute on approval, and returns the newly
// effective LocalVerifyLevel for downstream sandbox execution.
func (s *ChatSession) EnsureToolchainProvisioned(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	turnID uuid.UUID,
	catalystID uuid.UUID,
	targetThinkState string,
	reasoning string,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
	emitter telemetry.Emitter,
) (bool, thinkstate.LocalVerifyLevel, error) {
	target := strings.TrimSpace(targetThinkState)
	effectiveReg := s.resolveEffectiveRegistry(address)
	if !s.NeedsToolchainScaffold(address, target) {
		return true, s.effectiveVerifyLevel(effectiveReg), nil
	}

	promptReason := strings.TrimSpace(reasoning)
	if promptReason == "" {
		promptReason = fmt.Sprintf("Initialize %s toolchain before running workspace tasks.", target)
	}
	decision := tools.ConfirmThinkStateScaffoldWithDecision(gatekeeper, tools.ScaffoldApprovalRequest{
		Reasoning: promptReason,
		Spec:      s.buildSessionScaffoldSpec(ctx, effectiveReg, target),
	})
	if !decision.Approved {
		return false, thinkstate.VerifyLevelUnspecified, nil
	}

	transSig := &signals.SignalTransition{
		TargetThinkState: target,
		SelectedRuntime:  decision.SelectedRuntime,
		LocalVerify:      decision.LocalVerify,
		CustomConfigYAML: decision.CustomConfigYAML,
	}
	if _, err := s.systemEngine.Execute(ctx, address, turnID, catalystID, transSig, sink, gatekeeper, emitter); err != nil {
		return false, thinkstate.VerifyLevelUnspecified, err
	}

	refreshedReg := s.resolveEffectiveRegistry(address)
	return true, s.effectiveVerifyLevel(refreshedReg), nil
}

type postTransitionDispatchFlow struct {
	subFlow      flows.Flow
	summary      string
	initialState flows.FlowState
}

func (f *postTransitionDispatchFlow) Name() string {
	if f.subFlow != nil {
		return f.subFlow.Name()
	}
	return "PostTransitionDispatch"
}

func (f *postTransitionDispatchFlow) MaxSteps() int {
	return 2
}

func (f *postTransitionDispatchFlow) Next(state flows.FlowState) flows.FlowDirective {
	if state.CompletedSteps["post_transition_dispatch"] {
		return flows.FlowDirective{
			Action:  flows.ActionFinish,
			Summary: f.summary,
		}
	}
	return flows.FlowDirective{
		StepID:       "post_transition_dispatch",
		Action:       flows.ActionSubFlow,
		SubFlow:      f.subFlow,
		SubFlowState: &f.initialState,
		Summary:      f.summary,
	}
}

func (s *ChatSession) executePendingDispatchAfterTransition(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	proposalTurnID uuid.UUID,
	catalystID uuid.UUID,
	cleanPrompt string,
	persistedPrompt string,
	pending *signals.SignalDispatchFlow,
	sink gate.EventSink,
	effectiveGatekeeper gate.Gatekeeper,
	emitter telemetry.Emitter,
) (flows.FlowRunResult, *config.Registry, error) {
	effectiveReg := s.resolveEffectiveRegistry(address)
	hopCtx := thinkstate.WithVerifyLevel(ctx, s.effectiveVerifyLevel(effectiveReg))

	targetFlow := s.turnFactory.ResolveDelegateFlowWithRegistry(effectiveReg)
	if flowName := strings.TrimSpace(pending.FlowName); flowName != "" && effectiveReg != nil {
		if resolved, err := effectiveReg.ResolveFlow(flowName); err == nil && resolved != nil {
			targetFlow = resolved
		}
	}
	if targetFlow == nil {
		return flows.FlowRunResult{}, effectiveReg, fmt.Errorf("no delegation flow available for post-scaffold dispatch")
	}

	autoChallenge, challengeRetention := s.resolveChallengePolicy(address)
	summary := strings.TrimSpace(pending.Intention)
	if summary == "" {
		summary = strings.TrimSpace(cleanPrompt)
	}
	if summary == "" {
		summary = strings.TrimSpace(persistedPrompt)
	}

	if proposalTurnID == uuid.Nil() {
		proposalTurnID = uuid.NewV7()
	}

	dispatchFlow := &postTransitionDispatchFlow{
		subFlow: targetFlow,
		summary: summary,
		initialState: flows.FlowState{
			Prompt:                    summary,
			ExecutionMode:             pending.ExecutionMode,
			InitialTasks:              pending.Tasks,
			AutoRetryCount:            0,
			MaxAutoRetries:            1,
			AutoChallengeBeforeReview: autoChallenge,
			ChallengeRetention:        challengeRetention,
		},
	}

	runner := s.turnFactory.NewRunner(address, nil, nil, nil, sink, effectiveGatekeeper)
	res, err := runner.Run(hopCtx, dispatchFlow, &flows.ExecutionContext{
		ParentAddress: address,
		TurnID:        proposalTurnID,
		CatalystID:    catalystID,
		FlowContext: flows.FlowContext{
			SpaceID:     s.SpaceID,
			FlowSummary: summary,
		},
		Emitter:       emitter,
		EmitLifecycle: false,
	}, flows.FlowState{Prompt: summary})
	return res, effectiveReg, err
}

// IsTurnInFlight reports whether any primary or aside turn is currently executing on this ChatSession.
func (s *ChatSession) IsTurnInFlight() bool {
	if s == nil {
		return false
	}
	return s.inFlightTurns.Load() > 0
}

func extractEscalationContextNote(state flows.FlowState) string {
	chatStep, ok := state.StepOutputs["chat"]
	if !ok || !chatStep.ToolYielded || chatStep.YieldedKind != "escalate" {
		return ""
	}
	esc, ok := chatStep.YieldedData.(*signals.SignalEscalate)
	if !ok || esc == nil {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("[Escalated from Conversational Advisor to Lead Architect]\n")
	if strings.TrimSpace(esc.Objective) != "" {
		fmt.Fprintf(&sb, "Objective: %s\n", strings.TrimSpace(esc.Objective))
	}
	if strings.TrimSpace(esc.ContextBrief) != "" {
		fmt.Fprintf(&sb, "Context Brief: %s\n", strings.TrimSpace(esc.ContextBrief))
	}
	if esc.RecommendedFlow != flows.EscalationFlowUnspecified && esc.RecommendedFlow != flows.EscalationFlowAuto {
		fmt.Fprintf(&sb, "Recommended Workflow: %s\n", esc.RecommendedFlow)
	}
	return strings.TrimSpace(sb.String())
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
	tsCfg := ts.Config()
	if !tsCfg.Challenge.CanRunAtLevel(s.effectiveVerifyLevel(effective)) {
		return false
	}
	if s.workspaceManager != nil && s.SpaceID != "" {
		if settings, err := s.workspaceManager.GetSpaceSettings(s.SpaceID); err == nil {
			if thinkstate.NormalizeChallengeTrigger(thinkstate.ChallengeTrigger(settings.ChallengeTrigger)) == thinkstate.ChallengeTriggerOff {
				return false
			}
		}
	}
	return tsCfg.Challenge.DefaultTrigger != thinkstate.ChallengeTriggerOff
}

func (s *ChatSession) GetAuditor() *TurnAuditor {
	return s.auditor
}

func (s *ChatSession) RunBranchTurnWithOptions(
	ctx context.Context,
	branch string,
	promptText string,
	opts TurnOptions,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
	emitter telemetry.Emitter,
) error {
	address, err := s.subGraphs.ResolveBranch(branch)
	if err != nil {
		return fmt.Errorf("resolving branch %q address for turn: %w", branch, err)
	}

	s.auditor.ClearRecentFailedPrompts(ctx, address, sink)

	if s.tagCoordinator != nil {
		handled, rewrittenPrompt, tagErr := s.tagCoordinator.InterceptSlashCommand(ctx, address, promptText, opts, sink)
		if tagErr != nil {
			return tagErr
		}
		if handled {
			return nil
		}
		promptText = rewrittenPrompt
	}

	initialReg := s.resolveEffectiveRegistry(address)
	var slashReg *flows.SlashRegistry
	if initialReg != nil && !thinkgraph.IsAsideSubGraph(address.SubGraph.Name) {
		slashReg = initialReg.SlashRegistryForThinkState(s.ActiveThinkState())
	}

	var matcher ContextSourceMatcher
	if s.workspaceManager != nil {
		matcher = s.workspaceManager.SourceResolver(s.SpaceID, s.SourceRoot()).AcceptsContextSource
	}
	prep := prepareTurnPromptWithMatcher(slashReg, matcher, promptText, opts)

	if err := s.workspaceService.AppendUserPromptWithMeta(ctx, address, prep.persistedPrompt, prep.promptMeta); err != nil {
		if s.logger != nil {
			s.logger.ErrorContext(ctx, "failed appending user prompt to ledger", "chat_id", s.ChatID, "branch", address.SubGraph.Name, "error", err)
		}
		return fmt.Errorf("appending user prompt: %w", err)
	}

	traversalEngine := thinkgraph.NewTraversalEngine(s.workspaceManager.GraphRepository())
	var catalystNode *thinkgraph.Node
	err = traversalEngine.WalkTimelineReverse(ctx, address, func(n thinkgraph.Node) bool {
		if n.Type == thinkgraph.EventPrompt {
			cp := n
			catalystNode = &cp
			return false
		}
		return true
	})
	if err != nil {
		return fmt.Errorf("querying catalyst prompt from graph: %w", err)
	}
	if catalystNode == nil {
		return fmt.Errorf("catalyst prompt not found on graph timeline after append")
	}

	if sink != nil {
		sink.StreamGraphEvent(address, *catalystNode)
	}
	catalystID := catalystNode.ID

	return s.executeTurnOnCatalyst(
		ctx,
		address,
		catalystID,
		prep.cleanPrompt,
		prep.persistedPrompt,
		prep.effectiveOpts,
		sink,
		gatekeeper,
		emitter,
	)
}
