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
	ActiveShard string `json:"active_shard"`
	EventCount  int    `json:"event_count"`
	TotalEvents int    `json:"total_events"`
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
	// Reduced GC pressure via larger initial buffer for multi-megabyte payloads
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

	data, err := json.MarshalIndent(m, "", "  ")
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
