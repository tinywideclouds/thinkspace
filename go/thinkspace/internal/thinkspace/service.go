package thinkspace

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

var ErrGraphMismatch = errors.New("physical ledger mismatch detected (Git history was altered). The fast-graph index must be rebuilt")

func normalizeBareCandidateID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, "refs/heads/")
	trimmed = strings.TrimPrefix(trimmed, "refs/tags/")
	trimmed = strings.TrimPrefix(trimmed, "candidate/")
	trimmed = strings.TrimPrefix(trimmed, "proposal-")
	return strings.TrimSpace(trimmed)
}

type Service struct {
	logger             *slog.Logger
	engine             workbench.Versioner
	inspector          workbench.Inspector
	workspaceFS        workbench.WorkspaceFS
	virtualRegistry    *workbench.VirtualRegistry
	archiver           LedgerArchiver
	configScaffolder   ConfigScaffolder
	onWorkbenchChanged func(ctx context.Context)
	workspaceRoot      string
	sourceRootID       string
	sourceRootDir      string
	dispatcher         *thinkgraph.Dispatcher
	defaultBranch      string
}

func NewService(
	logger *slog.Logger,
	engine workbench.Versioner,
	workspaceRoot string,
	dispatcher *thinkgraph.Dispatcher,
) *Service {
	var insp workbench.Inspector
	if engineInsp, ok := engine.(workbench.Inspector); ok {
		insp = engineInsp
	}
	var wsFS workbench.WorkspaceFS
	if engineFS, ok := engine.(workbench.WorkspaceFS); ok {
		wsFS = engineFS
	}
	return &Service{
		logger:        logger,
		engine:        engine,
		inspector:     insp,
		workspaceFS:   wsFS,
		workspaceRoot: workspaceRoot,
		dispatcher:    dispatcher,
		defaultBranch: workbench.DefaultBaseBranch,
	}
}

// ============================================================================
// 1. Core Workspace Lifecycle & Configuration
// ============================================================================

func (s *Service) SetSourceRoot(rootID string, rootDir string) {
	if s == nil {
		return
	}
	s.sourceRootID = NormalizeSourceRootID(rootID)
	s.sourceRootDir = strings.TrimSpace(rootDir)
}

func (s *Service) SourceRoot() string {
	if s == nil {
		return DefaultSourceRootID
	}
	return NormalizeSourceRootID(s.sourceRootID)
}

func (s *Service) SetWorkbenchInspector(inspector workbench.Inspector) {
	if s != nil {
		s.inspector = inspector
	}
}

func (s *Service) SetWorkspaceFS(fs workbench.WorkspaceFS) {
	if s != nil {
		s.workspaceFS = fs
	}
}

func (s *Service) SetLedgerArchiver(archiver LedgerArchiver) {
	if s != nil {
		s.archiver = archiver
	}
}

func (s *Service) SetConfigScaffolder(scaffolder ConfigScaffolder) {
	if s != nil {
		s.configScaffolder = scaffolder
	}
}

func (s *Service) SetWorkbenchChangeHook(fn func(ctx context.Context)) {
	if s != nil {
		s.onWorkbenchChanged = fn
	}
}

func (s *Service) SetDefaultBranch(branch string) {
	if trimmed := strings.TrimSpace(branch); trimmed != "" {
		s.defaultBranch = trimmed
	}
}

func (s *Service) DefaultBranch() string {
	if s == nil || strings.TrimSpace(s.defaultBranch) == "" {
		return workbench.DefaultBaseBranch
	}
	return strings.TrimSpace(s.defaultBranch)
}

func (s *Service) effectiveBranch(baseBranch string) string {
	if trimmed := strings.TrimSpace(baseBranch); trimmed != "" {
		return trimmed
	}
	return s.DefaultBranch()
}

func (s *Service) SetVirtualRegistry(reg *workbench.VirtualRegistry) {
	if s != nil {
		s.virtualRegistry = reg
	}
}

func (s *Service) VirtualRegistry() *workbench.VirtualRegistry {
	if s == nil {
		return nil
	}
	return s.virtualRegistry
}

func (s *Service) WorkspaceRoot() string {
	return s.workspaceRoot
}

func (s *Service) Dispatcher() *thinkgraph.Dispatcher {
	return s.dispatcher
}

func (s *Service) Graph() thinkgraph.GraphRepository {
	if s.dispatcher != nil && s.dispatcher.GraphStore() != nil {
		return s.dispatcher.GraphStore().Repository()
	}
	return nil
}

func (s *Service) InitializeChat(ctx context.Context, c *thinkgraph.ChatAddress) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}
	if s.engine == nil {
		return fmt.Errorf("workbench versioner is not initialized")
	}

	chatsDir := filepath.Join(s.workspaceRoot, c.ProjectID, "chats")
	chatDir := filepath.Join(chatsDir, c.ChatID)
	ledgerPath := filepath.Join(chatDir, "ledger")

	if s.logger != nil {
		s.logger.InfoContext(ctx, "initializing chat",
			slog.String("id", c.ChatID),
			slog.String("source_root", s.SourceRoot()),
		)
	}

	if err := s.engine.InitWorkbench(ctx, s.DefaultBranch()); err != nil {
		return fmt.Errorf("initializing workbench branch: %w", err)
	}

	if s.configScaffolder != nil {
		s.configScaffolder(filepath.Join(chatsDir, ConfigsLocation))
	}

	for _, dir := range []string{
		filepath.Join(ledgerPath, "logs"),
		filepath.Join(ledgerPath, "digests"),
		filepath.Join(ledgerPath, "mutations"),
		filepath.Join(ledgerPath, "contexts"),
		filepath.Join(ledgerPath, "recipes"),
		filepath.Join(ledgerPath, "blobs"),
	} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return fmt.Errorf("creating chat directory %s: %w", dir, err)
		}
	}

	if s.archiver != nil {
		if err := s.archiver.Init(ctx); err != nil {
			return fmt.Errorf("initializing chat ledger repository: %w", err)
		}
	}

	if err := s.SyncGraphContext(ctx, c); err != nil {
		return fmt.Errorf("failed to sync main timeline graph at boot: %w", err)
	}

	return nil
}

func (s *Service) ArchiveLedger(ctx context.Context, c *thinkgraph.ChatAddress, reason string) (string, error) {
	if c == nil {
		return "", fmt.Errorf("chat address is nil")
	}
	if s.archiver == nil {
		return "", nil
	}

	wbHead := s.WorkbenchHead(ctx)
	sha, err := s.archiver.Commit(ctx, reason, wbHead)
	if err != nil {
		return "", fmt.Errorf("archiving chat ledger: %w", err)
	}
	return sha, nil
}

// ============================================================================
// 2. Graph Syncer Responsibilities (JIT Rehydration & Branch Link Discovery)
// ============================================================================

func (s *Service) scanBranchLinks(ctx context.Context, projectID, chatID, branchName string) (parentBranch string, joinedBranches []string, err error) {
	dirName := thinkgraph.ResolveLogDirName(branchName)
	logsDir := filepath.Join(s.workspaceRoot, projectID, "chats", chatID, "ledger", "logs", dirName)
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil, nil
		}
		return "", nil, fmt.Errorf("reading branch logs directory %s: %w", logsDir, err)
	}
	if len(entries) == 0 {
		return "", nil, nil
	}

	var shards []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
			shards = append(shards, e.Name())
		}
	}
	if len(shards) == 0 {
		return "", nil, nil
	}
	sort.Strings(shards)

	seenJoined := make(map[string]bool)
	for shardIdx, shardName := range shards {
		shardPath := filepath.Join(logsDir, shardName)
		file, openErr := os.Open(shardPath)
		if openErr != nil {
			return "", nil, fmt.Errorf("opening shard %s: %w", shardPath, openErr)
		}
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 64*1024), 10*1024*1024)
		lineIdx := 0
		for scanner.Scan() {
			if len(scanner.Bytes()) == 0 {
				continue
			}
			var ev thinkgraph.Event
			if unmarshalErr := json.Unmarshal(scanner.Bytes(), &ev); unmarshalErr != nil {
				_ = file.Close()
				return "", nil, fmt.Errorf("unmarshaling branch event in %s: %w", shardPath, unmarshalErr)
			}
			if shardIdx == 0 && lineIdx == 0 && ev.Type == thinkgraph.EventBranchAnchor {
				var anchor thinkgraph.BranchAnchor
				if unmarshalErr := json.Unmarshal(ev.Data, &anchor); unmarshalErr != nil {
					_ = file.Close()
					return "", nil, fmt.Errorf("unmarshaling branch anchor data in %s: %w", shardPath, unmarshalErr)
				}
				parentBranch = anchor.ParentBranch
			} else if ev.Type == thinkgraph.EventBranchJoin {
				var join thinkgraph.BranchJoin
				if joinErr := json.Unmarshal(ev.Data, &join); joinErr != nil {
					if s.logger != nil {
						s.logger.WarnContext(ctx, "skipping malformed branch_join payload during link scan", "shard", shardPath, "event_id", ev.ID, "error", joinErr)
					}
				} else if join.JoinedBranch != "" && !seenJoined[join.JoinedBranch] {
					seenJoined[join.JoinedBranch] = true
					joinedBranches = append(joinedBranches, join.JoinedBranch)
				}
			}
			lineIdx++
		}
		scanErr := scanner.Err()
		closeErr := file.Close()
		if scanErr != nil {
			return "", nil, fmt.Errorf("scanning branch events in %s: %w", shardPath, scanErr)
		}
		if closeErr != nil {
			return "", nil, fmt.Errorf("closing shard %s: %w", shardPath, closeErr)
		}
	}
	return parentBranch, joinedBranches, nil
}

func (s *Service) SyncGraphContext(ctx context.Context, chat *thinkgraph.ChatAddress) error {
	if chat == nil {
		return fmt.Errorf("chat address is nil")
	}

	if s.Graph() == nil {
		ledgerPath := filepath.Join(s.workspaceRoot, chat.ProjectID, "chats", chat.ChatID, "ledger")
		if _, err := thinkgraph.LoadOrRebuildManifest(ledgerPath, chat.SubGraph.Name); err != nil {
			return fmt.Errorf("loading or rebuilding ledger manifest: %w", err)
		}
		return nil
	}

	if s.dispatcher == nil {
		return fmt.Errorf("dispatcher is not initialized")
	}

	rehydrator := thinkgraph.NewRehydrator(s.dispatcher.GraphStore(), s.workspaceRoot)

	var branchesToSync []string
	current := chat.SubGraph.Name
	if current == "" {
		current = thinkgraph.MainSubGraphName
	}

	if chat.SubGraph.GraphID.Prefix == thinkgraph.PrefixFlow ||
		chat.SubGraph.GraphID.Prefix == thinkgraph.PrefixEpic ||
		thinkgraph.IsFlowSubGraph(current) ||
		thinkgraph.IsEpicSubGraph(current) {
		branchesToSync = append(branchesToSync, current)
	} else {
		visited := make(map[string]bool)
		queue := []string{current}
		for len(queue) > 0 {
			br := queue[0]
			queue = queue[1:]
			if br == "" || visited[br] {
				continue
			}
			visited[br] = true
			branchesToSync = append([]string{br}, branchesToSync...)

			parentBranch, joinedBranches, err := s.scanBranchLinks(ctx, chat.ProjectID, chat.ChatID, br)
			if err != nil {
				return fmt.Errorf("scanning branch links for %s: %w", br, err)
			}
			if parentBranch != "" && !visited[parentBranch] {
				queue = append(queue, parentBranch)
			}
			for _, jb := range joinedBranches {
				if !visited[jb] {
					queue = append(queue, jb)
				}
			}
		}
	}

	if s.dispatcher.NeedsRebuild(chat) {
		if s.logger != nil {
			s.logger.WarnContext(ctx, "Graph index marked dirty after partial write; rebuilding from ledger (JIT)", "chat_id", chat.ChatID)
		}
		for idx, branchName := range branchesToSync {
			branchAddr := *chat
			branchAddr.SubGraph.Name = branchName
			if idx == 0 {
				if err := rehydrator.Rebuild(ctx, &branchAddr); err != nil {
					return fmt.Errorf("rebuilding dirty graph index for chat %s (%s): %w", chat.ChatID, branchName, err)
				}
				s.dispatcher.MarkRebuilt(&branchAddr)
				continue
			}
			syncRes, checkErr := rehydrator.CheckSync(ctx, &branchAddr)
			if checkErr != nil {
				return fmt.Errorf("sync check after rebuild failed for %s: %w", branchName, checkErr)
			}
			if syncRes.Status == thinkgraph.SyncStatusBehind {
				if ffErr := rehydrator.FastForward(ctx, &branchAddr, syncRes.GraphManifest, syncRes.DiskManifest); ffErr != nil {
					return fmt.Errorf("fast-forwarding linked branch %s after rebuild: %w", branchName, ffErr)
				}
			}
			s.dispatcher.MarkSubGraphSynced(&branchAddr)
		}
		s.dispatcher.MarkRebuilt(chat)
		return nil
	}

	for _, branchName := range branchesToSync {
		branchAddr := *chat
		branchAddr.SubGraph.Name = branchName

		syncRes, err := rehydrator.CheckSync(ctx, &branchAddr)
		if err != nil {
			return fmt.Errorf("sync check failed for %s: %w", branchName, err)
		}

		if syncRes.Status == thinkgraph.SyncStatusBehind {
			if s.logger != nil {
				s.logger.InfoContext(ctx, "Fast-forwarding graph index (JIT)", "subgraph", branchName)
			}
			if err := rehydrator.FastForward(ctx, &branchAddr, syncRes.GraphManifest, syncRes.DiskManifest); err != nil {
				return fmt.Errorf("fast-forward failed for %s: %w", branchName, err)
			}
			s.dispatcher.MarkSubGraphSynced(&branchAddr)
		} else if syncRes.Status == thinkgraph.SyncStatusMismatch {
			if s.logger != nil {
				s.logger.WarnContext(ctx, "History divergence detected; rebuilding graph index (JIT)", "subgraph", branchName)
			}
			if err := rehydrator.Rebuild(ctx, &branchAddr); err != nil {
				return fmt.Errorf("rebuilding graph index for %s: %w", branchName, err)
			}
			s.dispatcher.MarkRebuilt(&branchAddr)
		} else {
			s.dispatcher.MarkSubGraphSynced(&branchAddr)
		}
	}

	return nil
}

// ============================================================================
// 3. Workbench Coordinator Responsibilities (VCS, Sandboxes, Diffs & Readers)
// ============================================================================

// Deprecated: RegisterRepoMount is retained for legacy CompositeVersioner tests; peer SourceRoots use dedicated root Services.
func (s *Service) RegisterRepoMount(ctx context.Context, mount workbench.RepoMount) error {
	if s == nil || s.engine == nil {
		return nil
	}
	mounter, ok := s.engine.(workbench.RepoMounter)
	if !ok {
		return nil
	}
	return mounter.MountRepo(ctx, mount)
}

func (s *Service) WorkbenchDirectory(projectID string) string {
	if s != nil && s.sourceRootDir != "" {
		return s.sourceRootDir
	}
	if s != nil && s.sourceRootID != "" && projectID != "" {
		return filepath.Join(s.workspaceRoot, projectID, WorkbenchLocation, s.sourceRootID)
	}
	return filepath.Join(s.workspaceRoot, projectID, WorkbenchLocation)
}

func (s *Service) Workbench(projectID string) *workbench.Workbench {
	if s == nil || (projectID == "" && s.sourceRootDir == "") {
		return workbench.New("")
	}
	return workbench.New(s.WorkbenchDirectory(projectID))
}

func (s *Service) WorkspaceFS(projectID string) workbench.WorkspaceFS {
	if s != nil && s.workspaceFS != nil {
		return s.workspaceFS
	}
	return s.Workbench(projectID)
}

func (s *Service) Explorer(projectID string) *workbench.Explorer {
	if s == nil {
		return workbench.NewExplorer(nil, nil, nil)
	}
	return workbench.NewExplorer(s.WorkspaceFS(projectID), s.inspector, s.engine).
		WithVirtualRegistry(s.virtualRegistry)
}

func (s *Service) WorkbenchReader(c *thinkgraph.ChatAddress) workbench.FileReader {
	if s == nil || c == nil || c.ProjectID == "" {
		return &WorkbenchReader{}
	}
	return NewWorkbenchReaderWithVirtual(s.WorkspaceFS(c.ProjectID), c.ChatID, s.virtualRegistry)
}

func (s *Service) WorkbenchHeadsMap(ctx context.Context) map[string]string {
	if s == nil || s.engine == nil {
		return nil
	}
	if multi, ok := s.engine.(workbench.MultiHeadInspector); ok {
		heads, err := multi.Heads(ctx)
		if err != nil {
			if s.logger != nil {
				s.logger.WarnContext(ctx, "failed inspecting multi-repo workbench HEAD SHAs", "error", err)
			}
			return nil
		}
		if len(heads) > 0 {
			out := make(map[string]string, len(heads))
			for name, sha := range heads {
				if trimmed := strings.TrimSpace(sha); trimmed != "" {
					if name == WorkbenchLocation && s.sourceRootID != "" {
						out[s.SourceRoot()] = trimmed
					} else {
						out[name] = trimmed
					}
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	if inspector, ok := s.engine.(workbench.HeadInspector); ok {
		sha, err := inspector.Head(ctx)
		if err != nil {
			if s.logger != nil {
				s.logger.WarnContext(ctx, "failed inspecting workbench HEAD SHA", "error", err)
			}
			return nil
		}
		if trimmed := strings.TrimSpace(sha); trimmed != "" {
			key := WorkbenchLocation
			if s.sourceRootID != "" {
				key = s.SourceRoot()
			}
			return map[string]string{key: trimmed}
		}
	}
	return nil
}

func (s *Service) WorkbenchHead(ctx context.Context) string {
	heads := s.WorkbenchHeadsMap(ctx)
	if len(heads) == 0 {
		return ""
	}
	if len(heads) == 1 {
		for name, sha := range heads {
			if name == WorkbenchLocation || name == DefaultSourceRootID {
				return sha
			}
		}
	}
	names := make([]string, 0, len(heads))
	for name := range heads {
		names = append(names, name)
	}
	sort.Strings(names)

	entries := make([]string, 0, len(names))
	for _, name := range names {
		entries = append(entries, fmt.Sprintf("%s=%s", name, heads[name]))
	}
	return strings.Join(entries, "\n")
}

func (s *Service) PreviewCandidate(ctx context.Context, c *thinkgraph.ChatAddress, candidateID string) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}
	if s.engine == nil {
		return fmt.Errorf("workbench versioner is not initialized")
	}
	trimmed := normalizeBareCandidateID(candidateID)
	if trimmed == "" {
		return fmt.Errorf("candidate ID cannot be empty")
	}
	return s.engine.PreviewCandidate(ctx, s.DefaultBranch(), trimmed)
}

func (s *Service) ExitWorkbenchPreview(ctx context.Context) error {
	if s == nil || s.engine == nil {
		return fmt.Errorf("workbench versioner is not initialized")
	}
	return s.engine.InitWorkbench(ctx, s.DefaultBranch())
}

func (s *Service) EnsureWorkbenchBranch(ctx context.Context, branch string) error {
	if s == nil || s.engine == nil {
		return fmt.Errorf("workbench versioner is not initialized")
	}
	target := strings.TrimSpace(branch)
	if target == "" {
		return fmt.Errorf("branch name cannot be empty")
	}
	return s.engine.InitWorkbench(ctx, target)
}

func (s *Service) SwitchWorkbenchBranch(ctx context.Context, branch string) error {
	if err := s.EnsureWorkbenchBranch(ctx, branch); err != nil {
		return err
	}
	s.SetDefaultBranch(branch)
	return nil
}

func (s *Service) ResolveCandidate(ctx context.Context, c *thinkgraph.ChatAddress, candidateID string, accept bool, reason string) error {
	return s.ResolveCandidateOnBranch(ctx, c, s.DefaultBranch(), candidateID, accept, reason)
}

func (s *Service) ResolveCandidateOnBranch(
	ctx context.Context,
	c *thinkgraph.ChatAddress,
	baseBranch string,
	candidateID string,
	accept bool,
	reason string,
) error {
	return s.ResolveCandidateOutcomeOnBranch(ctx, c, baseBranch, candidateID, false, accept, reason)
}

func (s *Service) ResolveCandidateOutcomeOnBranch(
	ctx context.Context,
	c *thinkgraph.ChatAddress,
	baseBranch string,
	candidateID string,
	passed bool,
	accept bool,
	reason string,
) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}
	if s.engine == nil {
		return fmt.Errorf("workbench versioner is not initialized")
	}

	trimmedID := normalizeBareCandidateID(candidateID)
	branch := s.effectiveBranch(baseBranch)

	var files []FileChangeRef
	if rawDiff, diffErr := s.engine.ReadCandidateDiff(ctx, branch, trimmedID); diffErr == nil && strings.TrimSpace(rawDiff) != "" {
		files = workbench.SummarizeUnifiedDiff(rawDiff)
	}

	if accept {
		if err := s.engine.Accept(ctx, branch, trimmedID, reason); err != nil {
			return fmt.Errorf("accepting candidate: %w", err)
		}
		if s.onWorkbenchChanged != nil {
			s.onWorkbenchChanged(ctx)
		}
	} else {
		if err := s.engine.Reject(ctx, branch, trimmedID, reason); err != nil {
			return fmt.Errorf("rejecting candidate: %w", err)
		}
	}

	if err := s.AppendResolutionOutcomeWithFilesOnBranch(ctx, c, branch, trimmedID, passed, accept, reason, files); err != nil {
		return fmt.Errorf("appending candidate resolution: %w", err)
	}

	return nil
}

func (s *Service) CleanupCandidate(ctx context.Context, c *thinkgraph.ChatAddress, candidateID string, reason string) error {
	return s.CleanupCandidateOnBranch(ctx, c, s.DefaultBranch(), candidateID, reason)
}

func (s *Service) CleanupCandidateOnBranch(ctx context.Context, c *thinkgraph.ChatAddress, baseBranch string, candidateID string, reason string) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}
	if s.engine == nil {
		return fmt.Errorf("workbench versioner is not initialized")
	}
	trimmedID := normalizeBareCandidateID(candidateID)
	branch := s.effectiveBranch(baseBranch)
	if err := s.engine.Reject(ctx, branch, trimmedID, reason); err != nil {
		return fmt.Errorf("cleaning up candidate %s: %w", trimmedID, err)
	}
	return nil
}

func (s *Service) Checkpoint(ctx context.Context, c *thinkgraph.ChatAddress, reason string) (string, error) {
	return s.CheckpointOnBranch(ctx, c, s.DefaultBranch(), reason)
}

func (s *Service) CheckpointOnBranch(ctx context.Context, c *thinkgraph.ChatAddress, baseBranch string, reason string) (string, error) {
	if c == nil {
		return "", fmt.Errorf("chat address is nil")
	}
	if s.engine == nil {
		return "", fmt.Errorf("workbench versioner is not initialized")
	}
	branch := s.effectiveBranch(baseBranch)
	if s.logger != nil {
		s.logger.DebugContext(ctx, "checkpointing workbench state", slog.String("branch", branch))
	}

	msg := fmt.Sprintf("chore(workbench): %s", reason)
	sha, err := s.engine.Snapshot(ctx, branch, msg)
	if err != nil {
		return "", fmt.Errorf("snapshotting workbench checkpoint: %w", err)
	}
	if s.onWorkbenchChanged != nil {
		s.onWorkbenchChanged(ctx)
	}

	return sha, nil
}

func (s *Service) ReadCandidate(ctx context.Context, c *thinkgraph.ChatAddress, candidateID string) (string, error) {
	return s.ReadCandidateOnBranch(ctx, c, s.DefaultBranch(), candidateID)
}

func (s *Service) ReadCandidateOnBranch(ctx context.Context, c *thinkgraph.ChatAddress, baseBranch string, candidateID string) (string, error) {
	if c == nil {
		return "", fmt.Errorf("chat address is nil")
	}
	if s.engine == nil {
		return "", fmt.Errorf("workbench versioner is not initialized")
	}
	trimmedID := normalizeBareCandidateID(candidateID)
	branch := s.effectiveBranch(baseBranch)

	if s.logger != nil {
		s.logger.DebugContext(ctx, "reading candidate contents", slog.String("candidate_id", trimmedID), slog.String("base_branch", branch))
	}

	diff, err := s.engine.ReadCandidateDiff(ctx, branch, trimmedID)
	if err != nil {
		return "", fmt.Errorf("reading candidate diff: %w", err)
	}

	return diff, nil
}

func (s *Service) SpawnSandbox(ctx context.Context, chatID string, candidateID string) (workbench.CandidateSandbox, error) {
	return s.SpawnSandboxOnBranch(ctx, chatID, s.DefaultBranch(), candidateID)
}

func (s *Service) SpawnSandboxOnBranch(ctx context.Context, _ string, baseBranch string, candidateID string) (workbench.CandidateSandbox, error) {
	if s.engine == nil {
		return nil, fmt.Errorf("workbench versioner is not initialized")
	}
	return s.engine.SpawnCandidateSandbox(ctx, s.effectiveBranch(baseBranch), normalizeBareCandidateID(candidateID))
}

// ============================================================================
// 4. Ledger Writer Responsibilities (Graph Events, Topology, Digests & Mutations)
// ============================================================================

func (s *Service) AppendUserPrompt(ctx context.Context, c *thinkgraph.ChatAddress, content string) error {
	return s.AppendUserPromptWithMeta(ctx, c, content, nil)
}

func (s *Service) AppendUserPromptWithMeta(ctx context.Context, c *thinkgraph.ChatAddress, content string, extraMeta map[string]string) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}
	if s.dispatcher == nil {
		return fmt.Errorf("dispatcher is not initialized")
	}
	event := thinkgraph.NewEvent(thinkgraph.EventPrompt, content)
	if extraMeta != nil {
		maps.Copy(event.Metadata, extraMeta)
	}
	return s.dispatcher.AppendEvent(ctx, c, event)
}

func (s *Service) AppendModelResponse(ctx context.Context, c *thinkgraph.ChatAddress, eventID uuid.UUID, content string, usage *telemetry.TokenUsage, parentID uuid.UUID) error {
	return s.AppendModelResponseWithMeta(ctx, c, eventID, content, usage, parentID, nil)
}

func (s *Service) AppendModelResponseWithMeta(ctx context.Context, c *thinkgraph.ChatAddress, eventID uuid.UUID, content string, usage *telemetry.TokenUsage, parentID uuid.UUID, extraMeta map[string]string) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}
	if s.dispatcher == nil {
		return fmt.Errorf("dispatcher is not initialized")
	}
	event := thinkgraph.NewEvent(thinkgraph.EventModel, content)
	event.ID = eventID

	if parentID != uuid.Nil() {
		if event.Edges == nil {
			event.Edges = make(map[string]string)
		}
		event.Edges["parent_id"] = parentID.String()
	}

	if extraMeta != nil {
		maps.Copy(event.Metadata, extraMeta)
	}

	if usage != nil && usage.TotalTokens > 0 {
		event.Metadata["prompt_tokens"] = strconv.Itoa(usage.PromptTokens)
		event.Metadata["candidate_tokens"] = strconv.Itoa(usage.CandidateTokens)
		event.Metadata["total_tokens"] = strconv.Itoa(usage.TotalTokens)
	}

	return s.dispatcher.AppendEvent(ctx, c, event)
}

func (s *Service) AppendResolution(ctx context.Context, c *thinkgraph.ChatAddress, candidateID string, accepted bool, reason string) error {
	return s.AppendResolutionWithFiles(ctx, c, candidateID, accepted, reason, nil)
}

func (s *Service) AppendResolutionWithFiles(ctx context.Context, c *thinkgraph.ChatAddress, candidateID string, accepted bool, reason string, files []FileChangeRef) error {
	return s.AppendResolutionWithFilesOnBranch(ctx, c, s.DefaultBranch(), candidateID, accepted, reason, files)
}

func (s *Service) AppendResolutionWithFilesOnBranch(
	ctx context.Context,
	c *thinkgraph.ChatAddress,
	baseBranch string,
	candidateID string,
	accepted bool,
	reason string,
	files []FileChangeRef,
) error {
	return s.AppendResolutionOutcomeWithFilesOnBranch(ctx, c, baseBranch, candidateID, false, accepted, reason, files)
}

func (s *Service) AppendResolutionOutcomeWithFilesOnBranch(
	ctx context.Context,
	c *thinkgraph.ChatAddress,
	baseBranch string,
	candidateID string,
	passed bool,
	accepted bool,
	reason string,
	files []FileChangeRef,
) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}
	if s.dispatcher == nil {
		return fmt.Errorf("dispatcher is not initialized")
	}

	trimmedID := normalizeBareCandidateID(candidateID)
	statusLabel := "REJECTED"
	resStatus := ResolutionRejected
	if accepted {
		statusLabel = "ACCEPTED"
		resStatus = ResolutionAccepted
	}

	content := fmt.Sprintf("Proposal %s %s.", trimmedID, statusLabel)
	if trimmedReason := strings.TrimSpace(reason); trimmedReason != "" {
		content = fmt.Sprintf("Proposal %s %s. Reason: %s", trimmedID, statusLabel, trimmedReason)
	}

	event := thinkgraph.NewEvent(EventCandidateResolution, content)

	verStatus := ""
	if passed {
		verStatus = VerificationVerified
	}

	payload := CandidateResolution{
		CandidateID:        trimmedID,
		Passed:             passed,
		VerificationStatus: verStatus,
		ResolutionStatus:   resStatus,
		Accepted:           accepted,
		BaseRef:            s.effectiveBranch(baseBranch),
		TargetRef:          "proposal-" + trimmedID,
		Files:              files,
		Reason:             reason,
	}
	dataBytes, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshaling candidate resolution payload: %w", err)
	}
	event.Data = dataBytes

	return s.dispatcher.AppendEvent(ctx, c, event)
}

func (s *Service) AppendBranchAnchor(ctx context.Context, c *thinkgraph.ChatAddress, parentBranch string, forkPoint uuid.UUID) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}
	if s.dispatcher == nil {
		return fmt.Errorf("dispatcher is not initialized")
	}
	anchorEvent := thinkgraph.NewEvent(thinkgraph.EventBranchAnchor, fmt.Sprintf("Branched from %s", parentBranch))

	anchorData := thinkgraph.BranchAnchor{
		ParentBranch: parentBranch,
		ForkPoint:    forkPoint,
	}

	dataBytes, err := json.Marshal(anchorData)
	if err != nil {
		return fmt.Errorf("failed to marshal branch anchor data: %w", err)
	}
	anchorEvent.Data = dataBytes

	return s.dispatcher.AppendEvent(ctx, c, anchorEvent)
}

func (s *Service) AppendBranchFork(
	ctx context.Context,
	c *thinkgraph.ChatAddress,
	summary string,
	fork thinkgraph.BranchFork,
) (uuid.UUID, error) {
	if c == nil {
		return uuid.Nil(), fmt.Errorf("chat address is nil")
	}
	if s.dispatcher == nil {
		return uuid.Nil(), fmt.Errorf("dispatcher is not initialized")
	}
	content := strings.TrimSpace(summary)
	if content == "" {
		content = fmt.Sprintf("Forked %s (%s)", fork.ForkedBranch, fork.Kind)
	}
	forkEvent := thinkgraph.NewEvent(thinkgraph.EventBranchFork, content)
	if fork.ForkPoint != uuid.Nil() {
		forkEvent.Edges = map[string]string{"parent_id": fork.ForkPoint.String()}
	}
	if fork.Kind == thinkgraph.BranchForkAside || thinkgraph.IsAsideSubGraph(fork.ForkedBranch) {
		forkEvent.Metadata[thinkgraph.AsideStatusMetaKey] = string(thinkgraph.AsideStatusOpen)
	}
	dataBytes, err := json.Marshal(fork)
	if err != nil {
		return uuid.Nil(), fmt.Errorf("failed to marshal branch fork data: %w", err)
	}
	forkEvent.Data = dataBytes

	if err := s.dispatcher.AppendEvent(ctx, c, forkEvent); err != nil {
		return uuid.Nil(), err
	}
	return forkEvent.ID, nil
}

func (s *Service) AppendBranchJoin(
	ctx context.Context,
	c *thinkgraph.ChatAddress,
	summary string,
	join thinkgraph.BranchJoin,
	edges map[string]string,
) (uuid.UUID, error) {
	if c == nil {
		return uuid.Nil(), fmt.Errorf("chat address is nil")
	}
	if s.dispatcher == nil {
		return uuid.Nil(), fmt.Errorf("dispatcher is not initialized")
	}
	content := strings.TrimSpace(summary)
	if content == "" {
		content = fmt.Sprintf("Rejoined %s (%s)", join.JoinedBranch, join.Mode)
	}
	joinEvent := thinkgraph.NewEvent(thinkgraph.EventBranchJoin, content)
	if len(edges) > 0 {
		joinEvent.Edges = maps.Clone(edges)
	}
	dataBytes, err := json.Marshal(join)
	if err != nil {
		return uuid.Nil(), fmt.Errorf("failed to marshal branch join data: %w", err)
	}
	joinEvent.Data = dataBytes

	if err := s.dispatcher.AppendEvent(ctx, c, joinEvent); err != nil {
		return uuid.Nil(), err
	}
	return joinEvent.ID, nil
}

func (s *Service) AppendDigest(
	ctx context.Context,
	c *thinkgraph.ChatAddress,
	title string,
	summary string,
	tags []string,
	isSticky bool,
	summarized []uuid.UUID,
) error {
	_, err := s.AppendDigestWithKindReturningMeta(ctx, c, thinkgraph.DigestKindMain, title, summary, tags, isSticky, summarized)
	return err
}

func (s *Service) AppendDigestReturningMeta(
	ctx context.Context,
	c *thinkgraph.ChatAddress,
	title string,
	summary string,
	tags []string,
	isSticky bool,
	summarized []uuid.UUID,
) (thinkgraph.DigestMeta, error) {
	return s.AppendDigestWithKindReturningMeta(ctx, c, thinkgraph.DigestKindMain, title, summary, tags, isSticky, summarized)
}

func (s *Service) AppendDigestWithKindReturningMeta(
	ctx context.Context,
	c *thinkgraph.ChatAddress,
	kind thinkgraph.DigestKind,
	title string,
	summary string,
	tags []string,
	isSticky bool,
	summarized []uuid.UUID,
) (thinkgraph.DigestMeta, error) {
	if c == nil {
		return thinkgraph.DigestMeta{}, fmt.Errorf("chat address is nil")
	}
	if s.dispatcher == nil {
		return thinkgraph.DigestMeta{}, fmt.Errorf("dispatcher is not initialized")
	}
	meta := thinkgraph.DigestMeta{
		ID:               uuid.NewV7(),
		Kind:             thinkgraph.NormalizeDigestKind(kind),
		Title:            strings.TrimSpace(title),
		Summary:          summary,
		Tags:             tags,
		IsSticky:         isSticky,
		SummarizedEvents: summarized,
	}
	if err := s.dispatcher.SaveDigest(ctx, c, meta); err != nil {
		return thinkgraph.DigestMeta{}, err
	}
	return meta, nil
}

func (s *Service) SaveMutation(ctx context.Context, c *thinkgraph.ChatAddress, mut thinkgraph.Mutator) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}
	if s.dispatcher == nil {
		return fmt.Errorf("dispatcher is not initialized")
	}
	return s.dispatcher.SaveMutation(ctx, c, mut)
}

func (s *Service) SaveSpaceContext(ctx context.Context, c *thinkgraph.ChatAddress, sc thinkgraph.SpaceContext) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}
	if s.dispatcher == nil {
		return fmt.Errorf("dispatcher is not initialized")
	}
	return s.dispatcher.SaveSpaceContext(ctx, c, sc)
}

// ============================================================================
// 5. Artifact Store Responsibilities (Recipes, Previews & LLM Debug Dumps)
// ============================================================================

func (s *Service) RecipeStore(c *thinkgraph.ChatAddress) *cognition.FileRecipeStore {
	if s == nil || c == nil || c.ProjectID == "" || c.ChatID == "" || s.workspaceRoot == "" {
		return nil
	}
	ledgerDir := filepath.Join(s.workspaceRoot, c.ProjectID, "chats", c.ChatID, "ledger")
	return cognition.NewFileRecipeStore(ledgerDir)
}

func pruneOldMarkdownFiles(ctx context.Context, logger *slog.Logger, directory string, maxKeep int) error {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return fmt.Errorf("reading directory for pruning: %w", err)
	}

	if len(entries) <= maxKeep {
		return nil
	}

	var files []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") {
			files = append(files, entry.Name())
		}
	}
	sort.Strings(files)

	for i := 0; i < len(files)-maxKeep; i++ {
		oldFile := filepath.Join(directory, files[i])
		if rmErr := os.Remove(oldFile); rmErr != nil && logger != nil {
			logger.WarnContext(ctx, "failed to prune old file", "path", oldFile, "error", rmErr)
		}
	}
	return nil
}

func (s *Service) SaveContextPreview(ctx context.Context, c *thinkgraph.ChatAddress, content string) (string, error) {
	if c == nil {
		return "", fmt.Errorf("chat address is nil")
	}
	id := uuid.NewV7()

	previewID := id.String()
	previewsDir := filepath.Join(s.workspaceRoot, c.ProjectID, "chats", c.ChatID, "previews")

	if err := os.MkdirAll(previewsDir, 0755); err != nil {
		return "", fmt.Errorf("creating previews directory: %w", err)
	}

	path := filepath.Join(previewsDir, fmt.Sprintf("%s.md", previewID))
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		return "", fmt.Errorf("writing preview file: %w", err)
	}

	if err := pruneOldMarkdownFiles(ctx, s.logger, previewsDir, 15); err != nil {
		return "", fmt.Errorf("pruning previews directory: %w", err)
	}

	return previewID, nil
}

func (s *Service) GetContextPreview(ctx context.Context, c *thinkgraph.ChatAddress, previewID string) ([]byte, error) {
	if c == nil {
		return nil, fmt.Errorf("chat address is nil")
	}
	if previewID == "" || filepath.Base(previewID) != previewID || strings.Contains(previewID, "..") {
		return nil, fmt.Errorf("invalid preview ID: %q", previewID)
	}
	path := filepath.Join(s.workspaceRoot, c.ProjectID, "chats", c.ChatID, "previews", fmt.Sprintf("%s.md", previewID))
	return os.ReadFile(path)
}

func (s *Service) SaveLLMContextDump(ctx context.Context, c *thinkgraph.ChatAddress, label string, content string) (string, error) {
	if c == nil || c.ProjectID == "" || c.ChatID == "" {
		return "", fmt.Errorf("invalid chat address for LLM context dump")
	}

	debugDir := filepath.Join(s.workspaceRoot, c.ProjectID, "chats", c.ChatID, "debug_llm")
	if err := os.MkdirAll(debugDir, 0755); err != nil {
		return "", fmt.Errorf("creating debug_llm directory: %w", err)
	}

	safeLabel := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, label)
	if safeLabel == "" {
		safeLabel = "turn"
	}

	id := uuid.NewV7()

	filename := fmt.Sprintf("%s_%s.md", id.String(), safeLabel)
	path := filepath.Join(debugDir, filename)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		return "", fmt.Errorf("writing LLM context dump: %w", err)
	}

	if err := pruneOldMarkdownFiles(ctx, s.logger, debugDir, 50); err != nil {
		return path, fmt.Errorf("pruning LLM context dumps: %w", err)
	}

	return path, nil
}
