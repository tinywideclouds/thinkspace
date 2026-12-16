package thinkspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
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

func validateRepoMountName(name string) error {
	if err := validateID(name); err != nil {
		return err
	}
	if name == "chats" || strings.HasPrefix(name, ".") {
		return fmt.Errorf("reserved repository mount name: %q", name)
	}
	return nil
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
	svc := sm.GetService(spaceID)
	if svc == nil {
		return nil
	}
	return svc.Explorer(spaceID)
}

func (sm *ServiceManager) GetService(spaceID string) *Service {
	if err := validateID(spaceID); err != nil {
		if sm.logger != nil {
			sm.logger.Error("invalid space ID requested", "space_id", spaceID, "error", err)
		}
		return nil
	}

	sm.mu.RLock()
	entry, exists := sm.services[spaceID]
	sm.mu.RUnlock()
	if exists {
		<-entry.ready
		return entry.service
	}

	sm.mu.Lock()
	if entry, exists = sm.services[spaceID]; exists {
		sm.mu.Unlock()
		<-entry.ready
		return entry.service
	}
	inspectorFactory := sm.inspectorFactory
	workspaceFSFactory := sm.workspaceFSFactory
	archiverFactory := sm.archiverFactory
	configScaffolder := sm.configScaffolder
	tsConfigScaffolder := sm.thinkStateConfigScaffolder
	virtualRegistry := sm.virtualRegistry
	state, stateErr := sm.getSpaceStateLocked(spaceID)
	entry = &serviceEntry{ready: make(chan struct{})}
	sm.services[spaceID] = entry
	sm.mu.Unlock()

	spaceRoot := filepath.Join(sm.baseRoot, spaceID)
	workbenchDirectory := filepath.Join(spaceRoot, WorkbenchLocation)
	chatsDirectory := filepath.Join(spaceRoot, "chats")
	configsDirectory := filepath.Join(chatsDirectory, ConfigsLocation)
	if err := os.MkdirAll(workbenchDirectory, 0755); err != nil && sm.logger != nil {
		sm.logger.Error("failed to create workbench directory", "space_id", spaceID, "error", err)
	}

	if configScaffolder != nil {
		configScaffolder(configsDirectory)
	}
	if stateErr == nil && tsConfigScaffolder != nil {
		if state.ThinkState != "" {
			_, _, _ = tsConfigScaffolder(configsDirectory, state.ThinkState)
		}
		for _, r := range state.Repos {
			if r.ThinkState != "" {
				_, _, _ = tsConfigScaffolder(configsDirectory, r.ThinkState)
			}
		}
	}

	var engine workbench.Versioner
	if sm.engineFactory != nil {
		engine = sm.engineFactory(workbenchDirectory)
	}

	var inspector workbench.Inspector
	if inspectorFactory != nil {
		inspector = inspectorFactory(workbenchDirectory)
	}

	var wsFS workbench.WorkspaceFS
	if workspaceFSFactory != nil {
		wsFS = workspaceFSFactory(workbenchDirectory)
	}

	var archiver LedgerArchiver
	if archiverFactory != nil {
		archiver = archiverFactory(chatsDirectory)
	}

	var dispatcher *thinkgraph.Dispatcher
	if sm.graphRepo != nil {
		graphStore := thinkgraph.NewGraphStore(sm.graphRepo, nil)
		ledger := thinkgraph.NewFileLedger(1000, sm.baseRoot)
		dispatcher = thinkgraph.NewDispatcher(sm.logger, graphStore, ledger)
	}

	svc := NewService(sm.logger, engine, sm.baseRoot, dispatcher)
	if inspector != nil {
		svc.SetWorkbenchInspector(inspector)
	}
	if wsFS != nil {
		svc.SetWorkspaceFS(wsFS)
	}
	svc.SetVirtualRegistry(virtualRegistry)
	svc.SetLedgerArchiver(archiver)
	svc.SetConfigScaffolder(configScaffolder)
	if stateErr == nil && state.DefaultBranch != "" {
		svc.SetDefaultBranch(state.DefaultBranch)
	}

	if stateErr == nil && len(state.Repos) > 0 {
		for _, repo := range state.Repos {
			if mountErr := svc.RegisterRepoMount(context.Background(), repo); mountErr != nil && sm.logger != nil {
				sm.logger.Error("failed registering configured repo mount on service init", "space_id", spaceID, "repo", repo.Name, "error", mountErr)
			}
		}
	}

	entry.service = svc
	close(entry.ready)
	return entry.service
}

// MountRepo clones (if needed) and mounts an external Git repository under <spaceID>/workbench/<mount.Name>/,
// persists the mount in space.json, lazily scaffolds <mount.ThinkState>.yaml into chats/configs/,
// and registers it with any active workspace Service.
func (sm *ServiceManager) MountRepo(ctx context.Context, spaceID string, mount workbench.RepoMount) error {
	if err := validateID(spaceID); err != nil {
		return err
	}
	mount.Name = strings.TrimSpace(mount.Name)
	mount.RepoURL = strings.TrimSpace(mount.RepoURL)
	mount.DefaultBranch = strings.TrimSpace(mount.DefaultBranch)
	mount.ThinkState = strings.TrimSpace(mount.ThinkState)

	if err := validateRepoMountName(mount.Name); err != nil {
		return err
	}
	if mount.RepoURL == "" {
		return fmt.Errorf("repo_url is required")
	}

	sm.mu.RLock()
	state, err := sm.getSpaceStateLocked(spaceID)
	cloner := sm.repoCloner
	sm.mu.RUnlock()
	if err != nil {
		return fmt.Errorf("reading space state: %w", err)
	}

	for _, existing := range state.Repos {
		if existing.Name == mount.Name {
			return fmt.Errorf("repository %q is already mounted in space %q", mount.Name, spaceID)
		}
	}

	workbenchDir := filepath.Join(sm.baseRoot, spaceID, WorkbenchLocation)
	if err := os.MkdirAll(workbenchDir, 0755); err != nil {
		return fmt.Errorf("creating workbench directory: %w", err)
	}

	destDir := filepath.Join(workbenchDir, mount.Name)
	if _, statErr := os.Stat(filepath.Join(destDir, ".git")); errors.Is(statErr, os.ErrNotExist) {
		if cloner == nil {
			return fmt.Errorf("repository %q does not exist at %s and no repo cloner is configured", mount.Name, destDir)
		}
		if cloneErr := cloner(ctx, mount.RepoURL, mount.DefaultBranch, destDir); cloneErr != nil {
			return fmt.Errorf("cloning repository %q from %s: %w", mount.Name, mount.RepoURL, cloneErr)
		}
	}

	if err := sm.UpdateSpaceState(spaceID, func(s *SpaceState) {
		for _, existing := range s.Repos {
			if existing.Name == mount.Name {
				return
			}
		}
		s.Repos = append(s.Repos, mount)
		if s.ThinkState == "" && mount.ThinkState != "" {
			s.ThinkState = mount.ThinkState
		}
	}); err != nil {
		return fmt.Errorf("persisting repo mount in space.json: %w", err)
	}

	if mount.ThinkState != "" {
		_, _, _ = sm.EnsureThinkStateConfig(spaceID, mount.ThinkState)
	}

	sm.mu.RLock()
	entry, exists := sm.services[spaceID]
	sm.mu.RUnlock()
	if exists {
		<-entry.ready
		if entry.service != nil {
			if regErr := entry.service.RegisterRepoMount(ctx, mount); regErr != nil {
				return fmt.Errorf("registering repo mount on active service: %w", regErr)
			}
		}
	}

	return nil
}

// ListRepos returns the configured repository mounts for a ThinkSpace.
func (sm *ServiceManager) ListRepos(spaceID string) ([]workbench.RepoMount, error) {
	state, err := sm.GetSpaceState(spaceID)
	if err != nil {
		return nil, err
	}
	if state.Repos == nil {
		return []workbench.RepoMount{}, nil
	}
	return state.Repos, nil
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
	state.Runtime = state.NormalizedRuntime()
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
	state.Runtime = state.NormalizedRuntime()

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
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	return sm.listChatsLocked(ctx, spaceID)
}

func (sm *ServiceManager) CreateChat(ctx context.Context, spaceID string, requestedName string) (ChatMeta, error) {
	if err := validateID(spaceID); err != nil {
		return ChatMeta{}, err
	}
	sm.mu.Lock()
	scaffolder := sm.configScaffolder
	chats, err := sm.listChatsLocked(ctx, spaceID)
	if err != nil {
		sm.mu.Unlock()
		return ChatMeta{}, err
	}

	name := strings.TrimSpace(requestedName)
	if name == "" {
		baseName := "New Conversation"
		name = baseName
		counter := 1

		nameExists := func(n string) bool {
			for _, chat := range chats {
				if chat.Name == n {
					return true
				}
			}
			return false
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
		ID:           id,
		Name:         name,
		CreatedAt:    time.Now().UTC(),
		ActiveBranch: thinkgraph.MainSubGraphName,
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
