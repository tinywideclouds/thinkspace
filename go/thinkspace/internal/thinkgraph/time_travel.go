package thinkgraph

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"uuid"
)

// PointInTimeSnapshot holds the reconstructed graph state of a chat strictly at or before AsOfUnixNano.
type PointInTimeSnapshot struct {
	AsOfUnixNano  int64
	NodesByID     map[uuid.UUID]Node
	Timeline      []Node
	Digests       []DigestMeta
	SpaceContexts []SpaceContext
}

// LedgerSnapshotReader reconstructs exact historical graph states from the append-only FileLedger
// without mutating or slowing down the live BadgerDB read index.
type LedgerSnapshotReader struct {
	workspaceRoot string
}

func NewLedgerSnapshotReader(workspaceRoot string) *LedgerSnapshotReader {
	return &LedgerSnapshotReader{workspaceRoot: workspaceRoot}
}

func uuidV7UnixNano(id uuid.UUID) (int64, bool) {
	version := (id[6] >> 4) & 0x0f
	if version != 7 {
		return 0, false
	}
	var ms uint64
	for i := 0; i < 6; i++ {
		ms = (ms << 8) | uint64(id[i])
	}
	return int64(ms) * 1_000_000, true
}

// ReplayStateAsOf reads ledger shards, digests, space contexts, and mutations for chat,
// ignoring any event or mutation whose timestamp exceeds asOfUnixNano (when asOfUnixNano > 0).
func (r *LedgerSnapshotReader) ReplayStateAsOf(
	ctx context.Context,
	c *ChatAddress,
	asOfUnixNano int64,
) (*PointInTimeSnapshot, error) {
	if c == nil {
		return nil, fmt.Errorf("chat address is nil")
	}

	ledgerDir := filepath.Join(r.workspaceRoot, c.ProjectID, "chats", c.ChatID, "ledger")
	rehydrator := &Rehydrator{workspaceRoot: r.workspaceRoot}

	nodesByID := make(map[uuid.UUID]Node)
	nodesByBranch := make(map[string][]uuid.UUID)

	logsBaseDir := filepath.Join(ledgerDir, "logs")
	branchDirs, err := os.ReadDir(logsBaseDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("reading logs base directory %s: %w", logsBaseDir, err)
	}
	sort.Slice(branchDirs, func(i, j int) bool { return branchDirs[i].Name() < branchDirs[j].Name() })

	for _, bd := range branchDirs {
		if !bd.IsDir() {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dirName := bd.Name()
		branchPath := filepath.Join(logsBaseDir, dirName)
		shardEntries, readErr := os.ReadDir(branchPath)
		if readErr != nil {
			return nil, fmt.Errorf("reading shards in %s: %w", branchPath, readErr)
		}

		var shards []string
		for _, se := range shardEntries {
			if !se.IsDir() && strings.HasSuffix(se.Name(), ".jsonl") {
				shards = append(shards, se.Name())
			}
		}
		sort.Strings(shards)

		for _, shard := range shards {
			shardPath := filepath.Join(branchPath, shard)
			if scanErr := r.scanShardAsOf(ctx, shardPath, asOfUnixNano, dirName, nodesByID, nodesByBranch); scanErr != nil {
				return nil, scanErr
			}
		}
	}

	digestsByID := make(map[uuid.UUID]DigestMeta)
	digestsDir := filepath.Join(ledgerDir, "digests")
	digestEntries, err := os.ReadDir(digestsDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("reading digests directory: %w", err)
	}
	for _, de := range digestEntries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".md") {
			continue
		}
		raw, readErr := os.ReadFile(filepath.Join(digestsDir, de.Name()))
		if readErr != nil {
			return nil, readErr
		}
		meta, parseErr := rehydrator.parseDigestMarkdown(de.Name(), string(raw))
		if parseErr != nil {
			return nil, parseErr
		}
		if asOfUnixNano > 0 {
			if createdNano, ok := uuidV7UnixNano(meta.ID); ok && createdNano > asOfUnixNano {
				continue
			}
			// Reset mutable frontmatter tombstone flags so only mutations <= asOfUnixNano apply.
			meta.Tombstoned = false
			meta.Detached = false
		}
		digestsByID[meta.ID] = meta
	}

	contextsByID := make(map[uuid.UUID]SpaceContext)
	contextsDir := filepath.Join(ledgerDir, "contexts")
	ctxEntries, err := os.ReadDir(contextsDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("reading contexts directory: %w", err)
	}
	for _, ce := range ctxEntries {
		if ce.IsDir() || !strings.HasSuffix(ce.Name(), ".md") {
			continue
		}
		raw, readErr := os.ReadFile(filepath.Join(contextsDir, ce.Name()))
		if readErr != nil {
			return nil, readErr
		}
		sc, parseErr := rehydrator.parseSpaceContextMarkdown(ce.Name(), string(raw))
		if parseErr != nil {
			return nil, parseErr
		}
		if asOfUnixNano > 0 {
			if createdNano, ok := uuidV7UnixNano(sc.ID); ok && createdNano > asOfUnixNano {
				continue
			}
			sc.Tombstoned = false
			sc.Detached = false
		}
		contextsByID[sc.ID] = sc
	}

	mutationsDir := filepath.Join(ledgerDir, "mutations")
	mutEntries, err := os.ReadDir(mutationsDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("reading mutations directory: %w", err)
	}
	var mutFiles []string
	for _, me := range mutEntries {
		if !me.IsDir() && strings.HasSuffix(me.Name(), ".json") {
			mutFiles = append(mutFiles, me.Name())
		}
	}
	sort.Strings(mutFiles)

	for _, filename := range mutFiles {
		data, readErr := os.ReadFile(filepath.Join(mutationsDir, filename))
		if readErr != nil {
			return nil, readErr
		}
		mut, unmarshalErr := UnmarshalMutation(data)
		if unmarshalErr != nil {
			return nil, unmarshalErr
		}
		if asOfUnixNano > 0 && mut.Time().UnixNano() > asOfUnixNano {
			continue
		}
		applyMutationInMemory(mut, nodesByID, digestsByID, contextsByID)
	}

	timeline, err := stitchBranchTimelineAsOf(c.Name, nodesByID, nodesByBranch)
	if err != nil {
		return nil, err
	}

	var digests []DigestMeta
	for _, d := range digestsByID {
		if !d.IsTombstoned() {
			digests = append(digests, d)
		}
	}
	sort.Slice(digests, func(i, j int) bool {
		return digests[i].ID.String() < digests[j].ID.String()
	})

	var spaceContexts []SpaceContext
	for _, sc := range contextsByID {
		if !sc.IsTombstoned() {
			spaceContexts = append(spaceContexts, sc)
		}
	}
	sort.Slice(spaceContexts, func(i, j int) bool {
		return spaceContexts[i].ID.String() < spaceContexts[j].ID.String()
	})

	return &PointInTimeSnapshot{
		AsOfUnixNano:  asOfUnixNano,
		NodesByID:     nodesByID,
		Timeline:      timeline,
		Digests:       digests,
		SpaceContexts: spaceContexts,
	}, nil
}

func (r *LedgerSnapshotReader) scanShardAsOf(
	ctx context.Context,
	shardPath string,
	asOfUnixNano int64,
	dirName string,
	nodesByID map[uuid.UUID]Node,
	nodesByBranch map[string][]uuid.UUID,
) (err error) {
	file, err := os.Open(shardPath)
	if err != nil {
		return fmt.Errorf("opening shard %s: %w", shardPath, err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1024*1024), maxLedgerLineBytes)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(scanner.Bytes()) == 0 {
			continue
		}
		var ev Event
		if unmarshalErr := json.Unmarshal(scanner.Bytes(), &ev); unmarshalErr != nil {
			return fmt.Errorf("unmarshaling event in %s: %w", shardPath, unmarshalErr)
		}
		if asOfUnixNano > 0 && !ev.Timestamp.IsZero() && ev.Timestamp.UnixNano() > asOfUnixNano {
			continue
		}
		if _, exists := nodesByID[ev.ID]; !exists {
			nodesByBranch[dirName] = append(nodesByBranch[dirName], ev.ID)
		}
		nodesByID[ev.ID] = Node{Event: ev}
	}
	return scanner.Err()
}

func applyMutationInMemory(
	mutation Mutator,
	nodesByID map[uuid.UUID]Node,
	digestsByID map[uuid.UUID]DigestMeta,
	contextsByID map[uuid.UUID]SpaceContext,
) {
	targetID := mutation.Target()
	if node, ok := nodesByID[targetID]; ok {
		switch m := mutation.(type) {
		case TombstoneMutation:
			node.Tombstoned = true
		case DetachMutation:
			node.Detached = true
			if m.Reason != "" {
				if node.Metadata == nil {
					node.Metadata = make(map[string]string)
				}
				node.Metadata["detach_reason"] = m.Reason
			}
		case RestoreMutation:
			if !node.Detached {
				node.Tombstoned = false
			}
		case ContentMutation:
			node.Content = m.Content
		case StateMutation:
			node.MaterializedState = slices.Clone(m.State)
			if m.Content != "" {
				node.Content = m.Content
			}
		case MetadataMutation:
			if node.Metadata == nil {
				node.Metadata = make(map[string]string)
			}
			for k, v := range m.Metadata {
				node.Metadata[k] = v
			}
		case TagsMutation:
			node.Tags = slices.Clone(m.Tags)
		}
		nodesByID[targetID] = node
		return
	}

	if d, ok := digestsByID[targetID]; ok {
		switch m := mutation.(type) {
		case TombstoneMutation:
			d.Tombstoned = true
		case DetachMutation:
			d.Detached = true
		case RestoreMutation:
			if !d.Detached {
				d.Tombstoned = false
			}
		case ContentMutation:
			d.Summary = m.Content
		case TagsMutation:
			d.Tags = slices.Clone(m.Tags)
		}
		digestsByID[targetID] = d
		return
	}

	if sc, ok := contextsByID[targetID]; ok {
		switch m := mutation.(type) {
		case TombstoneMutation:
			sc.Tombstoned = true
		case DetachMutation:
			sc.Detached = true
		case RestoreMutation:
			if !sc.Detached {
				sc.Tombstoned = false
			}
		case ContentMutation:
			sc.Content = m.Content
		case TagsMutation:
			sc.Tags = slices.Clone(m.Tags)
		}
		contextsByID[targetID] = sc
	}
}

func spliceJoinedBranchReverseAsOf(
	join BranchJoin,
	nodesByID map[uuid.UUID]Node,
	nodesByBranch map[string][]uuid.UUID,
	visitedJoins map[string]bool,
	reversed *[]Node,
) error {
	if !join.Mode.SplicesJoinedBranch() || join.JoinedBranch == "" {
		return nil
	}
	dirName := ResolveLogDirName(join.JoinedBranch)
	if visitedJoins[dirName] {
		return nil
	}
	visitedJoins[dirName] = true
	defer delete(visitedJoins, dirName)

	ids := nodesByBranch[dirName]
	if len(ids) == 0 {
		return nil
	}

	startIdx := len(ids) - 1
	if join.TipNodeID != uuid.Nil() {
		for i, id := range ids {
			if id == join.TipNodeID {
				startIdx = i
				break
			}
		}
	}

	for i := startIdx; i >= 0; i-- {
		node, ok := nodesByID[ids[i]]
		if !ok {
			continue
		}
		if (join.ForkPoint != uuid.Nil() && node.ID == join.ForkPoint) || node.Type == EventBranchAnchor {
			break
		}
		if !node.IsHidden() {
			*reversed = append(*reversed, node)
			if node.Type == EventBranchJoin {
				var nested BranchJoin
				if err := json.Unmarshal(node.Data, &nested); err != nil {
					return fmt.Errorf("unmarshaling nested branch join %s: %w", node.ID, err)
				}
				if err := spliceJoinedBranchReverseAsOf(nested, nodesByID, nodesByBranch, visitedJoins, reversed); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func stitchBranchTimelineAsOf(
	branchName string,
	nodesByID map[uuid.UUID]Node,
	nodesByBranch map[string][]uuid.UUID,
) ([]Node, error) {
	current := ResolveLogDirName(branchName)
	var reversed []Node
	var cutoffID uuid.UUID
	visited := make(map[string]bool)
	visitedJoins := make(map[string]bool)

	for current != "" && !visited[current] {
		visited[current] = true
		ids := nodesByBranch[current]
		startIdx := len(ids) - 1
		if cutoffID != uuid.Nil() {
			found := -1
			for i, id := range ids {
				if id == cutoffID {
					found = i
					break
				}
			}
			if found == -1 {
				break
			}
			startIdx = found
		}

		var nextParent string
		var nextFork uuid.UUID
		for i := startIdx; i >= 0; i-- {
			node, ok := nodesByID[ids[i]]
			if !ok {
				continue
			}
			if node.Type == EventBranchAnchor {
				var anchor BranchAnchor
				if err := json.Unmarshal(node.Data, &anchor); err != nil {
					return nil, fmt.Errorf("unmarshaling branch anchor %s: %w", node.ID, err)
				}
				nextParent = ResolveLogDirName(anchor.ParentBranch)
				nextFork = anchor.ForkPoint
			}
			if !node.IsHidden() {
				reversed = append(reversed, node)
				if node.Type == EventBranchJoin {
					var join BranchJoin
					if err := json.Unmarshal(node.Data, &join); err != nil {
						return nil, fmt.Errorf("unmarshaling branch join %s: %w", node.ID, err)
					}
					if err := spliceJoinedBranchReverseAsOf(join, nodesByID, nodesByBranch, visitedJoins, &reversed); err != nil {
						return nil, err
					}
				}
			}
		}

		current = nextParent
		cutoffID = nextFork
	}

	for i, j := 0, len(reversed)-1; i < j; i, j = i+1, j-1 {
		reversed[i], reversed[j] = reversed[j], reversed[i]
	}
	return reversed, nil
}
