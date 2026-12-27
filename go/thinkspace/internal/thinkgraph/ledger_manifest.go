package thinkgraph

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

const maxLedgerLineBytes = 10 * 1024 * 1024

type LedgerManifest struct {
	ActiveShard    string `json:"active_shard"`
	EventCount     int    `json:"event_count"`
	TotalEvents    int    `json:"total_events"`
	MutationsCount int    `json:"mutations_count,omitempty"`
	DigestsCount   int    `json:"digests_count,omitempty"`
	ContextsCount  int    `json:"contexts_count,omitempty"`
}

func countDirectoryFilesWithSuffix(dirPath string, suffix string) (int, error) {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("reading directory %s: %w", dirPath, err)
	}
	count := 0
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), suffix) {
			count++
		}
	}
	return count, nil
}

// CountDiskArtifacts counts the non-event ledger files (`mutations/*.json`, `digests/*.md`, `contexts/*.md`)
// in O(1) directory scans so Rehydrator.CheckSync and SessionActivator detect out-of-band mutations or digests.
func CountDiskArtifacts(ledgerDirectory string) (mutations int, digests int, contexts int, err error) {
	mutations, err = countDirectoryFilesWithSuffix(filepath.Join(ledgerDirectory, "mutations"), ".json")
	if err != nil {
		return 0, 0, 0, err
	}
	digests, err = countDirectoryFilesWithSuffix(filepath.Join(ledgerDirectory, "digests"), ".md")
	if err != nil {
		return 0, 0, 0, err
	}
	contexts, err = countDirectoryFilesWithSuffix(filepath.Join(ledgerDirectory, "contexts"), ".md")
	if err != nil {
		return 0, 0, 0, err
	}
	return mutations, digests, contexts, nil
}

func LoadOrRebuildManifest(ledgerDirectory string, subGraphName string) (*LedgerManifest, error) {
	dirName := ResolveLogDirName(subGraphName)
	branchDir := filepath.Join(ledgerDirectory, "logs", dirName)
	if err := os.MkdirAll(branchDir, 0755); err != nil {
		return nil, fmt.Errorf("creating branch log directory %s: %w", branchDir, err)
	}

	manifestPath := filepath.Join(branchDir, "manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err == nil {
		var m LedgerManifest
		if unmarshalErr := json.Unmarshal(data, &m); unmarshalErr == nil && m.ActiveShard != "" {
			return &m, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("reading manifest %s: %w", manifestPath, err)
	}

	return RebuildManifest(ledgerDirectory, dirName)
}

func countShardEvents(shardPath string) (int, error) {
	file, err := os.Open(shardPath)
	if err != nil {
		return 0, fmt.Errorf("opening shard %s: %w", shardPath, err)
	}

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1024*1024), maxLedgerLineBytes)
	shardCount := 0
	for scanner.Scan() {
		if len(scanner.Bytes()) > 0 {
			shardCount++
		}
	}

	scanErr := scanner.Err()
	closeErr := file.Close()
	if scanErr != nil {
		return 0, errors.Join(fmt.Errorf("scanning shard %s: %w", shardPath, scanErr), closeErr)
	}
	if closeErr != nil {
		return 0, fmt.Errorf("closing shard %s: %w", shardPath, closeErr)
	}
	return shardCount, nil
}

func RebuildManifest(ledgerDirectory string, subGraphName string) (*LedgerManifest, error) {
	dirName := ResolveLogDirName(subGraphName)
	branchDir := filepath.Join(ledgerDirectory, "logs", dirName)
	entries, err := os.ReadDir(branchDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &LedgerManifest{ActiveShard: "00000.jsonl", EventCount: 0, TotalEvents: 0}, nil
		}
		return nil, fmt.Errorf("reading logs branch directory: %w", err)
	}

	var shards []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
			shards = append(shards, e.Name())
		}
	}

	if len(shards) == 0 {
		return &LedgerManifest{ActiveShard: "00000.jsonl", EventCount: 0, TotalEvents: 0}, nil
	}

	sort.Strings(shards)
	activeShard := shards[len(shards)-1]

	totalCount := 0
	eventCount := 0

	for _, shard := range shards {
		shardPath := filepath.Join(branchDir, shard)
		shardCount, countErr := countShardEvents(shardPath)
		if countErr != nil {
			return nil, countErr
		}

		totalCount += shardCount
		if shard == activeShard {
			eventCount = shardCount
		}
	}

	m := &LedgerManifest{ActiveShard: activeShard, EventCount: eventCount, TotalEvents: totalCount}
	if err := m.Save(ledgerDirectory, dirName); err != nil {
		return nil, fmt.Errorf("saving rebuilt manifest: %w", err)
	}
	return m, nil
}

func (m *LedgerManifest) Save(ledgerDirectory string, subGraphName string) error {
	dirName := ResolveLogDirName(subGraphName)
	branchDir := filepath.Join(ledgerDirectory, "logs", dirName)
	if err := os.MkdirAll(branchDir, 0755); err != nil {
		return fmt.Errorf("creating branch log directory %s: %w", branchDir, err)
	}

	// Only persist per-branch shard fields in logs/<branch>/manifest.json; chat-wide artifact counts
	// are computed dynamically on disk and stored in BadgerDB's sync watermark.
	diskView := LedgerManifest{
		ActiveShard: m.ActiveShard,
		EventCount:  m.EventCount,
		TotalEvents: m.TotalEvents,
	}
	data, err := json.MarshalIndent(&diskView, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling manifest: %w", err)
	}

	tmpFile, err := os.CreateTemp(branchDir, ".manifest-*.tmp")
	if err != nil {
		return fmt.Errorf("creating temp manifest in %s: %w", branchDir, err)
	}
	tmpName := tmpFile.Name()

	if _, writeErr := tmpFile.Write(data); writeErr != nil {
		closeErr := tmpFile.Close()
		_ = os.Remove(tmpName)
		return errors.Join(fmt.Errorf("writing temp manifest: %w", writeErr), closeErr)
	}
	if closeErr := tmpFile.Close(); closeErr != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("closing temp manifest: %w", closeErr)
	}

	destPath := filepath.Join(branchDir, "manifest.json")
	var renameErr error
	maxRetries := 1
	if runtime.GOOS == "windows" {
		maxRetries = 10
	}
	for attempt := 0; attempt < maxRetries; attempt++ {
		renameErr = os.Rename(tmpName, destPath)
		if renameErr == nil {
			return nil
		}
		time.Sleep(time.Duration(attempt+1) * time.Millisecond)
	}

	_ = os.Remove(tmpName)
	return fmt.Errorf("renaming temp manifest: %w", renameErr)
}