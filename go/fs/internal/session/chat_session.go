package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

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

// asideGatekeeperWrapper keeps Aside turns strictly read-only with respect to workspace transitions
// and candidate merges, while delegating ReviewContext (and ModelFallbackGatekeeper) to the underlying
// PolicyGatekeeper whenever the primary main turn is idle (avoiding approveChan collisions when main is busy).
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

func isCompletedTurnBoundaryNode(n thinkgraph.Node) bool {
	if n.Tombstoned {
		return false
	}
	switch n.Type {
	case thinkgraph.EventModel, thinkspace.EventCandidateResolution, thinkgraph.EventBranchJoin:
		return true
	case flows.EventFlowLifecycle:
		if len(n.MaterializedState) > 0 {
			var st flows.FlowExecutionState
			if json.Unmarshal(n.MaterializedState, &st) == nil {
				return st.Status == flows.FlowStatusCompleted || st.Status == flows.FlowStatusFailed
			}
		}
		return false
	default:
		return false
	}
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
		repos, listErr := workspaceManager.ListRepos(projectID)
		if listErr != nil && logger != nil && !errors.Is(listErr, os.ErrNotExist) {
			logger.Warn("failed listing mounted repos for bundle assembly", "space_id", projectID, "error", listErr)
		}
		return repos
	})
	assembler.SetVirtualRegistry(workspaceManager.VirtualRegistry())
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
		if s.logger != nil && !errors.Is(err, os.ErrNotExist) {
			s.logger.Warn("failed listing repos on session", "space_id", s.SpaceID, "error", err)
		}
		return nil
	}
	return repos
}

// ChallengeRetention resolves any space-scoped adversarial test retention override via the live ServiceManager.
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
	if s.Meta.ActiveBranch == "" {
		return thinkgraph.MainSubGraphName
	}
	return s.Meta.ActiveBranch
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

func (s *ChatSession) GetGraphDataForBranch(ctx context.Context, branch string) (*thinkgraph.GraphData, error) {
	address, err := s.subGraphs.ResolveBranch(branch)
	if err != nil {
		return nil, fmt.Errorf("resolving address for graph data (%s): %w", branch, err)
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

// StartAsideBranch allocates a new isolated aside-<uuid> subgraph anchored on the active primary branch
// without mutating Meta.ActiveBranch.
//
// Invariant: An Aside MUST NEVER mix with unanswered or in-flight parent prompts.
//   - When explicitForkPoint is provided, if it points to an EventPrompt that already has a completed
//     response on parentBranch, StartAsideBranch advances to that turn's completed tail node; if it points
//     to an unanswered prompt, it walks back to the preceding completed turn boundary.
//   - When explicitForkPoint is uuid.Nil(), StartAsideBranch anchors at the latest completed turn boundary
//     (e.g. latest EventModel) on parentBranch—or uuid.Nil() if parentBranch only has an in-flight first turn.
func (s *ChatSession) StartAsideBranch(
	ctx context.Context,
	explicitForkPoint uuid.UUID,
	_ gate.EventSink,
) (*thinkgraph.ChatAddress, uuid.UUID, error) {
	if s == nil || s.workspaceManager == nil || s.workspaceService == nil {
		return nil, uuid.Nil(), fmt.Errorf("chat session dependencies are not initialized")
	}
	graphRepo := s.workspaceManager.GraphRepository()
	if graphRepo == nil {
		return nil, uuid.Nil(), fmt.Errorf("graph repository is nil")
	}

	parentBranch := s.ActiveBranch()
	if thinkgraph.IsAsideSubGraph(parentBranch) {
		parentBranch = thinkgraph.MainSubGraphName
	}
	parentAddr, err := s.subGraphs.ResolveBranch(parentBranch)
	if err != nil {
		return nil, uuid.Nil(), fmt.Errorf("resolving parent branch %q for aside: %w", parentBranch, err)
	}

	if syncErr := s.workspaceService.SyncGraphContext(ctx, parentAddr); syncErr != nil && s.logger != nil {
		s.logger.WarnContext(ctx, "failed syncing parent branch before starting aside", "branch", parentBranch, "error", syncErr)
	}

	engine := thinkgraph.NewTraversalEngine(graphRepo)
	forkPoint := explicitForkPoint

	if explicitForkPoint != uuid.Nil() {
		parentTimeline, tlErr := engine.GetFullTimeline(ctx, parentAddr)
		if tlErr != nil {
			return nil, uuid.Nil(), fmt.Errorf("verifying fork point %s on %s: %w", explicitForkPoint, parentBranch, tlErr)
		}
		targetIdx := -1
		for i, n := range parentTimeline {
			if n.ID == explicitForkPoint {
				targetIdx = i
				break
			}
		}
		if targetIdx < 0 {
			return nil, uuid.Nil(), fmt.Errorf("fork point %s not found on parent timeline %q", explicitForkPoint, parentBranch)
		}

		if parentTimeline[targetIdx].Type == thinkgraph.EventPrompt {
			var turnCompletionID uuid.UUID
			for j := targetIdx + 1; j < len(parentTimeline); j++ {
				if parentTimeline[j].Type == thinkgraph.EventPrompt {
					break
				}
				if isCompletedTurnBoundaryNode(parentTimeline[j]) {
					turnCompletionID = parentTimeline[j].ID
				}
			}
			if turnCompletionID != uuid.Nil() {
				forkPoint = turnCompletionID
			} else {
				forkPoint = uuid.Nil()
				for j := targetIdx - 1; j >= 0; j-- {
					if isCompletedTurnBoundaryNode(parentTimeline[j]) {
						forkPoint = parentTimeline[j].ID
						break
					}
				}
			}
		}
	} else {
		hasAnyNodes := false
		var latestCompleted uuid.UUID
		walkErr := engine.WalkTimelineReverse(ctx, parentAddr, func(n thinkgraph.Node) bool {
			if !n.Tombstoned {
				hasAnyNodes = true
			}
			if isCompletedTurnBoundaryNode(n) {
				latestCompleted = n.ID
				return false
			}
			return true
		})
		if walkErr != nil {
			return nil, uuid.Nil(), fmt.Errorf("resolving fork point on %s: %w", parentBranch, walkErr)
		}
		if !hasAnyNodes {
			return nil, uuid.Nil(), fmt.Errorf("cannot start aside branch on empty parent timeline %q", parentBranch)
		}
		forkPoint = latestCompleted
	}

	asideName := thinkgraph.AsideSubGraphName(uuid.NewV7())
	asideAddr, err := s.subGraphs.ResolveBranch(asideName)
	if err != nil {
		return nil, uuid.Nil(), fmt.Errorf("allocating aside subgraph %s: %w", asideName, err)
	}

	if err := s.workspaceService.AppendBranchAnchor(ctx, asideAddr, parentBranch, forkPoint); err != nil {
		return nil, uuid.Nil(), fmt.Errorf("appending aside branch anchor: %w", err)
	}

	if s.logger != nil {
		s.logger.InfoContext(ctx, "Started aside branch",
			"space_id", s.SpaceID,
			"chat_id", s.ChatID,
			"aside_branch", asideName,
			"parent_branch", parentBranch,
			"fork_point", forkPoint,
		)
	}

	return asideAddr, forkPoint, nil
}

// RunAsideTurn executes a strictly read-only, fast conversational turn on an existing asideBranch
// without mutating Meta.ActiveBranch, Meta.DigestionHorizon, or workspace files.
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
	if _, exists, err := s.LookupBranchAddress(trimmed); err != nil {
		return fmt.Errorf("checking aside branch %s: %w", trimmed, err)
	} else if !exists {
		return fmt.Errorf("aside branch %q does not exist", trimmed)
	}
	opts.FlowOverride = ""
	return s.RunBranchTurnWithOptions(ctx, trimmed, promptText, opts, sink, gatekeeper, emitter)
}

func normalizeRejoinMode(mode thinkgraph.BranchJoinMode) (thinkgraph.BranchJoinMode, error) {
	switch thinkgraph.BranchJoinMode(strings.ToLower(strings.TrimSpace(string(mode)))) {
	case "", thinkgraph.BranchJoinSplice:
		return thinkgraph.BranchJoinSplice, nil
	case thinkgraph.BranchJoinAsideDigest:
		return thinkgraph.BranchJoinAsideDigest, nil
	case thinkgraph.BranchJoinMainDigest:
		return thinkgraph.BranchJoinMainDigest, nil
	default:
		return "", fmt.Errorf("unsupported branch join mode %q", mode)
	}
}

func fallbackSynthesizeDigest(
	ctx context.Context,
	svc *thinkspace.Service,
	targetAddr *thinkgraph.ChatAddress,
	title string,
	events []thinkgraph.Event,
) ([]thinkgraph.DigestMeta, error) {
	if len(events) == 0 {
		return nil, nil
	}
	var sb strings.Builder
	var ids []uuid.UUID
	tagSet := make(map[string]bool)
	var tags []string

	for _, ev := range events {
		ids = append(ids, ev.ID)
		for _, t := range ev.Tags {
			norm := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(t, "#")))
			if norm != "" && !tagSet[norm] {
				tagSet[norm] = true
				tags = append(tags, norm)
			}
		}
		snippet := strings.TrimSpace(ev.Content)
		runes := []rune(snippet)
		if len(runes) > 240 {
			snippet = string(runes[:240]) + "..."
		}
		if snippet != "" {
			fmt.Fprintf(&sb, "- [%s]: %s\n", ev.Type, snippet)
		}
	}

	summary := strings.TrimSpace(sb.String())
	if summary == "" {
		summary = title
	}
	meta, err := svc.AppendDigestReturningMeta(ctx, targetAddr, title, summary, tags, false, ids)
	if err != nil {
		return nil, err
	}
	return []thinkgraph.DigestMeta{meta}, nil
}

// RejoinAsideBranch closes the diamond between asideBranch and its parent branch according to mode.
func (s *ChatSession) RejoinAsideBranch(
	ctx context.Context,
	asideBranch string,
	mode thinkgraph.BranchJoinMode,
	sink gate.EventSink,
) (AsideRejoinResult, error) {
	if s == nil || s.workspaceManager == nil || s.workspaceService == nil {
		return AsideRejoinResult{}, fmt.Errorf("chat session dependencies are not initialized")
	}
	trimmedAside := strings.TrimSpace(asideBranch)
	if !thinkgraph.IsAsideSubGraph(trimmedAside) {
		return AsideRejoinResult{}, fmt.Errorf("RejoinAsideBranch requires an aside-* branch, got %q", asideBranch)
	}
	resolvedMode, err := normalizeRejoinMode(mode)
	if err != nil {
		return AsideRejoinResult{}, err
	}

	graphRepo := s.workspaceManager.GraphRepository()
	if graphRepo == nil {
		return AsideRejoinResult{}, fmt.Errorf("graph repository is nil")
	}

	asideAddr, exists, err := s.LookupBranchAddress(trimmedAside)
	if err != nil {
		return AsideRejoinResult{}, fmt.Errorf("looking up aside branch %s: %w", trimmedAside, err)
	}
	if !exists {
		return AsideRejoinResult{}, fmt.Errorf("aside branch %q does not exist", trimmedAside)
	}
	if syncErr := s.workspaceService.SyncGraphContext(ctx, asideAddr); syncErr != nil {
		return AsideRejoinResult{}, fmt.Errorf("syncing aside branch %s: %w", trimmedAside, syncErr)
	}

	asideNodes, err := graphRepo.GetSubGraphTimeline(ctx, asideAddr, asideAddr.GraphID)
	if err != nil {
		return AsideRejoinResult{}, fmt.Errorf("loading aside timeline %s: %w", trimmedAside, err)
	}

	parentBranch := thinkgraph.MainSubGraphName
	var forkPoint uuid.UUID
	var tipNodeID uuid.UUID
	var asideConversationalEvents []thinkgraph.Event

	for _, n := range asideNodes {
		if n.Type == thinkgraph.EventBranchAnchor {
			var anchor thinkgraph.BranchAnchor
			if json.Unmarshal(n.Data, &anchor) == nil {
				if strings.TrimSpace(anchor.ParentBranch) != "" {
					parentBranch = strings.TrimSpace(anchor.ParentBranch)
				}
				forkPoint = anchor.ForkPoint
			}
			continue
		}
		tipNodeID = n.ID
		if n.Type == thinkgraph.EventPrompt || n.Type == thinkgraph.EventModel {
			asideConversationalEvents = append(asideConversationalEvents, n.Event)
		}
	}

	parentAddr, err := s.subGraphs.ResolveBranch(parentBranch)
	if err != nil {
		return AsideRejoinResult{}, fmt.Errorf("resolving parent branch %s: %w", parentBranch, err)
	}
	if syncErr := s.workspaceService.SyncGraphContext(ctx, parentAddr); syncErr != nil {
		return AsideRejoinResult{}, fmt.Errorf("syncing parent branch %s: %w", parentBranch, syncErr)
	}

	parentNodes, err := graphRepo.GetSubGraphTimeline(ctx, parentAddr, parentAddr.GraphID)
	if err != nil {
		return AsideRejoinResult{}, fmt.Errorf("loading parent timeline %s: %w", parentBranch, err)
	}

	var parentTailID uuid.UUID
	var postForkParentNodes []thinkgraph.Node
	pastFork := forkPoint == uuid.Nil()
	for _, n := range parentNodes {
		if n.Type == thinkgraph.EventBranchJoin {
			var existingJoin thinkgraph.BranchJoin
			if json.Unmarshal(n.Data, &existingJoin) == nil && existingJoin.JoinedBranch == trimmedAside {
				return AsideRejoinResult{}, fmt.Errorf("aside branch %q has already been rejoined into %q", trimmedAside, parentBranch)
			}
		}
		parentTailID = n.ID
		if n.ID == forkPoint {
			pastFork = true
			continue
		}
		if pastFork {
			postForkParentNodes = append(postForkParentNodes, n)
		}
	}

	var createdDigests []thinkgraph.DigestMeta
	var primaryDigestID uuid.UUID
	var compactedIDs []uuid.UUID

	distillHelper := func(defaultTitle string, events []thinkgraph.Event) ([]thinkgraph.DigestMeta, error) {
		if len(events) == 0 {
			return nil, nil
		}
		effectiveReg := s.resolveEffectiveRegistry(parentAddr)
		if s.digestManager != nil && s.digestManager.client != nil && effectiveReg != nil {
			if ts, ok := effectiveReg.GetThinkState(s.ActiveThinkState()); ok && ts != nil {
				tsCfg := ts.Config()
				distilled, dErr := s.digestManager.DistillEvents(
					ctx,
					s.workspaceService,
					parentAddr,
					events,
					nil,
					true,
					tsCfg.RoleModelSpec("memory_distiller"),
					tsCfg.RoleSystemPrompt("memory_distiller"),
				)
				if dErr == nil && len(distilled) > 0 {
					return distilled, nil
				}
				if dErr != nil && s.logger != nil {
					s.logger.WarnContext(ctx, "LLM distillation failed during aside rejoin; using deterministic digest fallback", "error", dErr)
				}
			}
		}
		return fallbackSynthesizeDigest(ctx, s.workspaceService, parentAddr, defaultTitle, events)
	}

	switch resolvedMode {
	case thinkgraph.BranchJoinAsideDigest:
		digests, dErr := distillHelper("Aside Discussion Summary", asideConversationalEvents)
		if dErr != nil {
			return AsideRejoinResult{}, fmt.Errorf("distilling aside turns: %w", dErr)
		}
		createdDigests = digests
		if len(digests) > 0 {
			primaryDigestID = digests[0].ID
		}

	case thinkgraph.BranchJoinMainDigest:
		var mainTargets []thinkgraph.Event
		for _, n := range postForkParentNodes {
			if n.Type == thinkgraph.EventModel || n.Type == flows.EventFlowLifecycle || n.Type == thinkspace.EventCandidateResolution {
				mainTargets = append(mainTargets, n.Event)
				compactedIDs = append(compactedIDs, n.ID)
			}
		}
		digests, dErr := distillHelper("Deep Turn Findings", mainTargets)
		if dErr != nil {
			return AsideRejoinResult{}, fmt.Errorf("distilling main deep turn: %w", dErr)
		}
		createdDigests = digests
		if len(digests) > 0 {
			primaryDigestID = digests[0].ID
		}

		now := time.Now().UTC()
		for _, cid := range compactedIDs {
			mut := thinkgraph.MetadataMutation{
				BaseMutation: thinkgraph.BaseMutation{
					TargetID:  cid,
					Type:      thinkgraph.MutationMetadata,
					Timestamp: now,
				},
				Metadata: map[string]string{"context_compacted": "true"},
			}
			if s.broadcaster != nil {
				if mutErr := s.broadcaster.MutateAndStream(ctx, parentAddr, mut, cid, sink); mutErr != nil {
					return AsideRejoinResult{}, fmt.Errorf("marking node %s context_compacted: %w", cid, mutErr)
				}
			} else if mutErr := s.workspaceService.SaveMutation(ctx, parentAddr, mut); mutErr != nil {
				return AsideRejoinResult{}, fmt.Errorf("saving context_compacted mutation on %s: %w", cid, mutErr)
			}
		}
	}

	edges := make(map[string]string, 2)
	if parentTailID != uuid.Nil() {
		edges["parent_0"] = parentTailID.String()
	}
	if tipNodeID != uuid.Nil() {
		edges["parent_1"] = tipNodeID.String()
	}

	summary := fmt.Sprintf("Aside rejoined (%s)", resolvedMode)
	switch resolvedMode {
	case thinkgraph.BranchJoinAsideDigest:
		summary = "Aside thread distilled into memory digest"
	case thinkgraph.BranchJoinMainDigest:
		summary = "Primary deep output distilled into digest · Aside thread spliced"
	case thinkgraph.BranchJoinSplice:
		summary = "Aside thread spliced into conversation"
	}

	joinPayload := thinkgraph.BranchJoin{
		JoinedBranch:     trimmedAside,
		JoinedGraphID:    asideAddr.GraphID,
		ForkPoint:        forkPoint,
		TipNodeID:        tipNodeID,
		Mode:             resolvedMode,
		DigestID:         primaryDigestID,
		CompactedNodeIDs: compactedIDs,
	}

	joinNodeID, err := s.workspaceService.AppendBranchJoin(ctx, parentAddr, summary, joinPayload, edges)
	if err != nil {
		return AsideRejoinResult{}, fmt.Errorf("appending branch join event: %w", err)
	}

	if sink != nil && s.broadcaster != nil {
		s.broadcaster.StreamNode(ctx, parentAddr, joinNodeID, sink)
	}

	return AsideRejoinResult{
		JoinNodeID:   joinNodeID,
		JoinedBranch: trimmedAside,
		ParentBranch: parentBranch,
		ForkPoint:    forkPoint,
		TipNodeID:    tipNodeID,
		Mode:         resolvedMode,
		Digests:      createdDigests,
	}, nil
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
	return s.RunBranchTurnWithOptions(ctx, s.ActiveBranch(), promptText, opts, sink, gatekeeper, emitter)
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

	s.clearRecentFailedPrompts(ctx, address, sink)

	initialReg := s.resolveEffectiveRegistry(address)
	var slashReg *flows.SlashRegistry
	if initialReg != nil && !thinkgraph.IsAsideSubGraph(address.SubGraph.Name) {
		slashReg = initialReg.SlashRegistryForThinkState(s.ActiveThinkState())
	}

	prep := prepareTurnPrompt(slashReg, promptText, opts)

	if err := s.workspaceService.AppendUserPromptWithMeta(ctx, address, prep.persistedPrompt, prep.promptMeta); err != nil {
		if s.logger != nil {
			s.logger.ErrorContext(ctx, "failed appending user prompt to ledger", "chat_id", s.ChatID, "branch", address.SubGraph.Name, "error", err)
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
		s.setPromptDeliveryMetadata(ctx, address, catalystID, "", "", sink)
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

	isAside := address != nil && thinkgraph.IsAsideSubGraph(address.SubGraph.Name)
	wrappedGatekeeper := s.WrapPolicyGatekeeper(gatekeeper)
	effectiveGatekeeper := wrappedGatekeeper
	if isAside {
		effectiveGatekeeper = newAsideGatekeeper(wrappedGatekeeper, gatekeeper)
	}
	turnID := uuid.NewV7()

	const maxTransitions = 5
	for transitionHop := 0; transitionHop < maxTransitions; transitionHop++ {
		effectiveReg := s.resolveEffectiveRegistry(address)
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
		if isAside {
			flowOverride = ""
			if hasChatRole {
				roleOverride = "chat"
			} else {
				roleOverride = "manager"
			}
		}

		res, runErr := runner.Run(ctx, convFlow, execCtx, flows.FlowState{
			Prompt:                    cleanPrompt,
			RoleOverride:              roleOverride,
			FlowOverride:              flowOverride,
			AdditionalContext:         effectiveOpts.AdditionalContext,
			AutoChallengeBeforeReview: autoChallenge,
			ChallengeRetention:        challengeRetention,
		})
		if runErr != nil {
			s.recordTurnFailure(ctx, address, catalystID, runErr, sink)
			return runErr
		}

		if !isAside && res.State.LastStep != nil && res.State.LastStep.YieldedKind == "transition" {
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
