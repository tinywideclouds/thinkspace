package thinkgraph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
	"uuid"
)

type FileLedger struct {
	locks             [256]sync.Mutex
	MaxEventsPerShard int
	workspaceRoot     string
}

func NewFileLedger(maxEvents int, workspaceRoot string) *FileLedger {
	if maxEvents <= 0 {
		maxEvents = 1000
	}
	return &FileLedger{MaxEventsPerShard: maxEvents, workspaceRoot: workspaceRoot}
}

// getLock partitions contention by ProjectID + ChatID using a striped mutex array bound to O(1) memory.
func (l *FileLedger) getLock(c *ChatAddress) *sync.Mutex {
	var hash uint32 = 2166136261
	key := c.ProjectID + ":" + c.ChatID
	for i := 0; i < len(key); i++ {
		hash ^= uint32(key[i])
		hash *= 16777619
	}
	return &l.locks[hash%256]
}

func ResolveLogDirName(subgraphName string) string {
	if subgraphName == "" {
		return MainSubGraphName
	}
	if IsFlowSubGraph(subgraphName) || IsEpicSubGraph(subgraphName) {
		parts := strings.Split(subgraphName, "/")
		return parts[0]
	}
	return strings.ReplaceAll(subgraphName, "/", "_")
}

func writeLedgerFileAtomic(destPath string, data []byte) error {
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("creating ledger directory %s: %w", dir, err)
	}

	tmpFile, err := os.CreateTemp(dir, ".tmp-ledger-*")
	if err != nil {
		return fmt.Errorf("creating temp ledger file in %s: %w", dir, err)
	}
	tmpName := tmpFile.Name()

	if _, writeErr := tmpFile.Write(data); writeErr != nil {
		closeErr := tmpFile.Close()
		_ = os.Remove(tmpName)
		return errors.Join(fmt.Errorf("writing temp ledger file: %w", writeErr), closeErr)
	}
	if closeErr := tmpFile.Close(); closeErr != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("closing temp ledger file: %w", closeErr)
	}

	maxRetries := 1
	if runtime.GOOS == "windows" {
		maxRetries = 10
	}
	var renameErr error
	for attempt := 0; attempt < maxRetries; attempt++ {
		renameErr = os.Rename(tmpName, destPath)
		if renameErr == nil {
			return nil
		}
		time.Sleep(time.Duration(attempt+1) * time.Millisecond)
	}
	_ = os.Remove(tmpName)
	return fmt.Errorf("renaming temp ledger file to %s: %w", destPath, renameErr)
}

func (l *FileLedger) AppendEvent(ctx context.Context, c *ChatAddress, event Event) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	mu := l.getLock(c)
	mu.Lock()
	defer mu.Unlock()

	name := c.Name
	if name == "" {
		name = MainSubGraphName
	}

	ledgerDir := filepath.Join(l.workspaceRoot, c.ProjectID, "chats", c.ChatID, "ledger")
	dirName := ResolveLogDirName(name)

	manifest, err := LoadOrRebuildManifest(ledgerDir, dirName)
	if err != nil {
		return fmt.Errorf("loading manifest: %w", err)
	}

	if manifest.EventCount >= l.MaxEventsPerShard {
		var i int
		if _, scanErr := fmt.Sscanf(manifest.ActiveShard, "%d.jsonl", &i); scanErr != nil {
			return fmt.Errorf("parsing active shard filename %q: %w", manifest.ActiveShard, scanErr)
		}
		manifest.ActiveShard = fmt.Sprintf("%05d.jsonl", i+1)
		manifest.EventCount = 0
	}

	if event.GraphID.IsZero() {
		event.GraphID = c.GraphID
	}

	b, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshaling event: %w", err)
	}

	logsDir := filepath.Join(ledgerDir, "logs", dirName)
	if err := os.MkdirAll(logsDir, 0755); err != nil {
		return fmt.Errorf("creating logs directory %s: %w", logsDir, err)
	}

	shardPath := filepath.Join(logsDir, manifest.ActiveShard)
	f, err := os.OpenFile(shardPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("opening ledger shard: %w", err)
	}

	if _, writeErr := f.Write(append(b, '\n')); writeErr != nil {
		return errors.Join(fmt.Errorf("writing event: %w", writeErr), f.Close())
	}

	if closeErr := f.Close(); closeErr != nil {
		return fmt.Errorf("closing ledger shard: %w", closeErr)
	}

	manifest.EventCount++
	manifest.TotalEvents++
	return manifest.Save(ledgerDir, dirName)
}

func (l *FileLedger) SaveDigest(ctx context.Context, c *ChatAddress, digest DigestMeta) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	mu := l.getLock(c)
	mu.Lock()
	defer mu.Unlock()

	digestsDir := filepath.Join(l.workspaceRoot, c.ProjectID, "chats", c.ChatID, "ledger", "digests")

	fm := struct {
		ID         string   `yaml:"id"`
		Kind       string   `yaml:"kind,omitempty"`
		Title      string   `yaml:"title,omitempty"`
		Sticky     bool     `yaml:"sticky"`
		Tags       []string `yaml:"tags,omitempty"`
		Summarizes []string `yaml:"summarizes,omitempty"`
		Tombstoned bool     `yaml:"tombstoned"`
	}{
		ID:         digest.ID.String(),
		Kind:       string(digest.EffectiveKind()),
		Title:      strings.TrimSpace(digest.Title),
		Sticky:     digest.IsSticky,
		Tags:       digest.Tags,
		Tombstoned: digest.Tombstoned,
	}

	for _, id := range digest.SummarizedEvents {
		fm.Summarizes = append(fm.Summarizes, id.String())
	}

	fmBytes, err := yaml.Marshal(&fm)
	if err != nil {
		return fmt.Errorf("marshaling digest frontmatter: %w", err)
	}

	content := fmt.Sprintf("---\n%s---\n%s\n", string(fmBytes), digest.Summary)
	filePath := filepath.Join(digestsDir, digest.ID.String()+".md")
	return writeLedgerFileAtomic(filePath, []byte(content))
}

func (l *FileLedger) SaveSpaceContext(ctx context.Context, c *ChatAddress, spaceCtx SpaceContext) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	mu := l.getLock(c)
	mu.Lock()
	defer mu.Unlock()

	contextsDir := filepath.Join(l.workspaceRoot, c.ProjectID, "chats", c.ChatID, "ledger", "contexts")

	fm := struct {
		ID         string   `yaml:"id"`
		Tags       []string `yaml:"tags,omitempty"`
		Tombstoned bool     `yaml:"tombstoned"`
	}{
		ID:         spaceCtx.ID.String(),
		Tags:       spaceCtx.Tags,
		Tombstoned: spaceCtx.Tombstoned,
	}

	fmBytes, err := yaml.Marshal(&fm)
	if err != nil {
		return fmt.Errorf("marshaling context frontmatter: %w", err)
	}

	content := fmt.Sprintf("---\n%s---\n%s\n", string(fmBytes), spaceCtx.Content)
	filePath := filepath.Join(contextsDir, spaceCtx.ID.String()+".md")
	return writeLedgerFileAtomic(filePath, []byte(content))
}

func (l *FileLedger) SaveMutation(ctx context.Context, c *ChatAddress, mutation Mutator) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}
	if mutation == nil {
		return fmt.Errorf("mutation is nil")
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	mu := l.getLock(c)
	mu.Lock()
	defer mu.Unlock()

	mutationsDir := filepath.Join(l.workspaceRoot, c.ProjectID, "chats", c.ChatID, "ledger", "mutations")

	b, err := json.MarshalIndent(mutation, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling mutation: %w", err)
	}

	tsNano := mutation.Time().UnixNano()
	if tsNano <= 0 {
		tsNano = time.Now().UTC().UnixNano()
	}
	// Include a monotonic UUIDv7 suffix so two mutations targeting the same node in the same
	// clock tick never overwrite each other on disk while remaining strictly time-ordered.
	seqID := uuid.NewV7()
	filename := fmt.Sprintf("%019d_%s_%s.json", tsNano, seqID.String(), mutation.Target().String())
	filePath := filepath.Join(mutationsDir, filename)
	return writeLedgerFileAtomic(filePath, b)
}
