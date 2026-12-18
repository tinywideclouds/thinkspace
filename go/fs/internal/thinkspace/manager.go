package thinkspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

const ConfigsLocation = "configs"

// DefaultGuidedAutoContinueSeconds is the out-of-the-box server countdown (5 minutes)
// before a paused Guided Epic phase automatically advances when no user activity occurs.
const DefaultGuidedAutoContinueSeconds = 300

const maxChatSlugLength = 48

type EngineFactory func(repoRoot string) workbench.Versioner
type InspectorFactory func(repoRoot string) workbench.Inspector
type WorkspaceFSFactory func(repoRoot string) workbench.WorkspaceFS
type ArchiverFactory func(chatsRoot string) LedgerArchiver
type ConfigScaffolder func(configsDir string)
type ThinkStateConfigScaffolder func(configsDir string, thinkState string) (configPath string, createdOrUpgraded bool, err error)

type spaceSharedEntry struct {
	ready      chan struct{}
	dispatcher *thinkgraph.Dispatcher
	archiver   LedgerArchiver
}

type serviceEntry struct {
	ready   chan struct{}
	service *Service
}

type ServiceManager struct {
	logger                     *slog.Logger
	baseRoot                   string
	engineFactory              EngineFactory
	inspectorFactory           InspectorFactory
	workspaceFSFactory         WorkspaceFSFactory
	archiverFactory            ArchiverFactory
	configScaffolder           ConfigScaffolder
	thinkStateConfigScaffolder ThinkStateConfigScaffolder
	repoCloner                 workbench.RepoCloner
	graphRepo                  thinkgraph.GraphRepository
	virtualRegistry            *workbench.VirtualRegistry
	indexObserver              IndexRootObserver
	spaceShared                map[string]*spaceSharedEntry
	services                   map[string]*serviceEntry
	mu                         sync.RWMutex
}

func NewServiceManager(
	logger *slog.Logger,
	baseRoot string,
	factory EngineFactory,
	graphRepo thinkgraph.GraphRepository,
) *ServiceManager {
	return &ServiceManager{
		logger:          logger,
		baseRoot:        baseRoot,
		engineFactory:   factory,
		graphRepo:       graphRepo,
		virtualRegistry: workbench.NewVirtualRegistry(),
		spaceShared:     make(map[string]*spaceSharedEntry),
		services:        make(map[string]*serviceEntry),
	}
}

func NewServiceManagerWithArchiver(
	logger *slog.Logger,
	baseRoot string,
	engineFactory EngineFactory,
	archiverFactory ArchiverFactory,
	graphRepo thinkgraph.GraphRepository,
) *ServiceManager {
	sm := NewServiceManager(logger, baseRoot, engineFactory, graphRepo)
	sm.archiverFactory = archiverFactory
	return sm
}

func (sm *ServiceManager) AddVirtualProvider(provider workbench.VirtualProvider) {
	if sm == nil || provider == nil {
		return
	}
	sm.mu.Lock()
	if sm.virtualRegistry == nil {
		sm.virtualRegistry = workbench.NewVirtualRegistry()
	}
	reg := sm.virtualRegistry
	sm.mu.Unlock()
	reg.Add(provider)
}

func (sm *ServiceManager) VirtualRegistry() *workbench.VirtualRegistry {
	if sm == nil {
		return nil
	}
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	return sm.virtualRegistry
}

func (sm *ServiceManager) SetIndexRootObserver(obs IndexRootObserver) {
	if sm == nil {
		return
	}
	sm.mu.Lock()
	sm.indexObserver = obs
	sm.mu.Unlock()
}

// SpaceWorkbenchDirectory returns <baseRoot>/<spaceID>/workbench.
func (sm *ServiceManager) SpaceWorkbenchDirectory(spaceID string) string {
	if sm == nil || strings.TrimSpace(spaceID) == "" {
		return ""
	}
	return filepath.Join(sm.baseRoot, strings.TrimSpace(spaceID), WorkbenchLocation)
}

// NotifyWorkbenchCreated notifies the IndexRootObserver that spaceID's workbench exists or added a root.
func (sm *ServiceManager) NotifyWorkbenchCreated(spaceID string) {
	if sm == nil || validateID(spaceID) != nil {
		return
	}
	sm.mu.RLock()
	obs := sm.indexObserver
	sm.mu.RUnlock()
	if obs == nil {
		return
	}
	wbDir := sm.SpaceWorkbenchDirectory(spaceID)
	if err := os.MkdirAll(wbDir, 0o755); err == nil {
		_ = obs.RegisterRoot(spaceID, os.DirFS(wbDir))
	}
}

// NotifyWorkbenchCheck notifies the IndexRootObserver to check spaceID's workbench for changes.
func (sm *ServiceManager) NotifyWorkbenchCheck(ctx context.Context, spaceID string) {
	if sm == nil || validateID(spaceID) != nil {
		return
	}
	sm.mu.RLock()
	obs := sm.indexObserver
	sm.mu.RUnlock()
	if obs == nil {
		return
	}
	if err := obs.CheckRoot(ctx, spaceID); err != nil {
		sm.NotifyWorkbenchCreated(spaceID)
	}
}

// SourceResolver returns a ContextSource resolver scoped to (spaceID, activeRootID).
func (sm *ServiceManager) SourceResolver(spaceID string, activeRootID string) *SourceResolver {
	return &SourceResolver{
		manager:         sm,
		spaceID:         strings.TrimSpace(spaceID),
		activeRootID:    NormalizeSourceRootID(activeRootID),
		virtualRegistry: sm.VirtualRegistry(),
	}
}

func (sm *ServiceManager) SetInspectorFactory(factory InspectorFactory) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	sm.inspectorFactory = factory
}

func (sm *ServiceManager) SetWorkspaceFSFactory(factory WorkspaceFSFactory) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	sm.workspaceFSFactory = factory
}

func (sm *ServiceManager) SetArchiverFactory(factory ArchiverFactory) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	sm.archiverFactory = factory
}

func (sm *ServiceManager) SetConfigScaffolder(scaffolder ConfigScaffolder) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	sm.configScaffolder = scaffolder
}

// SetThinkStateConfigScaffolder registers a lazy per-ThinkState YAML scaffolder invoked
// whenever a space activates, mounts, or transitions into a specific ThinkState.
func (sm *ServiceManager) SetThinkStateConfigScaffolder(scaffolder ThinkStateConfigScaffolder) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	sm.thinkStateConfigScaffolder = scaffolder
}

func (sm *ServiceManager) SetRepoCloner(cloner workbench.RepoCloner) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	sm.repoCloner = cloner
}

// SpaceConfigsDirectory returns the <baseRoot>/<spaceID>/chats/configs directory path.
func (sm *ServiceManager) SpaceConfigsDirectory(spaceID string) string {
	if sm == nil || strings.TrimSpace(spaceID) == "" {
		return ""
	}
	return filepath.Join(sm.baseRoot, strings.TrimSpace(spaceID), "chats", ConfigsLocation)
}

// SourceRootDirectory returns the physical <baseRoot>/<spaceID>/workbench/<rootID> path.
func (sm *ServiceManager) SourceRootDirectory(spaceID string, rootID string) string {
	if sm == nil || strings.TrimSpace(spaceID) == "" {
		return ""
	}
	return filepath.Join(sm.baseRoot, strings.TrimSpace(spaceID), WorkbenchLocation, NormalizeSourceRootID(rootID))
}

// EnsureThinkStateConfig lazily scaffolds <spaceID>/chats/configs/<thinkState>.yaml using the
// configured ThinkStateConfigScaffolder, returning the exact file path on disk.
func (sm *ServiceManager) EnsureThinkStateConfig(spaceID string, thinkState string) (string, bool, error) {
	if sm == nil {
		return "", false, nil
	}
	if err := validateID(spaceID); err != nil {
		return "", false, err
	}
	tsID := strings.TrimSpace(thinkState)
	if tsID == "" {
		return "", false, nil
	}
	sm.mu.RLock()
	scaffolder := sm.thinkStateConfigScaffolder
	sm.mu.RUnlock()
	if scaffolder == nil {
		return "", false, nil
	}
	return scaffolder(sm.SpaceConfigsDirectory(spaceID), tsID)
}

func validateID(id string) error {
	if id == "" || strings.Contains(id, "/") || strings.Contains(id, "\\") || id == "." || id == ".." {
		return fmt.Errorf("invalid identifier: %q", id)
	}
	return nil
}

func validateChatID(id string) error {
	if err := validateID(id); err != nil {
		return err
	}
	if id == ConfigsLocation || strings.HasPrefix(id, ".") {
		return fmt.Errorf("reserved chat identifier: %q", id)
	}
	return nil
}

func validateSourceRootID(id string) error {
	if err := validateID(id); err != nil {
		return err
	}
	if id == "chats" || strings.HasPrefix(id, ".") {
		return fmt.Errorf("reserved source root identifier: %q", id)
	}
	return nil
}

func makeServiceCacheKey(spaceID, rootID string) string {
	return spaceID + ":" + NormalizeSourceRootID(rootID)
}

// SlugifyChatID converts a human-readable chat name into a clean, filesystem- and Git-friendly
// directory identifier (lowercase ASCII alphanumeric and single hyphens, capped at 48 chars).
func SlugifyChatID(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return ""
	}

	var b strings.Builder
	b.Grow(len(lower))
	lastHyphen := false
	for i := 0; i < len(lower); i++ {
		ch := lower[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			b.WriteByte(ch)
			lastHyphen = false
		} else if !lastHyphen && b.Len() > 0 {
			b.WriteByte('-')
			lastHyphen = true
		}
	}

	slug := strings.Trim(b.String(), "-")
	if len(slug) > maxChatSlugLength {
		slug = strings.TrimRight(slug[:maxChatSlugLength], "-")
	}
	if slug == "" || slug == ConfigsLocation || strings.HasPrefix(slug, ".") {
		return ""
	}
	return slug
}

func (sm *ServiceManager) WorkspaceRoot() string {
	return sm.baseRoot
}

func (sm *ServiceManager) GraphRepository() thinkgraph.GraphRepository {
	return sm.graphRepo
}

func (sm *ServiceManager) WorkbenchExplorer(spaceID string) *workbench.Explorer {
	return sm.WorkbenchExplorerForRoot(spaceID, DefaultSourceRootID)
}

func (sm *ServiceManager) WorkbenchExplorerForRoot(spaceID string, rootID string) *workbench.Explorer {
	svc := sm.GetServiceForRoot(spaceID, rootID)
	if svc == nil {
		return nil
	}
	return svc.Explorer(spaceID)
}

func (sm *ServiceManager) getOrInitSpaceShared(spaceID string) *spaceSharedEntry {
	sm.mu.RLock()
	shared, exists := sm.spaceShared[spaceID]
	sm.mu.RUnlock()
	if exists {
		<-shared.ready
		return shared
	}

	sm.mu.Lock()
	if shared, exists = sm.spaceShared[spaceID]; exists {
		sm.mu.Unlock()
		<-shared.ready
		return shared
	}
	archiverFactory := sm.archiverFactory
	configScaffolder := sm.configScaffolder
	tsConfigScaffolder := sm.thinkStateConfigScaffolder
	state, stateErr := sm.getSpaceStateLocked(spaceID)
	shared = &spaceSharedEntry{ready: make(chan struct{})}
	sm.spaceShared[spaceID] = shared
	sm.mu.Unlock()

	spaceRoot := filepath.Join(sm.baseRoot, spaceID)
	chatsDirectory := filepath.Join(spaceRoot, "chats")
	configsDirectory := filepath.Join(chatsDirectory, ConfigsLocation)

	// Alpha Migration: transparently move any flat <spaceID>/workbench/* single-root files into <spaceID>/workbench/main/.
	if migrated, migErr := MigrateAlphaWorkbenchDir(spaceRoot, state); migErr != nil && sm.logger != nil {
		sm.logger.Warn("alpha workbench directory migration warning", "space_id", spaceID, "error", migErr)
	} else if migrated && sm.logger != nil {
		sm.logger.Info("migrated legacy flat workbench into workbench/main", "space_id", spaceID)
	}

	if configScaffolder != nil {
		configScaffolder(configsDirectory)
	}
	if stateErr == nil && tsConfigScaffolder != nil {
		if state.ThinkState != "" {
			_, _, _ = tsConfigScaffolder(configsDirectory, state.ThinkState)
		}
		for _, r := range state.Roots {
			for _, ts := range r.ThinkStates {
				if ts != "" {
					_, _, _ = tsConfigScaffolder(configsDirectory, ts)
				}
			}
		}
	}

	if archiverFactory != nil {
		shared.archiver = archiverFactory(chatsDirectory)
	}
	if sm.graphRepo != nil {
		graphStore := thinkgraph.NewGraphStore(sm.graphRepo, nil)
		ledger := thinkgraph.NewFileLedger(1000, sm.baseRoot)
		shared.dispatcher = thinkgraph.NewDispatcher(sm.logger, graphStore, ledger)
	}

	sm.NotifyWorkbenchCreated(spaceID)

	close(shared.ready)
	return shared
}

// GetService returns the workspace Service bound to the ThinkSpace's default "main" SourceRoot.
func (sm *ServiceManager) GetService(spaceID string) *Service {
	return sm.GetServiceForRoot(spaceID, DefaultSourceRootID)
}

// GetServiceForRoot returns the workspace Service bound to <spaceID>/workbench/<rootID>
// (defaulting empty rootID to "main"), sharing the space's conversational Dispatcher and LedgerArchiver.
func (sm *ServiceManager) GetServiceForRoot(spaceID string, rootID string) *Service {
	if err := validateID(spaceID); err != nil {
		if sm.logger != nil {
			sm.logger.Error("invalid space ID requested", "space_id", spaceID, "error", err)
		}
		return nil
	}
	normRoot := NormalizeSourceRootID(rootID)
	if err := validateSourceRootID(normRoot); err != nil {
		if sm.logger != nil {
			sm.logger.Error("invalid source root ID requested", "space_id", spaceID, "root_id", rootID, "error", err)
		}
		return nil
	}

	cacheKey := makeServiceCacheKey(spaceID, normRoot)

	sm.mu.RLock()
	entry, exists := sm.services[cacheKey]
	sm.mu.RUnlock()
	if exists {
		<-entry.ready
		return entry.service
	}

	// Ensure space-wide migration, config scaffolding, Dispatcher, and LedgerArchiver run once first.
	shared := sm.getOrInitSpaceShared(spaceID)

	sm.mu.Lock()
	if entry, exists = sm.services[cacheKey]; exists {
		sm.mu.Unlock()
		<-entry.ready
		return entry.service
	}
	inspectorFactory := sm.inspectorFactory
	workspaceFSFactory := sm.workspaceFSFactory
	configScaffolder := sm.configScaffolder
	virtualRegistry := sm.virtualRegistry
	state, stateErr := sm.getSpaceStateLocked(spaceID)
	entry = &serviceEntry{ready: make(chan struct{})}
	sm.services[cacheKey] = entry
	sm.mu.Unlock()

	rootDirectory := sm.SourceRootDirectory(spaceID, normRoot)
	if err := os.MkdirAll(rootDirectory, 0755); err != nil && sm.logger != nil {
		sm.logger.Error("failed to create source root directory", "space_id", spaceID, "root_id", normRoot, "error", err)
	}

	var engine workbench.Versioner
	if sm.engineFactory != nil {
		engine = sm.engineFactory(rootDirectory)
	}

	var inspector workbench.Inspector
	if inspectorFactory != nil {
		inspector = inspectorFactory(rootDirectory)
	}

	var wsFS workbench.WorkspaceFS
	if workspaceFSFactory != nil {
		wsFS = workspaceFSFactory(rootDirectory)
	}

	svc := NewService(sm.logger, engine, sm.baseRoot, shared.dispatcher)
	svc.SetSourceRoot(normRoot, rootDirectory)
	if inspector != nil {
		svc.SetWorkbenchInspector(inspector)
	}
	if wsFS != nil {
		svc.SetWorkspaceFS(wsFS)
	}
	svc.SetVirtualRegistry(virtualRegistry)
	svc.SetLedgerArchiver(shared.archiver)
	svc.SetConfigScaffolder(configScaffolder)
	svc.SetWorkbenchChangeHook(func(hookCtx context.Context) {
		sm.NotifyWorkbenchCheck(hookCtx, spaceID)
	})

	if stateErr == nil {
		rootCfg := state.EffectiveRoot(normRoot)
		if rootCfg.DefaultBranch != "" {
			svc.SetDefaultBranch(rootCfg.DefaultBranch)
		}
	}

	entry.service = svc
	close(entry.ready)
	return entry.service
}

// CreateOrCloneRoot creates or clones a SourceRoot under <spaceID>/workbench/<root.ID>/,
// persists it in space.json, lazily scaffolds any declared ThinkState YAMLs into chats/configs/,
// and initializes its active root Service.
func (sm *ServiceManager) CreateOrCloneRoot(ctx context.Context, spaceID string, root SourceRoot) (SourceRoot, error) {
	if err := validateID(spaceID); err != nil {
		return SourceRoot{}, err
	}

	clean := root.Clone()
	if err := validateSourceRootID(clean.ID); err != nil {
		return SourceRoot{}, err
	}

	sm.mu.RLock()
	state, err := sm.getSpaceStateLocked(spaceID)
	cloner := sm.repoCloner
	sm.mu.RUnlock()
	if err != nil {
		return SourceRoot{}, fmt.Errorf("reading space state: %w", err)
	}

	for _, existing := range state.Roots {
		if existing.NormalizedID() == clean.ID && clean.ID != DefaultSourceRootID {
			return SourceRoot{}, fmt.Errorf("source root %q already exists in space %q", clean.ID, spaceID)
		}
	}
	if clean.ID == DefaultSourceRootID {
		if existingMain, hasExplicitMain := state.Root(DefaultSourceRootID); hasExplicitMain && len(state.Roots) > 0 && existingMain.RepoURL != "" && clean.RepoURL != "" {
			return SourceRoot{}, fmt.Errorf("source root %q is already configured with repository %q", clean.ID, existingMain.RepoURL)
		}
	}

	spaceRoot := filepath.Join(sm.baseRoot, spaceID)
	if _, migErr := MigrateAlphaWorkbenchDir(spaceRoot, state); migErr != nil && sm.logger != nil {
		sm.logger.Warn("alpha workbench migration warning during CreateOrCloneRoot", "space_id", spaceID, "error", migErr)
	}

	destDir := sm.SourceRootDirectory(spaceID, clean.ID)
	if clean.RepoURL != "" {
		if _, statErr := os.Stat(filepath.Join(destDir, ".git")); errors.Is(statErr, os.ErrNotExist) {
			if cloner == nil {
				return SourceRoot{}, fmt.Errorf("source root %q does not exist at %s and no repo cloner is configured", clean.ID, destDir)
			}
			if err := os.MkdirAll(filepath.Dir(destDir), 0755); err != nil {
				return SourceRoot{}, fmt.Errorf("creating workbench parent directory: %w", err)
			}
			if cloneErr := cloner(ctx, clean.RepoURL, clean.DefaultBranch, destDir); cloneErr != nil {
				return SourceRoot{}, fmt.Errorf("cloning source root %q from %s: %w", clean.ID, clean.RepoURL, cloneErr)
			}
		}
	} else {
		if err := os.MkdirAll(destDir, 0755); err != nil {
			return SourceRoot{}, fmt.Errorf("creating source root directory %s: %w", destDir, err)
		}
	}

	if err := sm.UpdateSpaceState(spaceID, func(s *SpaceState) {
		// Ensure default "main" root is explicitly present before appending a secondary root.
		if clean.ID != DefaultSourceRootID && len(s.Roots) == 0 {
			s.UpsertRoot(s.synthesizedMainRoot())
		}
		s.UpsertRoot(clean)
		if s.ThinkState == "" && len(clean.ThinkStates) > 0 {
			s.ThinkState = clean.ThinkStates[0]
		}
	}); err != nil {
		return SourceRoot{}, fmt.Errorf("persisting source root in space.json: %w", err)
	}

	for _, ts := range clean.ThinkStates {
		_, _, _ = sm.EnsureThinkStateConfig(spaceID, ts)
	}

	if svc := sm.GetServiceForRoot(spaceID, clean.ID); svc != nil && clean.DefaultBranch != "" {
		svc.SetDefaultBranch(clean.DefaultBranch)
	}

	sm.NotifyWorkbenchCreated(spaceID)
	sm.NotifyWorkbenchCheck(ctx, spaceID)

	return clean, nil
}

// UpdateRoot mutates an existing (or default "main") SourceRoot in space.json and syncs any active Service.
func (sm *ServiceManager) UpdateRoot(spaceID string, rootID string, updateFn func(*SourceRoot)) (SourceRoot, error) {
	if err := validateID(spaceID); err != nil {
		return SourceRoot{}, err
	}
	normID := NormalizeSourceRootID(rootID)
	if err := validateSourceRootID(normID); err != nil {
		return SourceRoot{}, err
	}

	var updated SourceRoot
	err := sm.UpdateSpaceState(spaceID, func(s *SpaceState) {
		cur := s.EffectiveRoot(normID)
		updateFn(&cur)
		cur.ID = normID
		updated = cur.Clone()
		s.UpsertRoot(updated)
		if s.ThinkState == "" && len(updated.ThinkStates) > 0 {
			s.ThinkState = updated.ThinkStates[0]
		}
	})
	if err != nil {
		return SourceRoot{}, err
	}

	for _, ts := range updated.ThinkStates {
		_, _, _ = sm.EnsureThinkStateConfig(spaceID, ts)
	}

	sm.mu.RLock()
	entry, exists := sm.services[makeServiceCacheKey(spaceID, normID)]
	sm.mu.RUnlock()
	if exists {
		<-entry.ready
		if entry.service != nil && updated.DefaultBranch != "" {
			entry.service.SetDefaultBranch(updated.DefaultBranch)
		}
	}

	return updated, nil
}

// ListRoots returns all SourceRoots configured for spaceID (always including at least "main").
func (sm *ServiceManager) ListRoots(spaceID string) ([]SourceRoot, error) {
	state, err := sm.GetSpaceState(spaceID)
	if err != nil {
		return nil, err
	}
	return state.EffectiveRoots(), nil
}

// Deprecated: MountRepo wraps CreateOrCloneRoot during the Phase 1 -> Phase 3 API transition.
func (sm *ServiceManager) MountRepo(ctx context.Context, spaceID string, mount workbench.RepoMount) error {
	name := strings.TrimSpace(mount.Name)
	if err := validateSourceRootID(name); err != nil {
		return err
	}
	repoURL := strings.TrimSpace(mount.RepoURL)
	if repoURL == "" {
		return fmt.Errorf("repo_url is required")
	}
	var states []string
	if ts := strings.TrimSpace(mount.ThinkState); ts != "" {
		states = []string{ts}
	}
	_, err := sm.CreateOrCloneRoot(ctx, spaceID, SourceRoot{
		ID:            name,
		Name:          name,
		RepoURL:       repoURL,
		DefaultBranch: strings.TrimSpace(mount.DefaultBranch),
		ThinkStates:   states,
	})
	return err
}

// Deprecated: ListRepos maps non-default or cloned SourceRoots to RepoMount during the Phase 1 -> Phase 3 API transition.
func (sm *ServiceManager) ListRepos(spaceID string) ([]workbench.RepoMount, error) {
	state, err := sm.GetSpaceState(spaceID)
	if err != nil {
		return nil, err
	}
	var out []workbench.RepoMount
	for _, r := range state.Roots {
		if r.ID == DefaultSourceRootID && r.RepoURL == "" {
			continue
		}
		var ts string
		if len(r.ThinkStates) > 0 {
			ts = r.ThinkStates[0]
		}
		out = append(out, workbench.RepoMount{
			Name:          r.ID,
			RepoURL:       r.RepoURL,
			DefaultBranch: r.DefaultBranch,
			ThinkState:    ts,
		})
	}
	if out == nil {
		return []workbench.RepoMount{}, nil
	}
	return out, nil
}

func (sm *ServiceManager) ListSpaces(ctx context.Context) ([]string, error) {
	entries, err := os.ReadDir(sm.baseRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []string{}, nil
		}
		return nil, fmt.Errorf("reading base directory: %w", err)
	}

	var spaces []string
	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			spaces = append(spaces, entry.Name())
		}
	}
	return spaces, nil
}

func (sm *ServiceManager) getSpaceStateLocked(spaceID string) (SpaceState, error) {
	var state SpaceState
	path := filepath.Join(sm.baseRoot, spaceID, "space.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return state, nil
		}
		return state, err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return state, fmt.Errorf("unmarshaling space state: %w", err)
	}
	MigrateAlphaSpaceState(&state)
	return state, nil
}

func (sm *ServiceManager) GetSpaceState(spaceID string) (SpaceState, error) {
	if err := validateID(spaceID); err != nil {
		return SpaceState{}, err
	}
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	return sm.getSpaceStateLocked(spaceID)
}

func (sm *ServiceManager) UpdateSpaceState(spaceID string, updateFn func(*SpaceState)) error {
	if err := validateID(spaceID); err != nil {
		return err
	}
	sm.mu.Lock()
	defer sm.mu.Unlock()

	state, err := sm.getSpaceStateLocked(spaceID)
	if err != nil {
		return fmt.Errorf("reading existing space state: %w", err)
	}

	updateFn(&state)
	MigrateAlphaSpaceState(&state)

	path := filepath.Join(sm.baseRoot, spaceID, "space.json")
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling space state: %w", err)
	}

	if err := writeFileAtomic(path, data); err != nil {
		return fmt.Errorf("writing space state: %w", err)
	}

	return nil
}

func defaultSpaceSettings() SpaceSettings {
	return SpaceSettings{
		ReviewPolicy: ReviewPolicySettings{
			Active:         true,
			MinTokens:      200,
			IncludePersona: false,
		},
		WorkerReviewPolicy: ReviewPolicySettings{
			Active:         true,
			MinTokens:      200,
			IncludePersona: false,
		},
		Bundle: BundleSettings{
			MaxWorkingMemoryEvents: 50,
			IncludeMapbookOnBoot:   true,
		},
		AllowGuidedEpic:           true,
		AllowAgenticEpic:          false,
		GuidedAutoContinueSeconds: DefaultGuidedAutoContinueSeconds,
	}
}

func normalizeSpaceSettings(settings *SpaceSettings) {
	switch strings.ToLower(strings.TrimSpace(settings.ChallengeTrigger)) {
	case "off", "on_demand", "auto_before_review":
		settings.ChallengeTrigger = strings.ToLower(strings.TrimSpace(settings.ChallengeTrigger))
	default:
		settings.ChallengeTrigger = ""
	}

	switch strings.ToLower(strings.TrimSpace(settings.ChallengeRetention)) {
	case "ephemeral", "keep_on_fix", "keep_always":
		settings.ChallengeRetention = strings.ToLower(strings.TrimSpace(settings.ChallengeRetention))
	default:
		settings.ChallengeRetention = ""
	}

	settings.LLMFallback.Policy = strings.ToLower(strings.TrimSpace(settings.LLMFallback.Policy))
	settings.LLMFallback.Until = strings.TrimSpace(settings.LLMFallback.Until)
	settings.ImagePolicy = NormalizeImagePolicy(settings.ImagePolicy)
}

func (sm *ServiceManager) getSpaceSettingsLocked(spaceID string) (SpaceSettings, error) {
	settings := defaultSpaceSettings()
	path := filepath.Join(sm.baseRoot, spaceID, "settings.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return settings, nil
		}
		return SpaceSettings{}, err
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		return SpaceSettings{}, fmt.Errorf("unmarshaling space settings: %w", err)
	}
	if settings.GuidedAutoContinueSeconds < 0 {
		settings.GuidedAutoContinueSeconds = 0
	}
	normalizeSpaceSettings(&settings)
	return settings, nil
}

func (sm *ServiceManager) UpdateSpaceSettings(spaceID string, updateFn func(*SpaceSettings)) error {
	if err := validateID(spaceID); err != nil {
		return err
	}
	sm.mu.Lock()
	defer sm.mu.Unlock()

	settings, err := sm.getSpaceSettingsLocked(spaceID)
	if err != nil {
		return fmt.Errorf("reading existing space settings: %w", err)
	}

	updateFn(&settings)
	if settings.GuidedAutoContinueSeconds < 0 {
		settings.GuidedAutoContinueSeconds = 0
	}
	normalizeSpaceSettings(&settings)

	path := filepath.Join(sm.baseRoot, spaceID, "settings.json")
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling space settings: %w", err)
	}

	if err := writeFileAtomic(path, data); err != nil {
		return fmt.Errorf("writing space settings: %w", err)
	}

	return nil
}

func (sm *ServiceManager) GetSpaceSettings(spaceID string) (SpaceSettings, error) {
	if err := validateID(spaceID); err != nil {
		return SpaceSettings{}, err
	}
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	return sm.getSpaceSettingsLocked(spaceID)
}

func (sm *ServiceManager) listChatsLocked(ctx context.Context, spaceID string) ([]ChatMeta, error) {
	chatsDir := filepath.Join(sm.baseRoot, spaceID, "chats")

	entries, err := os.ReadDir(chatsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []ChatMeta{}, nil
		}
		return nil, fmt.Errorf("reading chats directory: %w", err)
	}

	var chats []ChatMeta
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || entry.Name() == ConfigsLocation {
			continue
		}

		chatID := entry.Name()
		metaPath := filepath.Join(chatsDir, chatID, "meta.json")

		meta := ChatMeta{
			ID:        chatID,
			Name:      chatID,
			CreatedAt: time.Now(),
		}

		if data, readErr := os.ReadFile(metaPath); readErr == nil {
			if unmarshalErr := json.Unmarshal(data, &meta); unmarshalErr != nil && sm.logger != nil {
				sm.logger.WarnContext(ctx, "failed to parse meta.json", "chat_id", chatID, "error", unmarshalErr)
			}
		} else {
			if !errors.Is(readErr, os.ErrNotExist) && sm.logger != nil {
				sm.logger.WarnContext(ctx, "failed to read meta.json", "chat_id", chatID, "error", readErr)
			}
			if info, infoErr := entry.Info(); infoErr == nil {
				meta.CreatedAt = info.ModTime()
			}
		}
		chats = append(chats, meta)
	}

	sort.Slice(chats, func(i, j int) bool {
		return chats[i].CreatedAt.After(chats[j].CreatedAt)
	})

	return chats, nil
}

func (sm *ServiceManager) ListChats(ctx context.Context, spaceID string) ([]ChatMeta, error) {
	if err := validateID(spaceID); err != nil {
		return nil, err
	}
	sm.NotifyWorkbenchCheck(ctx, spaceID)
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	return sm.listChatsLocked(ctx, spaceID)
}

func (sm *ServiceManager) CreateChat(ctx context.Context, spaceID string, requestedName string) (ChatMeta, error) {
	return sm.CreateChatWithOptions(ctx, spaceID, CreateChatOptions{
		Name: requestedName,
	})
}

func (sm *ServiceManager) CreateChatWithOptions(ctx context.Context, spaceID string, opts CreateChatOptions) (ChatMeta, error) {
	if err := validateID(spaceID); err != nil {
		return ChatMeta{}, err
	}

	var explicitRoot string
	if strings.TrimSpace(opts.SourceRoot) != "" {
		normRoot := NormalizeSourceRootID(opts.SourceRoot)
		if err := validateSourceRootID(normRoot); err != nil {
			return ChatMeta{}, err
		}
		if normRoot != DefaultSourceRootID {
			explicitRoot = normRoot
		}
	}
	initialThinkState := strings.TrimSpace(opts.ActiveThinkState)

	sm.mu.Lock()
	scaffolder := sm.configScaffolder
	chats, err := sm.listChatsLocked(ctx, spaceID)
	if err != nil {
		sm.mu.Unlock()
		return ChatMeta{}, err
	}

	name := strings.TrimSpace(opts.Name)
	if name == "" {
		baseName := "New Conversation"
		name = baseName
		counter := 1

		nameExists := func(n string) bool {
			return slices.ContainsFunc(chats, func(chat ChatMeta) bool {
				return chat.Name == n
			})
		}

		for nameExists(name) {
			name = fmt.Sprintf("%s (%d)", baseName, counter)
			counter++
		}
	}

	baseSlug := SlugifyChatID(name)
	if baseSlug == "" {
		baseSlug = "chat"
	}

	chatsDir := filepath.Join(sm.baseRoot, spaceID, "chats")
	existingIDs := make(map[string]bool, len(chats))
	for _, c := range chats {
		existingIDs[c.ID] = true
	}

	idExists := func(candidate string) bool {
		if existingIDs[candidate] {
			return true
		}
		_, statErr := os.Stat(filepath.Join(chatsDir, candidate))
		return statErr == nil
	}

	id := baseSlug
	for idx := 1; idExists(id); idx++ {
		id = fmt.Sprintf("%s_%02d", baseSlug, idx)
	}

	meta := ChatMeta{
		ID:               id,
		Name:             name,
		CreatedAt:        time.Now().UTC(),
		SourceRoot:       explicitRoot,
		ActiveThinkState: initialThinkState,
		ActiveBranch:     thinkgraph.MainSubGraphName,
	}

	metaPath := filepath.Join(chatsDir, id, "meta.json")
	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		sm.mu.Unlock()
		return ChatMeta{}, fmt.Errorf("marshaling meta.json: %w", err)
	}

	if err := writeFileAtomic(metaPath, metaBytes); err != nil {
		sm.mu.Unlock()
		return ChatMeta{}, fmt.Errorf("writing meta.json: %w", err)
	}
	sm.mu.Unlock()

	if scaffolder != nil {
		scaffolder(filepath.Join(sm.baseRoot, spaceID, "chats", ConfigsLocation))
	}
	if initialThinkState != "" && initialThinkState != "intake" {
		_, _, _ = sm.EnsureThinkStateConfig(spaceID, initialThinkState)
	}

	return meta, nil
}

func (sm *ServiceManager) getChatMetaLocked(spaceID, chatID string) (ChatMeta, error) {
	chatsDir := filepath.Join(sm.baseRoot, spaceID, "chats")
	metaPath := filepath.Join(chatsDir, chatID, "meta.json")

	data, err := os.ReadFile(metaPath)
	if err != nil {
		return ChatMeta{}, err
	}

	var meta ChatMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return ChatMeta{}, fmt.Errorf("unmarshaling meta.json: %w", err)
	}
	return meta, nil
}

func (sm *ServiceManager) GetChatMeta(spaceID, chatID string) (ChatMeta, error) {
	if err := validateID(spaceID); err != nil {
		return ChatMeta{}, err
	}
	if err := validateChatID(chatID); err != nil {
		return ChatMeta{}, err
	}
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	return sm.getChatMetaLocked(spaceID, chatID)
}

func (sm *ServiceManager) UpdateChatMeta(spaceID, chatID string, updateFn func(*ChatMeta)) error {
	if err := validateID(spaceID); err != nil {
		return err
	}
	if err := validateChatID(chatID); err != nil {
		return err
	}
	sm.mu.Lock()
	defer sm.mu.Unlock()

	meta, err := sm.getChatMetaLocked(spaceID, chatID)
	if err != nil {
		return err
	}

	updateFn(&meta)
	if normRoot := NormalizeSourceRootID(meta.SourceRoot); normRoot == DefaultSourceRootID {
		meta.SourceRoot = ""
	} else {
		meta.SourceRoot = normRoot
	}

	metaPath := filepath.Join(sm.baseRoot, spaceID, "chats", chatID, "meta.json")
	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling meta.json: %w", err)
	}

	return writeFileAtomic(metaPath, metaBytes)
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("creating directory %s: %w", dir, err)
	}

	tmpFile, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("creating temp file in %s: %w", dir, err)
	}
	tmpName := tmpFile.Name()

	cleanup := func() {
		_ = os.Remove(tmpName)
	}

	if _, writeErr := tmpFile.Write(data); writeErr != nil {
		closeErr := tmpFile.Close()
		cleanup()
		return errors.Join(fmt.Errorf("writing temp file %s: %w", tmpName, writeErr), closeErr)
	}

	if closeErr := tmpFile.Close(); closeErr != nil {
		cleanup()
		return fmt.Errorf("closing temp file %s: %w", tmpName, closeErr)
	}

	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return fmt.Errorf("renaming temp file to %s: %w", path, err)
	}

	return nil
}
