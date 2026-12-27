package thinkgraph

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
	"uuid"
)

type SyncStatus string

const (
	SyncStatusOK       SyncStatus = "ok"
	SyncStatusBehind   SyncStatus = "behind"
	SyncStatusMismatch SyncStatus = "mismatch"
)

type SyncResult struct {
	Status        SyncStatus
	DiskManifest  *LedgerManifest
	GraphManifest *LedgerManifest
}

type Rehydrator struct {
	store         *GraphStore
	workspaceRoot string
}

func NewRehydrator(store *GraphStore, workspaceRoot string) *Rehydrator {
	return &Rehydrator{store: store, workspaceRoot: workspaceRoot}
}

func (r *Rehydrator) CheckSync(ctx context.Context, c *ChatAddress) (SyncResult, error) {
	if c == nil {
		return SyncResult{Status: SyncStatusMismatch}, fmt.Errorf("chat address is nil")
	}
	if r == nil || r.store == nil || r.store.Repository() == nil {
		return SyncResult{Status: SyncStatusMismatch}, fmt.Errorf("rehydrator graph store is nil")
	}

	subGraphName := c.Name
	if subGraphName == "" {
		subGraphName = MainSubGraphName
	}
	ledgerDir := filepath.Join(r.workspaceRoot, c.ProjectID, "chats", c.ChatID, "ledger")

	diskManifest, err := LoadOrRebuildManifest(ledgerDir, subGraphName)
	if err != nil {
		return SyncResult{Status: SyncStatusMismatch}, fmt.Errorf("failed to load disk manifest: %w", err)
	}
	mutCount, digCount, ctxCount, artErr := CountDiskArtifacts(ledgerDir)
	if artErr != nil {
		return SyncResult{Status: SyncStatusMismatch}, fmt.Errorf("failed counting ledger artifacts: %w", artErr)
	}
	diskManifest.MutationsCount = mutCount
	diskManifest.DigestsCount = digCount
	diskManifest.ContextsCount = ctxCount

	graphManifest, err := r.store.Repository().GetSyncState(ctx, c)
	if err != nil {
		return SyncResult{Status: SyncStatusMismatch}, fmt.Errorf("failed to get graph sync state: %w", err)
	}

	if graphManifest == nil {
		if diskManifest.TotalEvents == 0 &&
			diskManifest.MutationsCount == 0 &&
			diskManifest.DigestsCount == 0 &&
			diskManifest.ContextsCount == 0 {
			if setErr := r.store.Repository().SetSyncState(ctx, c, *diskManifest); setErr != nil {
				return SyncResult{Status: SyncStatusMismatch}, fmt.Errorf("initializing graph sync state: %w", setErr)
			}
			return SyncResult{Status: SyncStatusOK, DiskManifest: diskManifest, GraphManifest: diskManifest}, nil
		}
		slog.DebugContext(ctx, "CheckSync: graph state empty while disk has ledger artifacts",
			"disk_events", diskManifest.TotalEvents,
			"disk_mutations", diskManifest.MutationsCount,
			"disk_digests", diskManifest.DigestsCount,
			"disk_contexts", diskManifest.ContextsCount,
		)
		return SyncResult{Status: SyncStatusMismatch, DiskManifest: diskManifest}, nil
	}

	artifactsMatch := graphManifest.MutationsCount == diskManifest.MutationsCount &&
		graphManifest.DigestsCount == diskManifest.DigestsCount &&
		graphManifest.ContextsCount == diskManifest.ContextsCount

	if !artifactsMatch {
		slog.DebugContext(ctx, "CheckSync: non-event ledger artifacts diverged from graph watermark; scheduling rebuild",
			"disk_mutations", diskManifest.MutationsCount,
			"graph_mutations", graphManifest.MutationsCount,
			"disk_digests", diskManifest.DigestsCount,
			"graph_digests", graphManifest.DigestsCount,
			"disk_contexts", diskManifest.ContextsCount,
			"graph_contexts", graphManifest.ContextsCount,
		)
		return SyncResult{Status: SyncStatusMismatch, DiskManifest: diskManifest, GraphManifest: graphManifest}, nil
	}

	if graphManifest.TotalEvents == diskManifest.TotalEvents {
		return SyncResult{Status: SyncStatusOK, DiskManifest: diskManifest, GraphManifest: graphManifest}, nil
	}

	if graphManifest.TotalEvents < diskManifest.TotalEvents {
		return SyncResult{Status: SyncStatusBehind, DiskManifest: diskManifest, GraphManifest: graphManifest}, nil
	}

	slog.WarnContext(ctx, "CheckSync: graph has more events than disk (ledger truncated or altered)",
		"disk_events", diskManifest.TotalEvents,
		"graph_events", graphManifest.TotalEvents,
	)
	return SyncResult{Status: SyncStatusMismatch, DiskManifest: diskManifest, GraphManifest: graphManifest}, nil
}

func (r *Rehydrator) fastForwardShard(
	ctx context.Context,
	c *ChatAddress,
	dirName string,
	shardPath string,
	graphManifest *LedgerManifest,
	skipped *int,
	targetSkip int,
) (err error) {
	file, err := os.Open(shardPath)
	if err != nil {
		return fmt.Errorf("opening shard %s: %w", shardPath, err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("closing shard %s: %w", shardPath, closeErr))
		}
	}()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1024*1024), maxLedgerLineBytes)
	lineNum := 0
	for scanner.Scan() {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		lineNum++
		if len(scanner.Bytes()) == 0 {
			continue
		}

		if *skipped < targetSkip {
			*skipped++
			continue
		}

		var event Event
		if unmarshalErr := json.Unmarshal(scanner.Bytes(), &event); unmarshalErr != nil {
			return fmt.Errorf("unmarshaling event in %s at line %d: %w", shardPath, lineNum, unmarshalErr)
		}

		saveAddr := *c
		if IsFlowSubGraph(c.Name) || IsEpicSubGraph(c.Name) {
			saveAddr.SubGraph.Name = dirName
		}
		if !event.GraphID.IsZero() {
			saveAddr.SubGraph.GraphID = event.GraphID
		}

		if appendErr := r.store.AppendEvent(ctx, &saveAddr, event); appendErr != nil {
			return fmt.Errorf("appending event %s during fast-forward: %w", event.ID, appendErr)
		}

		graphManifest.TotalEvents++
	}

	if scanErr := scanner.Err(); scanErr != nil {
		return fmt.Errorf("scanning shard %s: %w", shardPath, scanErr)
	}
	return nil
}

func (r *Rehydrator) FastForward(ctx context.Context, c *ChatAddress, graphManifest, diskManifest *LedgerManifest) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}
	if r == nil || r.store == nil || r.store.Repository() == nil {
		return fmt.Errorf("rehydrator graph store is nil")
	}
	if graphManifest == nil || diskManifest == nil {
		return fmt.Errorf("manifests cannot be nil during fast-forward")
	}

	dirName := ResolveLogDirName(c.Name)
	ledgerDir := filepath.Join(r.workspaceRoot, c.ProjectID, "chats", c.ChatID, "ledger")
	logsDir := filepath.Join(ledgerDir, "logs", dirName)
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		return fmt.Errorf("reading logs directory %s: %w", logsDir, err)
	}

	var shards []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
			shards = append(shards, e.Name())
		}
	}
	sort.Strings(shards)

	targetSkip := graphManifest.TotalEvents
	skipped := 0
	for _, shard := range shards {
		shardPath := filepath.Join(logsDir, shard)
		if err := r.fastForwardShard(ctx, c, dirName, shardPath, graphManifest, &skipped, targetSkip); err != nil {
			return err
		}
	}

	updatedSync := *diskManifest
	if mutCount, digCount, ctxCount, artErr := CountDiskArtifacts(ledgerDir); artErr == nil {
		updatedSync.MutationsCount = mutCount
		updatedSync.DigestsCount = digCount
		updatedSync.ContextsCount = ctxCount
	}

	if err := r.store.Repository().SetSyncState(ctx, c, updatedSync); err != nil {
		return fmt.Errorf("updating graph sync state: %w", err)
	}
	return nil
}

func (r *Rehydrator) collectJoinReferencedDigestIDs(logsBaseDir string, subGraphs []os.DirEntry) map[uuid.UUID]bool {
	asideDigestIDs := make(map[uuid.UUID]bool)
	for _, branchDir := range subGraphs {
		if !branchDir.IsDir() {
			continue
		}
		branchLogsPath := filepath.Join(logsBaseDir, branchDir.Name())
		shardEntries, err := os.ReadDir(branchLogsPath)
		if err != nil {
			continue
		}
		for _, se := range shardEntries {
			if se.IsDir() || !strings.HasSuffix(se.Name(), ".jsonl") {
				continue
			}
			f, openErr := os.Open(filepath.Join(branchLogsPath, se.Name()))
			if openErr != nil {
				continue
			}
			scanner := bufio.NewScanner(f)
			scanner.Buffer(make([]byte, 256*1024), maxLedgerLineBytes)
			for scanner.Scan() {
				if len(scanner.Bytes()) == 0 {
					continue
				}
				var ev Event
				if json.Unmarshal(scanner.Bytes(), &ev) == nil && ev.Type == EventBranchJoin && len(ev.Data) > 0 {
					var join BranchJoin
					if json.Unmarshal(ev.Data, &join) == nil && join.DigestID != uuid.Nil() {
						asideDigestIDs[join.DigestID] = true
					}
				}
			}
			_ = f.Close()
		}
	}
	return asideDigestIDs
}

func (r *Rehydrator) Rebuild(ctx context.Context, c *ChatAddress) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}
	if r == nil || r.store == nil || r.store.Repository() == nil {
		return fmt.Errorf("rehydrator graph store is nil")
	}

	if err := r.store.Repository().ClearChatGraph(ctx, c); err != nil {
		return fmt.Errorf("failed to clear graph: %w", err)
	}

	ledgerDir := filepath.Join(r.workspaceRoot, c.ProjectID, "chats", c.ChatID, "ledger")

	contextsDir := filepath.Join(ledgerDir, "contexts")
	entries, err := os.ReadDir(contextsDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("reading contexts directory %s: %w", contextsDir, err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	replayedContexts := 0
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			filePath := filepath.Join(contextsDir, e.Name())
			content, readErr := os.ReadFile(filePath)
			if readErr != nil {
				return fmt.Errorf("reading space context %s: %w", filePath, readErr)
			}
			spaceCtx, parseErr := r.parseSpaceContextMarkdown(e.Name(), string(content))
			if parseErr != nil {
				return fmt.Errorf("parsing space context %s: %w", filePath, parseErr)
			}
			if saveErr := r.store.SaveSpaceContext(ctx, c, spaceCtx); saveErr != nil {
				return fmt.Errorf("saving space context %s: %w", spaceCtx.ID, saveErr)
			}
			replayedContexts++
		}
	}

	var parsedDigests []DigestMeta
	digestsWithoutExplicitKind := make(map[uuid.UUID]bool)

	digestsDir := filepath.Join(ledgerDir, "digests")
	entries, err = os.ReadDir(digestsDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("reading digests directory %s: %w", digestsDir, err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			filePath := filepath.Join(digestsDir, e.Name())
			content, readErr := os.ReadFile(filePath)
			if readErr != nil {
				return fmt.Errorf("reading digest %s: %w", filePath, readErr)
			}
			digestMeta, hasExplicitKind, parseErr := r.parseDigestMarkdownWithKindFlag(e.Name(), string(content))
			if parseErr != nil {
				return fmt.Errorf("parsing digest %s: %w", filePath, parseErr)
			}
			if !hasExplicitKind {
				digestsWithoutExplicitKind[digestMeta.ID] = true
			}
			parsedDigests = append(parsedDigests, digestMeta)
		}
	}

	logsBaseDir := filepath.Join(ledgerDir, "logs")
	subGraphs, err := os.ReadDir(logsBaseDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("reading logs base directory %s: %w", logsBaseDir, err)
	}
	sort.Slice(subGraphs, func(i, j int) bool { return subGraphs[i].Name() < subGraphs[j].Name() })

	rebuiltManifests := make(map[string]LedgerManifest, len(subGraphs))
	for _, branchDir := range subGraphs {
		if branchDir.IsDir() {
			subGraphName := branchDir.Name()
			diskManifest, manifestErr := LoadOrRebuildManifest(ledgerDir, subGraphName)
			if manifestErr != nil {
				return fmt.Errorf("loading manifest for subgraph %s: %w", subGraphName, manifestErr)
			}
			subGraphChat := &ChatAddress{ChatID: c.ChatID, ProjectID: c.ProjectID, SubGraph: SubGraph{Name: subGraphName}}
			emptyGraphManifest := &LedgerManifest{TotalEvents: 0}
			if ffErr := r.FastForward(ctx, subGraphChat, emptyGraphManifest, diskManifest); ffErr != nil {
				return fmt.Errorf("fast-forwarding subgraph %s: %w", subGraphName, ffErr)
			}
			rebuiltManifests[subGraphName] = *diskManifest
		}
	}

	var joinDigestIDs map[uuid.UUID]bool
	if len(digestsWithoutExplicitKind) > 0 {
		joinDigestIDs = r.collectJoinReferencedDigestIDs(logsBaseDir, subGraphs)
	}

	for i := range parsedDigests {
		d := &parsedDigests[i]
		if digestsWithoutExplicitKind[d.ID] {
			if joinDigestIDs[d.ID] {
				d.Kind = DigestKindAside
			} else if len(d.SummarizedEvents) > 0 {
				var ids []string
				for _, id := range d.SummarizedEvents {
					if id != uuid.Nil() {
						ids = append(ids, id.String())
					}
				}
				if len(ids) > 0 {
					if nodes, gErr := r.store.Repository().GetNodes(ctx, c, ids); gErr == nil && len(nodes) > 0 {
						allAside := true
						for _, n := range nodes {
							if n.GraphID.Prefix != PrefixAside {
								allAside = false
								break
							}
						}
						if allAside {
							d.Kind = DigestKindAside
						}
					}
				}
			}
		}
		if saveErr := r.store.SaveDigest(ctx, c, *d); saveErr != nil {
			return fmt.Errorf("saving digest %s: %w", d.ID, saveErr)
		}
	}

	mutationsDir := filepath.Join(ledgerDir, "mutations")
	entries, err = os.ReadDir(mutationsDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("reading mutations directory %s: %w", mutationsDir, err)
	}
	var mutFiles []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			mutFiles = append(mutFiles, e.Name())
		}
	}
	sort.Strings(mutFiles)

	for _, filename := range mutFiles {
		filePath := filepath.Join(mutationsDir, filename)
		data, readErr := os.ReadFile(filePath)
		if readErr != nil {
			return fmt.Errorf("reading mutation %s: %w", filePath, readErr)
		}
		mut, unmarshalErr := UnmarshalMutation(data)
		if unmarshalErr != nil {
			return fmt.Errorf("unmarshaling mutation %s: %w", filePath, unmarshalErr)
		}
		if saveErr := r.store.SaveMutation(ctx, c, mut); saveErr != nil {
			return fmt.Errorf("saving mutation %s: %w", filePath, saveErr)
		}
	}

	// Ensure the requested branch (plus every rebuilt branch) records exact post-rebuild artifact counts.
	targetBranchDir := ResolveLogDirName(c.Name)
	if _, exists := rebuiltManifests[targetBranchDir]; !exists {
		if dm, dmErr := LoadOrRebuildManifest(ledgerDir, targetBranchDir); dmErr == nil && dm != nil {
			rebuiltManifests[targetBranchDir] = *dm
		} else {
			rebuiltManifests[targetBranchDir] = LedgerManifest{ActiveShard: "00000.jsonl"}
		}
	}
	for subName, man := range rebuiltManifests {
		man.MutationsCount = len(mutFiles)
		man.DigestsCount = len(parsedDigests)
		man.ContextsCount = replayedContexts
		subAddr := &ChatAddress{ChatID: c.ChatID, ProjectID: c.ProjectID, SubGraph: SubGraph{Name: subName}}
		if setErr := r.store.Repository().SetSyncState(ctx, subAddr, man); setErr != nil {
			return fmt.Errorf("recording sync state for %s after rebuild: %w", subName, setErr)
		}
	}

	return nil
}

func splitYAMLFrontmatterAndBody(raw string) (frontmatter string, body string, hasFM bool) {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	norm = strings.TrimPrefix(norm, "\uFEFF")
	if !strings.HasPrefix(norm, "---\n") {
		return "", raw, false
	}
	rest := norm[4:]
	if strings.HasPrefix(rest, "---\n") {
		return "", rest[4:], true
	}
	if rest == "---" {
		return "", "", true
	}
	if idx := strings.Index(rest, "\n---\n"); idx != -1 {
		return rest[:idx], rest[idx+5:], true
	}
	if strings.HasSuffix(rest, "\n---") {
		return strings.TrimSuffix(rest, "\n---"), "", true
	}
	return "", raw, false
}

func (r *Rehydrator) parseDigestMarkdown(filename, content string) (DigestMeta, error) {
	meta, _, err := r.parseDigestMarkdownWithKindFlag(filename, content)
	return meta, err
}

func (r *Rehydrator) parseDigestMarkdownWithKindFlag(filename, content string) (DigestMeta, bool, error) {
	idStr := strings.TrimSuffix(filename, ".md")
	id, err := uuid.Parse(idStr)
	if err != nil {
		return DigestMeta{}, false, fmt.Errorf("invalid digest UUID filename %q: %w", filename, err)
	}

	meta := DigestMeta{
		ID:   id,
		Kind: DigestKindMain,
	}

	if frontmatter, body, ok := splitYAMLFrontmatterAndBody(content); ok {
		var fm struct {
			Kind       string   `yaml:"kind"`
			Title      string   `yaml:"title"`
			Sticky     bool     `yaml:"sticky"`
			Tags       []string `yaml:"tags"`
			Summarizes []string `yaml:"summarizes"`
			Tombstoned bool     `yaml:"tombstoned"`
		}
		if err := yaml.Unmarshal([]byte(frontmatter), &fm); err != nil {
			return DigestMeta{}, false, fmt.Errorf("unmarshaling digest frontmatter in %q: %w", filename, err)
		}
		hasExplicitKind := strings.TrimSpace(fm.Kind) != ""
		meta.Kind = NormalizeDigestKind(DigestKind(fm.Kind))
		meta.Title = strings.TrimSpace(fm.Title)
		meta.IsSticky = fm.Sticky
		meta.Tags = fm.Tags
		meta.Tombstoned = fm.Tombstoned
		for _, sID := range fm.Summarizes {
			if parsedID, parseErr := uuid.Parse(sID); parseErr == nil {
				meta.SummarizedEvents = append(meta.SummarizedEvents, parsedID)
			}
		}
		meta.Summary = strings.TrimSpace(body)
		return meta, hasExplicitKind, nil
	}

	meta.Summary = content
	return meta, false, nil
}

func (r *Rehydrator) parseSpaceContextMarkdown(filename, content string) (SpaceContext, error) {
	idStr := strings.TrimSuffix(filename, ".md")
	id, err := uuid.Parse(idStr)
	if err != nil {
		return SpaceContext{}, fmt.Errorf("invalid space context UUID filename %q: %w", filename, err)
	}

	sc := SpaceContext{ID: id}

	if frontmatter, body, ok := splitYAMLFrontmatterAndBody(content); ok {
		var fm struct {
			Tags       []string `yaml:"tags"`
			Tombstoned bool     `yaml:"tombstoned"`
		}
		if err := yaml.Unmarshal([]byte(frontmatter), &fm); err != nil {
			return SpaceContext{}, fmt.Errorf("unmarshaling space context frontmatter in %q: %w", filename, err)
		}
		sc.Tags = fm.Tags
		sc.Tombstoned = fm.Tombstoned
		sc.Content = strings.TrimSpace(body)
		return sc, nil
	}

	sc.Content = content
	return sc, nil
}