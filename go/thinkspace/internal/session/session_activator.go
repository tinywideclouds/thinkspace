package session

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

const defaultActivationPageLimit = 20

type activationSessionHost interface {
	ActiveBranch() string
	ActiveThinkState() string
	ResolveBranchAddress(branch string) (*thinkgraph.ChatAddress, error)
}

// Activate preflights and hydrates the target branch when opts.Cursor is empty, or performs a
// pure BadgerDB cursor page query when opts.Cursor is non-empty.
func (a *SessionActivator) Activate(
	ctx context.Context,
	opts ActivationOptions,
	emitter telemetry.Emitter,
) (ActivationSnapshot, error) {
	if a == nil || a.host == nil {
		return ActivationSnapshot{}, fmt.Errorf("session activator is not initialized")
	}
	if a.graphRepo == nil {
		return ActivationSnapshot{}, fmt.Errorf("graph repository is nil")
	}

	targetBranch := strings.TrimSpace(opts.Branch)
	if targetBranch == "" {
		targetBranch = a.host.ActiveBranch()
	}
	if targetBranch == "" {
		targetBranch = thinkgraph.MainSubGraphName
	}

	address, err := a.host.ResolveBranchAddress(targetBranch)
	if err != nil {
		return ActivationSnapshot{}, fmt.Errorf("resolving branch %q address: %w", targetBranch, err)
	}

	pageLimit := opts.PageLimit
	if pageLimit <= 0 {
		pageLimit = defaultActivationPageLimit
	}
	cursor := strings.TrimSpace(opts.Cursor)
	engine := thinkgraph.NewTraversalEngine(a.graphRepo)

	// Fast-path 1: Scroll pagination (`cursor != ""`) is a pure BadgerDB read.
	if cursor != "" {
		events, nextCursor, hasMore, pageErr := engine.GetTimelinePage(ctx, address, cursor, pageLimit)
		if pageErr != nil {
			return ActivationSnapshot{}, fmt.Errorf("loading timeline page at cursor %s: %w", cursor, pageErr)
		}
		return ActivationSnapshot{
			Address:      address,
			RecentEvents: events,
			NextCursor:   nextCursor,
			HasMore:      hasMore,
			Digests:      map[string]thinkgraph.DigestMeta{},
		}, nil
	}

	// Step 1: Ledger sync preflight (replays JSONL shards/mutations/digests if Badger is cold, behind, or dirty).
	hydratedFromDisk := false
	if a.workspaceService != nil {
		needsSync, hasDiskEvents, checkErr := a.needsLedgerSync(ctx, address)
		if checkErr != nil && a.logger != nil {
			a.logger.WarnContext(ctx, "preflight sync check returned warning; falling back to SyncGraphContext",
				"space_id", a.spaceID,
				"chat_id", a.chatID,
				"branch", address.SubGraph.Name,
				"error", checkErr,
			)
		}
		if needsSync {
			if hasDiskEvents {
				a.emitSystemTelemetry(emitter, "session_hydrating", "Hydrating chat history from ledger...")
			}
			if syncErr := a.workspaceService.SyncGraphContext(ctx, address); syncErr != nil {
				return ActivationSnapshot{}, fmt.Errorf("syncing chat ledger: %w", syncErr)
			}
			hydratedFromDisk = hasDiskEvents
		}
	}

	// Step 2: Fetch tail timeline page from BadgerDB.
	events, nextCursor, hasMore, err := engine.GetTimelinePage(ctx, address, "", pageLimit)
	if err != nil {
		return ActivationSnapshot{}, fmt.Errorf("loading initial timeline page: %w", err)
	}

	// Step 3: Project HUD AttentionFocus & 3-speed BranchTagState purely from BadgerDB (zero WorkspaceFS / Mapbook / Git HEAD work).
	var focus thinkgraph.AttentionFocus
	var tagState thinkgraph.BranchTagState
	if a.bundleAssembler != nil {
		projected, projErr := a.bundleAssembler.ProjectGraphData(
			ctx,
			address,
			uuid.Nil(),
			a.resolveFocusDepth(address),
		)
		if projErr != nil {
			if a.logger != nil {
				a.logger.WarnContext(ctx, "failed projecting graph focus during activation",
					"space_id", a.spaceID,
					"chat_id", a.chatID,
					"error", projErr,
				)
			}
		} else if projected != nil {
			focus = projected.Focus
			tagState = projected.TagState
		}
	}

	// Step 4: Load initial TOC digests window.
	digestsMap := map[string]thinkgraph.DigestMeta{}
	if opts.DigestLimit != 0 || len(events) > 0 {
		allDigests, dErr := a.graphRepo.GetDigests(ctx, address)
		if dErr != nil {
			if a.logger != nil {
				a.logger.WarnContext(ctx, "failed fetching digests during activation",
					"space_id", a.spaceID,
					"chat_id", a.chatID,
					"error", dErr,
				)
			}
		} else {
			digestsMap = collectVisiblePageDigests(allDigests, events, opts.DigestLimit)
		}
	}

	// Step 5: Guarded orphaned-flow check on primary conversation tracks.
	var orphanedFlow *OrphanedFlow
	if a.orphanRecoverer != nil && thinkgraph.IsMainTrack(address.SubGraph.Name) && len(events) > 0 {
		timelineForOrphanCheck := events
		if hasMore {
			if fullTimeline, fullErr := engine.GetFullTimeline(ctx, address); fullErr == nil {
				timelineForOrphanCheck = fullTimeline
			}
		}
		if hasRecoverableFlowCandidate(timelineForOrphanCheck) {
			if found, ok := a.orphanRecoverer.Find(ctx, timelineForOrphanCheck); ok && found != nil {
				a.emitSystemTelemetry(emitter, "session_recovering_flow", "Recovering interrupted workflow state...")
				orphanedFlow = found
			}
		}
	}

	// Step 6: Reconcile any unanswered tail prompt left behind after a cold server restart / aborted turn.
	if hydratedFromDisk {
		a.reconcileInterruptedTailPrompt(ctx, address, events, orphanedFlow)
	}

	return ActivationSnapshot{
		Address:          address,
		RecentEvents:     events,
		NextCursor:       nextCursor,
		HasMore:          hasMore,
		Focus:            focus,
		TagState:         tagState,
		Digests:          digestsMap,
		HydratedFromDisk: hydratedFromDisk,
		OrphanedFlow:     orphanedFlow,
	}, nil
}

type turnActivityHost interface {
	IsTurnInFlight() bool
}

// ActivationOptions configures either an initial chat/branch activation preflight
// (when Cursor is empty) or a lightweight BadgerDB cursor page fetch (when Cursor is non-empty).
type ActivationOptions struct {
	Branch      string
	Cursor      string
	PageLimit   int
	DigestLimit int
}

// ActivationSnapshot captures the hydrated initial view state (or cursor page) for a chat branch,
// along with its 3-speed BranchTagState and any interrupted OrphanedFlow requiring recovery.
type ActivationSnapshot struct {
	Address          *thinkgraph.ChatAddress
	RecentEvents     []thinkgraph.Node
	NextCursor       string
	HasMore          bool
	Focus            thinkgraph.AttentionFocus
	TagState         thinkgraph.BranchTagState
	Digests          map[string]thinkgraph.DigestMeta
	HydratedFromDisk bool
	OrphanedFlow     *OrphanedFlow
}

// SessionActivator owns preflight readiness when opening or switching to a chat session:
// verifying BadgerDB sync state (including mutations/digests watermarks) against the physical ledger,
// rehydrating cold/stale shards with progress telemetry, reconciling interrupted unanswered tail prompts,
// projecting HUD focus and TOC digests without touching WorkspaceFS/Mapbooks, and checking for orphaned flows.
type SessionActivator struct {
	logger           *slog.Logger
	spaceID          string
	chatID           string
	host             activationSessionHost
	registry         *config.Registry
	workspaceService *thinkspace.Service
	graphRepo        thinkgraph.GraphRepository
	bundleAssembler  *bundle.BundleAssembler
	orphanRecoverer  *OrphanRecoverer
}

func NewSessionActivator(
	logger *slog.Logger,
	spaceID string,
	chatID string,
	host activationSessionHost,
	registry *config.Registry,
	workspaceService *thinkspace.Service,
	graphRepo thinkgraph.GraphRepository,
	bundleAssembler *bundle.BundleAssembler,
	orphanRecoverer *OrphanRecoverer,
) *SessionActivator {
	return &SessionActivator{
		logger:           logger,
		spaceID:          spaceID,
		chatID:           chatID,
		host:             host,
		registry:         registry,
		workspaceService: workspaceService,
		graphRepo:        graphRepo,
		bundleAssembler:  bundleAssembler,
		orphanRecoverer:  orphanRecoverer,
	}
}

func (a *SessionActivator) emitSystemTelemetry(emitter telemetry.Emitter, eventType, message string) {
	if emitter == nil {
		return
	}
	emitter.Emit("system", telemetry.Event{
		ID:        uuid.NewV7(),
		Type:      eventType,
		Timestamp: time.Now().UTC(),
		Message:   message,
	})
}

func (a *SessionActivator) resolveFocusDepth(address *thinkgraph.ChatAddress) int {
	focusDepth := 3
	if a == nil || a.host == nil {
		return focusDepth
	}
	effectiveReg := bundle.ResolveEffectiveRegistry(a.registry, a.workspaceService, address)
	if effectiveReg == nil {
		return focusDepth
	}
	if cfg, ok := effectiveReg.GetConfig(a.host.ActiveThinkState()); ok && cfg.Memory.FocusDepth > 0 {
		return cfg.Memory.FocusDepth
	}
	return focusDepth
}

// needsLedgerSync performs an O(1) preflight check comparing the active branch's manifest.json
// and chat-wide non-event ledger artifact counts (`mutations/`, `digests/`, `contexts/`) against
// BadgerDB's recorded sync state and Dispatcher dirty flags.
func (a *SessionActivator) needsLedgerSync(ctx context.Context, addr *thinkgraph.ChatAddress) (needsSync bool, hasDiskEvents bool, err error) {
	if a.workspaceService == nil {
		return false, false, nil
	}
	disp := a.workspaceService.Dispatcher()
	if a.graphRepo == nil || disp == nil {
		return true, false, nil
	}
	if disp.NeedsRebuild(addr) || disp.NeedsSubGraphSync(addr) {
		return true, true, nil
	}

	wsRoot := a.workspaceService.WorkspaceRoot()
	if strings.TrimSpace(wsRoot) == "" {
		return false, false, nil
	}

	ledgerDir := filepath.Join(wsRoot, addr.ProjectID, "chats", addr.ChatID, "ledger")
	diskManifest, err := thinkgraph.LoadOrRebuildManifest(ledgerDir, addr.SubGraph.Name)
	if err != nil {
		return true, false, fmt.Errorf("checking ledger manifest: %w", err)
	}

	mutCount, digCount, ctxCount, artErr := thinkgraph.CountDiskArtifacts(ledgerDir)
	if artErr != nil {
		return true, diskManifest.TotalEvents > 0, fmt.Errorf("counting ledger artifacts: %w", artErr)
	}
	diskManifest.MutationsCount = mutCount
	diskManifest.DigestsCount = digCount
	diskManifest.ContextsCount = ctxCount

	hasAnyArtifacts := diskManifest.TotalEvents > 0 || mutCount > 0 || digCount > 0 || ctxCount > 0

	graphManifest, err := a.graphRepo.GetSyncState(ctx, addr)
	if err != nil {
		return true, hasAnyArtifacts, fmt.Errorf("checking graph sync state: %w", err)
	}

	if graphManifest == nil {
		if !hasAnyArtifacts {
			_ = a.graphRepo.SetSyncState(ctx, addr, *diskManifest)
			return false, false, nil
		}
		return true, true, nil
	}

	if graphManifest.TotalEvents != diskManifest.TotalEvents ||
		graphManifest.MutationsCount != diskManifest.MutationsCount ||
		graphManifest.DigestsCount != diskManifest.DigestsCount ||
		graphManifest.ContextsCount != diskManifest.ContextsCount {
		return true, hasAnyArtifacts, nil
	}
	return false, false, nil
}

// reconcileInterruptedTailPrompt inspects the tail of a newly cold-hydrated primary track when
// no turn is currently in flight and stamps `delivery_status: "interrupted"` onto any orphaned
// unanswered prompt so a reloaded UI offers Retry instead of displaying a phantom loading skeleton.
func (a *SessionActivator) reconcileInterruptedTailPrompt(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	events []thinkgraph.Node,
	orphanedFlow *OrphanedFlow,
) {
	if a == nil || a.workspaceService == nil || address == nil || len(events) == 0 || orphanedFlow != nil {
		return
	}
	if !thinkgraph.IsMainTrack(address.SubGraph.Name) {
		return
	}
	if activity, ok := a.host.(turnActivityHost); ok && activity.IsTurnInFlight() {
		return
	}

	targetIdx := -1
	for i := len(events) - 1; i >= 0; i-- {
		n := events[i]
		if n.IsHidden() || isNonReplyStructuralTimelineNode(n.Type) {
			continue
		}
		if n.Type == thinkgraph.EventPrompt && strings.TrimSpace(n.Metadata["delivery_status"]) == "" {
			targetIdx = i
		}
		break
	}
	if targetIdx < 0 {
		return
	}

	targetID := events[targetIdx].ID
	const interruptedReason = "Turn interrupted before completion. Retry to continue."
	mut := thinkgraph.MetadataMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  targetID,
			Type:      thinkgraph.MutationMetadata,
			Timestamp: time.Now().UTC(),
		},
		Metadata: map[string]string{
			"delivery_status": "interrupted",
			"delivery_error":  interruptedReason,
		},
	}
	if err := a.workspaceService.SaveMutation(ctx, address, mut); err != nil {
		if a.logger != nil {
			a.logger.WarnContext(ctx, "failed reconciling interrupted tail prompt metadata",
				"space_id", a.spaceID,
				"chat_id", a.chatID,
				"prompt_id", targetID,
				"error", err,
			)
		}
		return
	}

	if events[targetIdx].Metadata == nil {
		events[targetIdx].Metadata = make(map[string]string, 2)
	} else {
		events[targetIdx].Metadata = maps.Clone(events[targetIdx].Metadata)
	}
	events[targetIdx].Metadata["delivery_status"] = "interrupted"
	events[targetIdx].Metadata["delivery_error"] = interruptedReason
}

func collectVisiblePageDigests(
	allDigests []thinkgraph.DigestMeta,
	_ []thinkgraph.Node,
	digestLimit int,
) map[string]thinkgraph.DigestMeta {
	if len(allDigests) == 0 || digestLimit == 0 {
		return map[string]thinkgraph.DigestMeta{}
	}

	mainDigests := make([]thinkgraph.DigestMeta, 0, len(allDigests))
	for _, d := range allDigests {
		if !d.IsTombstoned() && !d.IsAside() {
			mainDigests = append(mainDigests, d)
		}
	}
	if len(mainDigests) == 0 {
		return map[string]thinkgraph.DigestMeta{}
	}

	sort.Slice(mainDigests, func(i, j int) bool {
		return mainDigests[i].ID.String() < mainDigests[j].ID.String()
	})

	selected := make(map[string]thinkgraph.DigestMeta)
	if digestLimit < 0 || len(mainDigests) <= digestLimit {
		for _, d := range mainDigests {
			selected[d.ID.String()] = d
		}
		return selected
	}

	// Always retain sticky main digests, then fill up to digestLimit with the newest main chapters.
	for _, d := range mainDigests {
		if d.IsSticky {
			selected[d.ID.String()] = d
		}
	}
	for i := len(mainDigests) - 1; i >= 0 && len(selected) < digestLimit; i-- {
		d := mainDigests[i]
		selected[d.ID.String()] = d
	}

	return selected
}