package session

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

const maxSessionLedgerLineBytes = 10 * 1024 * 1024

// GraphIDPersister saves newly allocated branch-to-GraphID mappings into durable chat metadata.
type GraphIDPersister func(branch string, graphID string) error

// SubGraphResolver resolves, caches, and recovers GraphIDs for conversation branches
// ("main", "system", forked branches, aside-<uuid> lanes, and ephemeral flow-<uuid> subgraphs).
type SubGraphResolver struct {
	mu            sync.Mutex
	logger        *slog.Logger
	spaceID       string
	chatID        string
	workspaceRoot string
	graphIDs      map[string]thinkgraph.GraphID
	persistFn     GraphIDPersister
}

func NewSubGraphResolver(
	logger *slog.Logger,
	spaceID string,
	chatID string,
	workspaceRoot string,
	initialBranchGraphIDs map[string]string,
	persistFn GraphIDPersister,
) (*SubGraphResolver, error) {
	r := &SubGraphResolver{
		logger:        logger,
		spaceID:       spaceID,
		chatID:        chatID,
		workspaceRoot: workspaceRoot,
		graphIDs:      make(map[string]thinkgraph.GraphID),
		persistFn:     persistFn,
	}

	for branch, rawID := range initialBranchGraphIDs {
		if strings.TrimSpace(rawID) == "" {
			continue
		}
		parsed, err := thinkgraph.ParseGraphID(rawID)
		if err != nil {
			return nil, fmt.Errorf("parsing graph ID for branch %q: %w", branch, err)
		}
		if !parsed.IsZero() {
			r.graphIDs[branch] = parsed
		}
	}

	return r, nil
}

// ResolveBranch returns the canonical ChatAddress for branch, recovering an existing GraphID
// from persisted ledger shards on disk or allocating and persisting a new one.
func (r *SubGraphResolver) ResolveBranch(branch string) (*thinkgraph.ChatAddress, error) {
	targetBranch := strings.TrimSpace(branch)
	if targetBranch == "" {
		targetBranch = thinkgraph.MainSubGraphName
	}

	prefix := thinkgraph.PrefixChat
	if thinkgraph.IsAsideSubGraph(targetBranch) {
		prefix = thinkgraph.PrefixAside
	}

	gID, err := r.resolveOrInitGraphID(targetBranch, prefix)
	if err != nil {
		return nil, err
	}

	return &thinkgraph.ChatAddress{
		ChatID:    r.chatID,
		ProjectID: r.spaceID,
		SubGraph: thinkgraph.SubGraph{
			Name:    targetBranch,
			GraphID: gID,
		},
	}, nil
}

// LookupExistingBranch resolves an already-known branch from memory or persisted ledger shards
// WITHOUT allocating or persisting a new GraphID when the branch does not exist.
func (r *SubGraphResolver) LookupExistingBranch(branch string) (*thinkgraph.ChatAddress, bool, error) {
	if r == nil {
		return nil, false, fmt.Errorf("subgraph resolver is nil")
	}
	targetBranch := strings.TrimSpace(branch)
	if targetBranch == "" {
		targetBranch = thinkgraph.MainSubGraphName
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if gID, exists := r.graphIDs[targetBranch]; exists && !gID.IsZero() {
		return &thinkgraph.ChatAddress{
			ChatID:    r.chatID,
			ProjectID: r.spaceID,
			SubGraph: thinkgraph.SubGraph{
				Name:    targetBranch,
				GraphID: gID,
			},
		}, true, nil
	}

	persistedID, ok, err := r.resolvePersistedGraphID(targetBranch)
	if err != nil {
		return nil, false, err
	}
	if !ok || persistedID.IsZero() {
		return nil, false, nil
	}

	r.graphIDs[targetBranch] = persistedID
	return &thinkgraph.ChatAddress{
		ChatID:    r.chatID,
		ProjectID: r.spaceID,
		SubGraph: thinkgraph.SubGraph{
			Name:    targetBranch,
			GraphID: persistedID,
		},
	}, true, nil
}

// SystemAddress returns the canonical ChatAddress for the session's "system" audit subgraph.
func (r *SubGraphResolver) SystemAddress() (*thinkgraph.ChatAddress, error) {
	gID, err := r.resolveOrInitGraphID(thinkgraph.SystemSubGraphName, thinkgraph.PrefixSystem)
	if err != nil {
		return nil, err
	}

	return &thinkgraph.ChatAddress{
		ChatID:    r.chatID,
		ProjectID: r.spaceID,
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.SystemSubGraphName,
			GraphID: gID,
		},
	}, nil
}

// Evict removes a completed ephemeral subgraph (such as a finished flow-<uuid>)
// from the in-memory cache while protecting core branches ("main" and "system").
func (r *SubGraphResolver) Evict(branch string) {
	if r == nil {
		return
	}
	trimmed := strings.TrimSpace(branch)
	if trimmed == "" || trimmed == thinkgraph.MainSubGraphName || trimmed == thinkgraph.SystemSubGraphName {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.graphIDs, trimmed)
}

func (r *SubGraphResolver) resolveOrInitGraphID(branch string, prefix thinkgraph.GraphPrefix) (thinkgraph.GraphID, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if gID, exists := r.graphIDs[branch]; exists {
		return gID, nil
	}

	persistedID, ok, err := r.resolvePersistedGraphID(branch)
	if err != nil {
		return thinkgraph.GraphID{}, err
	}

	var gID thinkgraph.GraphID
	if ok {
		gID = persistedID
	} else {
		gID = thinkgraph.NewGraphID(prefix)
	}

	r.graphIDs[branch] = gID
	if r.persistFn != nil {
		if persistErr := r.persistFn(branch, gID.String()); persistErr != nil {
			delete(r.graphIDs, branch)
			return thinkgraph.GraphID{}, fmt.Errorf("persisting graph ID for branch %q: %w", branch, persistErr)
		}
	}

	return gID, nil
}

func (r *SubGraphResolver) resolvePersistedGraphID(branch string) (thinkgraph.GraphID, bool, error) {
	if r.workspaceRoot == "" {
		return thinkgraph.GraphID{}, false, nil
	}

	dirName := thinkgraph.ResolveLogDirName(branch)
	logsDir := filepath.Join(r.workspaceRoot, r.spaceID, "chats", r.chatID, "ledger", "logs", dirName)
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return thinkgraph.GraphID{}, false, nil
		}
		return thinkgraph.GraphID{}, false, fmt.Errorf("reading branch logs directory %s: %w", logsDir, err)
	}

	var shards []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
			shards = append(shards, e.Name())
		}
	}
	if len(shards) == 0 {
		return thinkgraph.GraphID{}, false, nil
	}
	sort.Strings(shards)

	for _, shard := range shards {
		shardPath := filepath.Join(logsDir, shard)
		if gID, ok, findErr := findGraphIDInShard(shardPath); findErr != nil || ok {
			return gID, ok, findErr
		}
	}

	return thinkgraph.GraphID{}, false, nil
}

func findGraphIDInShard(shardPath string) (graphID thinkgraph.GraphID, found bool, err error) {
	file, err := os.Open(shardPath)
	if err != nil {
		return thinkgraph.GraphID{}, false, fmt.Errorf("opening shard %s: %w", shardPath, err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("closing shard %s: %w", shardPath, closeErr))
		}
	}()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), maxSessionLedgerLineBytes)
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var ev thinkgraph.Event
		if unmarshalErr := json.Unmarshal(line, &ev); unmarshalErr != nil {
			return thinkgraph.GraphID{}, false, fmt.Errorf("unmarshaling event in %s at line %d: %w", shardPath, lineNum, unmarshalErr)
		}
		if !ev.GraphID.IsZero() {
			return ev.GraphID, true, nil
		}
	}

	if scanErr := scanner.Err(); scanErr != nil {
		return thinkgraph.GraphID{}, false, fmt.Errorf("scanning shard %s: %w", shardPath, scanErr)
	}
	return thinkgraph.GraphID{}, false, nil
}
