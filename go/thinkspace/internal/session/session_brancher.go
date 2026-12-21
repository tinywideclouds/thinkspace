package session

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

type branchSessionHost interface {
	ActiveBranch() string
	ActiveThinkState() string
	SetActiveBranch(branch string) error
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
	meta, err := svc.AppendDigestWithKindReturningMeta(
		ctx,
		targetAddr,
		thinkgraph.DigestKindAside,
		title,
		summary,
		tags,
		false,
		ids,
	)
	if err != nil {
		return nil, err
	}
	return []thinkgraph.DigestMeta{meta}, nil
}

type resolvedAsideParentTopology struct {
	asideAddr     *thinkgraph.ChatAddress
	asideNodes    []thinkgraph.Node
	parentBranch  string
	parentAddr    *thinkgraph.ChatAddress
	parentNodes   []thinkgraph.Node
	forkPoint     uuid.UUID
	forkNodeID    uuid.UUID
	currentStatus thinkgraph.AsideStatus
	isSealed      bool
}

// SessionBrancher manages durable conversation graph branching topology for a ChatSession:
// spawning off-record aside-<uuid> lanes, parking/continuing unmerged asides, sealing rejoined
// asides onto parent tracks, and forking independent main-<shortid> primary conversation tracks.
type SessionBrancher struct {
	logger           *slog.Logger
	spaceID          string
	chatID           string
	host             branchSessionHost
	registry         *config.Registry
	workspaceService *thinkspace.Service
	graphRepo        thinkgraph.GraphRepository
	digestManager    *DigestManager
	subGraphs        *SubGraphResolver
	broadcaster      *topology.Broadcaster
}

func NewSessionBrancher(
	logger *slog.Logger,
	spaceID string,
	chatID string,
	host branchSessionHost,
	registry *config.Registry,
	workspaceService *thinkspace.Service,
	graphRepo thinkgraph.GraphRepository,
	digestManager *DigestManager,
	subGraphs *SubGraphResolver,
	broadcaster *topology.Broadcaster,
) *SessionBrancher {
	return &SessionBrancher{
		logger:           logger,
		spaceID:          spaceID,
		chatID:           chatID,
		host:             host,
		registry:         registry,
		workspaceService: workspaceService,
		graphRepo:        graphRepo,
		digestManager:    digestManager,
		subGraphs:        subGraphs,
		broadcaster:      broadcaster,
	}
}

func (b *SessionBrancher) resolveEffectiveRegistry(address *thinkgraph.ChatAddress) *config.Registry {
	if b.registry == nil {
		return nil
	}
	if b.workspaceService != nil && address != nil {
		if resolved, err := b.registry.ResolveForChat(b.workspaceService.WorkspaceRoot(), address.ProjectID, address.ChatID); err == nil && resolved != nil {
			return resolved
		}
	}
	return b.registry
}

func (b *SessionBrancher) activeParentTrack() string {
	parentBranch := thinkgraph.MainSubGraphName
	if b.host != nil && b.host.ActiveBranch() != "" {
		parentBranch = b.host.ActiveBranch()
	}
	if thinkgraph.IsAsideSubGraph(parentBranch) {
		return thinkgraph.MainSubGraphName
	}
	return parentBranch
}

func (b *SessionBrancher) inspectAsideParentTopology(
	ctx context.Context,
	asideBranch string,
) (resolvedAsideParentTopology, error) {
	if b == nil || b.workspaceService == nil || b.subGraphs == nil {
		return resolvedAsideParentTopology{}, fmt.Errorf("session brancher dependencies are not initialized")
	}
	if b.graphRepo == nil {
		return resolvedAsideParentTopology{}, fmt.Errorf("graph repository is nil")
	}

	trimmedAside := strings.TrimSpace(asideBranch)
	if !thinkgraph.IsAsideSubGraph(trimmedAside) {
		return resolvedAsideParentTopology{}, fmt.Errorf("expected an aside-* branch, got %q", asideBranch)
	}

	asideAddr, exists, err := b.subGraphs.LookupExistingBranch(trimmedAside)
	if err != nil {
		return resolvedAsideParentTopology{}, fmt.Errorf("looking up aside branch %s: %w", trimmedAside, err)
	}
	if !exists {
		return resolvedAsideParentTopology{}, fmt.Errorf("aside branch %q does not exist", trimmedAside)
	}
	if syncErr := b.workspaceService.SyncGraphContext(ctx, asideAddr); syncErr != nil {
		return resolvedAsideParentTopology{}, fmt.Errorf("syncing aside branch %s: %w", trimmedAside, syncErr)
	}

	asideNodes, err := b.graphRepo.GetSubGraphTimeline(ctx, asideAddr, asideAddr.GraphID)
	if err != nil {
		return resolvedAsideParentTopology{}, fmt.Errorf("loading aside timeline %s: %w", trimmedAside, err)
	}

	parentBranch := thinkgraph.MainSubGraphName
	var forkPoint uuid.UUID
	for _, n := range asideNodes {
		if n.Type == thinkgraph.EventBranchAnchor {
			var anchor thinkgraph.BranchAnchor
			if json.Unmarshal(n.Data, &anchor) == nil {
				if strings.TrimSpace(anchor.ParentBranch) != "" {
					parentBranch = strings.TrimSpace(anchor.ParentBranch)
				}
				forkPoint = anchor.ForkPoint
			}
			break
		}
	}

	parentAddr, err := b.subGraphs.ResolveBranch(parentBranch)
	if err != nil {
		return resolvedAsideParentTopology{}, fmt.Errorf("resolving parent branch %s: %w", parentBranch, err)
	}
	if syncErr := b.workspaceService.SyncGraphContext(ctx, parentAddr); syncErr != nil {
		return resolvedAsideParentTopology{}, fmt.Errorf("syncing parent branch %s: %w", parentBranch, syncErr)
	}

	parentNodes, err := b.graphRepo.GetSubGraphTimeline(ctx, parentAddr, parentAddr.GraphID)
	if err != nil {
		return resolvedAsideParentTopology{}, fmt.Errorf("loading parent timeline %s: %w", parentBranch, err)
	}

	var forkNodeID uuid.UUID
	currentStatus := thinkgraph.AsideStatusIgnored
	isSealed := false

	for _, n := range parentNodes {
		if n.Type == thinkgraph.EventBranchFork {
			var bf thinkgraph.BranchFork
			if json.Unmarshal(n.Data, &bf) == nil && bf.ForkedBranch == trimmedAside {
				forkNodeID = n.ID
				switch thinkgraph.AsideStatus(strings.TrimSpace(n.Metadata[thinkgraph.AsideStatusMetaKey])) {
				case thinkgraph.AsideStatusOpen:
					currentStatus = thinkgraph.AsideStatusOpen
				case thinkgraph.AsideStatusSealed:
					currentStatus = thinkgraph.AsideStatusSealed
					isSealed = true
				default:
					currentStatus = thinkgraph.AsideStatusIgnored
				}
			}
		} else if n.Type == thinkgraph.EventBranchJoin {
			var bj thinkgraph.BranchJoin
			if json.Unmarshal(n.Data, &bj) == nil && bj.JoinedBranch == trimmedAside {
				isSealed = true
				currentStatus = thinkgraph.AsideStatusSealed
			}
		}
	}

	return resolvedAsideParentTopology{
		asideAddr:     asideAddr,
		asideNodes:    asideNodes,
		parentBranch:  parentBranch,
		parentAddr:    parentAddr,
		parentNodes:   parentNodes,
		forkPoint:     forkPoint,
		forkNodeID:    forkNodeID,
		currentStatus: currentStatus,
		isSealed:      isSealed,
	}, nil
}

func (b *SessionBrancher) mutateForkAsideStatus(
	ctx context.Context,
	parentAddr *thinkgraph.ChatAddress,
	forkNodeID uuid.UUID,
	nextStatus thinkgraph.AsideStatus,
	sink gate.EventSink,
) error {
	if forkNodeID == uuid.Nil() || parentAddr == nil {
		return nil
	}
	mut := thinkgraph.MetadataMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  forkNodeID,
			Type:      thinkgraph.MutationMetadata,
			Timestamp: time.Now().UTC(),
		},
		Metadata: map[string]string{
			thinkgraph.AsideStatusMetaKey: string(nextStatus),
		},
	}
	if b.broadcaster != nil {
		return b.broadcaster.MutateAndStream(ctx, parentAddr, mut, forkNodeID, sink)
	}
	return b.workspaceService.SaveMutation(ctx, parentAddr, mut)
}

// StartAsideBranch allocates a new isolated aside-<uuid> subgraph anchored on the active primary track
// without mutating ActiveBranch, writing EventBranchAnchor onto the aside and EventBranchFork onto parentBranch.
func (b *SessionBrancher) StartAsideBranch(
	ctx context.Context,
	explicitForkPoint uuid.UUID,
	sink gate.EventSink,
) (*thinkgraph.ChatAddress, uuid.UUID, error) {
	if b == nil || b.workspaceService == nil || b.subGraphs == nil {
		return nil, uuid.Nil(), fmt.Errorf("session brancher dependencies are not initialized")
	}
	if b.graphRepo == nil {
		return nil, uuid.Nil(), fmt.Errorf("graph repository is nil")
	}

	parentBranch := b.activeParentTrack()
	parentAddr, err := b.subGraphs.ResolveBranch(parentBranch)
	if err != nil {
		return nil, uuid.Nil(), fmt.Errorf("resolving parent branch %q for aside: %w", parentBranch, err)
	}

	if syncErr := b.workspaceService.SyncGraphContext(ctx, parentAddr); syncErr != nil && b.logger != nil {
		b.logger.WarnContext(ctx, "failed syncing parent branch before starting aside", "branch", parentBranch, "error", syncErr)
	}

	engine := thinkgraph.NewTraversalEngine(b.graphRepo)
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
			if !n.Tombstoned && n.Type != thinkgraph.EventBranchFork && n.Type != thinkgraph.EventBranchAnchor {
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
	asideAddr, err := b.subGraphs.ResolveBranch(asideName)
	if err != nil {
		return nil, uuid.Nil(), fmt.Errorf("allocating aside subgraph %s: %w", asideName, err)
	}

	if err := b.workspaceService.AppendBranchAnchor(ctx, asideAddr, parentBranch, forkPoint); err != nil {
		return nil, uuid.Nil(), fmt.Errorf("appending aside branch anchor: %w", err)
	}

	forkNodeID, err := b.workspaceService.AppendBranchFork(
		ctx,
		parentAddr,
		fmt.Sprintf("Aside forked (%s)", asideName),
		thinkgraph.BranchFork{
			ForkedBranch:  asideName,
			ForkedGraphID: asideAddr.GraphID,
			ParentBranch:  parentBranch,
			ForkPoint:     forkPoint,
			Kind:          thinkgraph.BranchForkAside,
		},
	)
	if err != nil {
		return nil, uuid.Nil(), fmt.Errorf("appending aside branch fork on %s: %w", parentBranch, err)
	}
	if sink != nil && b.broadcaster != nil {
		b.broadcaster.StreamNode(ctx, parentAddr, forkNodeID, sink)
	}

	if b.logger != nil {
		b.logger.InfoContext(ctx, "Started aside branch",
			"space_id", b.spaceID,
			"chat_id", b.chatID,
			"aside_branch", asideName,
			"parent_branch", parentBranch,
			"fork_point", forkPoint,
			"fork_node_id", forkNodeID,
		)
	}

	return asideAddr, forkPoint, nil
}

// ParkAsideBranch marks an unmerged aside branch as AsideStatusIgnored on its parent-track
// EventBranchFork node without polluting the parent timeline with a join node. Parked asides
// remain folded across page reloads while staying appendable at their moving head.
func (b *SessionBrancher) ParkAsideBranch(
	ctx context.Context,
	asideBranch string,
	sink gate.EventSink,
) error {
	topo, err := b.inspectAsideParentTopology(ctx, asideBranch)
	if err != nil {
		return err
	}
	if topo.isSealed {
		return fmt.Errorf("aside branch %q has already rejoined %q and is sealed", strings.TrimSpace(asideBranch), topo.parentBranch)
	}
	if topo.currentStatus == thinkgraph.AsideStatusIgnored {
		return nil
	}
	return b.mutateForkAsideStatus(ctx, topo.parentAddr, topo.forkNodeID, thinkgraph.AsideStatusIgnored, sink)
}

// PrepareAsideTurn enforces causal auditability before appending a new turn to asideBranch:
// any aside already closed by an EventBranchJoin is strictly rejected as sealed, while a parked
// AsideStatusIgnored branch transitions back to AsideStatusOpen at its moving head.
func (b *SessionBrancher) PrepareAsideTurn(
	ctx context.Context,
	asideBranch string,
	sink gate.EventSink,
) error {
	topo, err := b.inspectAsideParentTopology(ctx, asideBranch)
	if err != nil {
		return err
	}
	if topo.isSealed {
		return fmt.Errorf("aside branch %q has already rejoined %q and is sealed", strings.TrimSpace(asideBranch), topo.parentBranch)
	}
	if topo.currentStatus != thinkgraph.AsideStatusOpen {
		if mutErr := b.mutateForkAsideStatus(ctx, topo.parentAddr, topo.forkNodeID, thinkgraph.AsideStatusOpen, sink); mutErr != nil {
			return fmt.Errorf("marking aside branch %s open: %w", asideBranch, mutErr)
		}
	}
	return nil
}

// RejoinAsideBranch permanently seals asideBranch and closes the diamond onto its parent track.
// Every digest produced during an aside rejoin is strictly stamped with DigestKindAside.
func (b *SessionBrancher) RejoinAsideBranch(
	ctx context.Context,
	asideBranch string,
	mode thinkgraph.BranchJoinMode,
	sink gate.EventSink,
) (AsideRejoinResult, error) {
	resolvedMode, err := normalizeRejoinMode(mode)
	if err != nil {
		return AsideRejoinResult{}, err
	}

	topo, err := b.inspectAsideParentTopology(ctx, asideBranch)
	if err != nil {
		return AsideRejoinResult{}, err
	}
	trimmedAside := strings.TrimSpace(asideBranch)
	if topo.isSealed {
		return AsideRejoinResult{}, fmt.Errorf("aside branch %q has already been rejoined into %q", trimmedAside, topo.parentBranch)
	}

	var tipNodeID uuid.UUID
	var asideConversationalEvents []thinkgraph.Event
	for _, n := range topo.asideNodes {
		if n.Type == thinkgraph.EventBranchAnchor {
			continue
		}
		tipNodeID = n.ID
		if n.Type == thinkgraph.EventPrompt || n.Type == thinkgraph.EventModel {
			asideConversationalEvents = append(asideConversationalEvents, n.Event)
		}
	}

	var parentTailID uuid.UUID
	var postForkParentNodes []thinkgraph.Node
	pastFork := topo.forkPoint == uuid.Nil()
	for _, n := range topo.parentNodes {
		if n.Type != thinkgraph.EventBranchFork {
			parentTailID = n.ID
		}
		if n.ID == topo.forkPoint {
			pastFork = true
			continue
		}
		if pastFork && n.Type != thinkgraph.EventBranchFork {
			postForkParentNodes = append(postForkParentNodes, n)
		}
	}

	var createdDigests []thinkgraph.DigestMeta
	var primaryDigestID uuid.UUID
	var compactedIDs []uuid.UUID

	activeThinkState := ""
	if b.host != nil {
		activeThinkState = b.host.ActiveThinkState()
	}

	distillHelper := func(defaultTitle string, events []thinkgraph.Event) ([]thinkgraph.DigestMeta, error) {
		if len(events) == 0 {
			return nil, nil
		}
		effectiveReg := b.resolveEffectiveRegistry(topo.parentAddr)
		if b.digestManager != nil && b.digestManager.client != nil && effectiveReg != nil {
			if ts, ok := effectiveReg.GetThinkState(activeThinkState); ok && ts != nil {
				tsCfg := ts.Config()
				distilled, dErr := b.digestManager.DistillEventsWithKind(
					ctx,
					b.workspaceService,
					topo.parentAddr,
					thinkgraph.DigestKindAside,
					events,
					nil,
					true,
					tsCfg.RoleModelSpec("memory_distiller"),
					tsCfg.RoleSystemPrompt("memory_distiller"),
				)
				if dErr == nil && len(distilled) > 0 {
					return distilled, nil
				}
				if dErr != nil && b.logger != nil {
					b.logger.WarnContext(ctx, "LLM distillation failed during aside rejoin; using deterministic digest fallback", "error", dErr)
				}
			}
		}
		return fallbackSynthesizeDigest(ctx, b.workspaceService, topo.parentAddr, defaultTitle, events)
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
			if b.broadcaster != nil {
				if mutErr := b.broadcaster.MutateAndStream(ctx, topo.parentAddr, mut, cid, sink); mutErr != nil {
					return AsideRejoinResult{}, fmt.Errorf("marking node %s context_compacted: %w", cid, mutErr)
				}
			} else if mutErr := b.workspaceService.SaveMutation(ctx, topo.parentAddr, mut); mutErr != nil {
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
		JoinedGraphID:    topo.asideAddr.GraphID,
		ForkPoint:        topo.forkPoint,
		TipNodeID:        tipNodeID,
		Mode:             resolvedMode,
		DigestID:         primaryDigestID,
		CompactedNodeIDs: compactedIDs,
	}

	joinNodeID, err := b.workspaceService.AppendBranchJoin(ctx, topo.parentAddr, summary, joinPayload, edges)
	if err != nil {
		return AsideRejoinResult{}, fmt.Errorf("appending branch join event: %w", err)
	}

	if err := b.mutateForkAsideStatus(ctx, topo.parentAddr, topo.forkNodeID, thinkgraph.AsideStatusSealed, sink); err != nil && b.logger != nil {
		b.logger.WarnContext(ctx, "failed marking aside fork sealed after join", "aside_branch", trimmedAside, "error", err)
	}

	if sink != nil && b.broadcaster != nil {
		b.broadcaster.StreamNode(ctx, topo.parentAddr, joinNodeID, sink)
	}

	return AsideRejoinResult{
		JoinNodeID:   joinNodeID,
		JoinedBranch: trimmedAside,
		ParentBranch: topo.parentBranch,
		ForkPoint:    topo.forkPoint,
		TipNodeID:    tipNodeID,
		Mode:         resolvedMode,
		Digests:      createdDigests,
	}, nil
}

// ForkMainTrack creates a new primary conversation track (main-<8char>) diverging from the active
// track at targetEventID, records EventBranchFork on the origin track and EventBranchAnchor on the
// new track, and switches ActiveBranch onto the new track.
func (b *SessionBrancher) ForkMainTrack(
	ctx context.Context,
	targetEventID uuid.UUID,
	sink gate.EventSink,
) (string, *thinkgraph.ChatAddress, error) {
	if b == nil || b.workspaceService == nil || b.subGraphs == nil {
		return "", nil, fmt.Errorf("session brancher dependencies are not initialized")
	}
	if b.graphRepo == nil {
		return "", nil, fmt.Errorf("graph repository is nil")
	}

	parentBranch := b.activeParentTrack()
	parentAddr, err := b.subGraphs.ResolveBranch(parentBranch)
	if err != nil {
		return "", nil, fmt.Errorf("resolving parent track %q for fork: %w", parentBranch, err)
	}
	if syncErr := b.workspaceService.SyncGraphContext(ctx, parentAddr); syncErr != nil && b.logger != nil {
		b.logger.WarnContext(ctx, "failed syncing parent track before fork", "branch", parentBranch, "error", syncErr)
	}

	engine := thinkgraph.NewTraversalEngine(b.graphRepo)
	parentTimeline, err := engine.GetFullTimeline(ctx, parentAddr)
	if err != nil {
		return "", nil, fmt.Errorf("loading parent timeline %q for fork: %w", parentBranch, err)
	}

	foundTarget := false
	forkPoint := targetEventID
	for i, n := range parentTimeline {
		if n.ID != targetEventID {
			continue
		}
		foundTarget = true
		if n.Type == thinkgraph.EventPrompt {
			for j := i + 1; j < len(parentTimeline); j++ {
				if parentTimeline[j].Type == thinkgraph.EventPrompt {
					break
				}
				if isCompletedTurnBoundaryNode(parentTimeline[j]) {
					forkPoint = parentTimeline[j].ID
				}
			}
		}
		break
	}
	if !foundTarget {
		return "", nil, fmt.Errorf("fork target %s not found on parent timeline %q", targetEventID, parentBranch)
	}

	newTrackID := thinkgraph.MainForkSubGraphName(uuid.NewV7())
	newAddr, err := b.subGraphs.ResolveBranch(newTrackID)
	if err != nil {
		return "", nil, fmt.Errorf("allocating forked main track %s: %w", newTrackID, err)
	}

	forkNodeID, err := b.workspaceService.AppendBranchFork(
		ctx,
		parentAddr,
		fmt.Sprintf("Forked conversation track %s", newTrackID),
		thinkgraph.BranchFork{
			ForkedBranch:  newTrackID,
			ForkedGraphID: newAddr.GraphID,
			ParentBranch:  parentBranch,
			ForkPoint:     forkPoint,
			Kind:          thinkgraph.BranchForkMain,
		},
	)
	if err != nil {
		return "", nil, fmt.Errorf("appending track fork on %s: %w", parentBranch, err)
	}
	if sink != nil && b.broadcaster != nil {
		b.broadcaster.StreamNode(ctx, parentAddr, forkNodeID, sink)
	}

	if err := b.workspaceService.AppendBranchAnchor(ctx, newAddr, parentBranch, forkPoint); err != nil {
		return "", nil, fmt.Errorf("appending branch anchor on %s: %w", newTrackID, err)
	}

	if b.host != nil {
		if err := b.host.SetActiveBranch(newTrackID); err != nil {
			return "", nil, fmt.Errorf("persisting active branch %s in chat meta: %w", newTrackID, err)
		}
	}

	return newTrackID, newAddr, nil
}
