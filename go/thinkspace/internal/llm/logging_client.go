package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// LoggingModelClient is a transport-level ModelClient decorator that records the full
// compiled ThinkBundle to a temp Markdown file on every generation request and logs
// only a concise file pointer and token/cache telemetry via slog.
type LoggingModelClient struct {
	logger   *slog.Logger
	debugDir string
	inner    ModelClient
}

func NewLoggingModelClient(logger *slog.Logger, debugDir string, inner ModelClient) *LoggingModelClient {
	if logger == nil {
		logger = slog.Default()
	}
	if strings.TrimSpace(debugDir) == "" {
		debugDir = filepath.Join(os.TempDir(), "thinkspace-llm")
	}
	return &LoggingModelClient{
		logger:   logger,
		debugDir: debugDir,
		inner:    inner,
	}
}

func sanitizeModelPrefix(model string) string {
	trimmed := strings.TrimSpace(model)
	if trimmed == "" {
		return "unknown"
	}
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			return r
		}
		return '_'
	}, trimmed)
}

func markdownFenceFor(content string) string {
	maxRun := 3
	run := 0
	for i := 0; i < len(content); i++ {
		if content[i] == '`' {
			run++
			if run > maxRun {
				maxRun = run
			}
		} else {
			run = 0
		}
	}
	return strings.Repeat("`", maxRun+1)
}

func writeFencedSection(b *strings.Builder, lang string, content string) {
	fence := markdownFenceFor(content)
	b.WriteString(fence)
	b.WriteString(lang)
	b.WriteByte('\n')
	b.WriteString(content)
	b.WriteByte('\n')
	b.WriteString(fence)
}

func formatThinkBundleMarkdown(spec thinkstate.ModelSpec, bundle cognition.ThinkBundle) string {
	var b strings.Builder

	fmt.Fprintf(&b, "# LLM Request Context\n\n")
	fmt.Fprintf(&b, "- **Timestamp:** %s\n", time.Now().UTC().Format(time.RFC3339Nano))
	if spec.Family != "" {
		fmt.Fprintf(&b, "- **Family:** `%s`\n", spec.Family)
	}
	fmt.Fprintf(&b, "- **Model:** `%s`\n", spec.Name)
	if spec.Intention != "" {
		fmt.Fprintf(&b, "- **Intention:** `%s`\n", spec.Intention)
	}
	if spec.Thinking != "" {
		fmt.Fprintf(&b, "- **Thinking:** `%s`\n", spec.Thinking)
	}
	if bundle.ContextStrategy != "" {
		fmt.Fprintf(&b, "- **Context Strategy:** `%s`\n", bundle.ContextStrategy)
	}
	if len(bundle.ActiveTags) > 0 {
		fmt.Fprintf(&b, "- **Active Tags:** `%s`\n", strings.Join(bundle.ActiveTags, ", "))
	}
	b.WriteString("\n")

	b.WriteString("## 1. System Rules (Persona)\n\n")
	writeFencedSection(&b, "text", bundle.Rules.Persona)
	b.WriteString("\n\n")

	if bundle.Rules.FormattingConstraints != "" {
		b.WriteString("## 2. Formatting Constraints\n\n")
		writeFencedSection(&b, "text", bundle.Rules.FormattingConstraints)
		b.WriteString("\n\n")
	}

	b.WriteString("## 3. Mapbook Layers\n\n")
	if len(bundle.Mapbook.Maps) == 0 {
		b.WriteString("_None_\n\n")
	} else {
		layerNames := make([]string, 0, len(bundle.Mapbook.Maps))
		for k := range bundle.Mapbook.Maps {
			layerNames = append(layerNames, k)
		}
		sort.Strings(layerNames)
		for _, name := range layerNames {
			fmt.Fprintf(&b, "### Layer: `%s`\n\n", name)
			writeFencedSection(&b, "text", bundle.Mapbook.Maps[name])
			b.WriteString("\n\n")
		}
	}

	stableMem := bundle.Trajectory.EffectiveStableMemory()
	recalledMem := bundle.Trajectory.EffectiveRecalledMemory()
	if bundle.Trajectory.HasPartitionedMemory() {
		fmt.Fprintf(&b, "## 4a. Stable Prefix Memory (%d items)\n\n", len(stableMem))
		if len(stableMem) == 0 {
			b.WriteString("_None_\n\n")
		} else {
			for i, mem := range stableMem {
				fmt.Fprintf(&b, "### Stable %d\n\n", i+1)
				writeFencedSection(&b, "text", mem)
				b.WriteString("\n\n")
			}
		}
	} else {
		fmt.Fprintf(&b, "## 4. Long-Term Memory (%d items)\n\n", len(stableMem))
		if len(stableMem) == 0 {
			b.WriteString("_None_\n\n")
		} else {
			for i, mem := range stableMem {
				fmt.Fprintf(&b, "### Item %d\n\n", i+1)
				writeFencedSection(&b, "text", mem)
				b.WriteString("\n\n")
			}
		}
	}

	fmt.Fprintf(&b, "## 5. Working Memory (%d events)\n\n", len(bundle.Trajectory.WorkingMemory))
	if len(bundle.Trajectory.WorkingMemory) == 0 {
		b.WriteString("_None_\n\n")
	} else {
		for i, ev := range bundle.Trajectory.WorkingMemory {
			fmt.Fprintf(&b, "### Event %d (`%s`)\n\n", i+1, ev.Role)
			writeFencedSection(&b, "text", ev.Content)
			b.WriteString("\n\n")
		}
	}

	if bundle.Trajectory.HasPartitionedMemory() {
		fmt.Fprintf(&b, "## 5b. Tail Recalled Memory (%d items)\n\n", len(recalledMem))
		if len(recalledMem) == 0 {
			b.WriteString("_None_\n\n")
		} else {
			for i, mem := range recalledMem {
				fmt.Fprintf(&b, "### Recalled %d\n\n", i+1)
				writeFencedSection(&b, "text", mem)
				b.WriteString("\n\n")
			}
		}
	}

	fmt.Fprintf(&b, "## 6. Materialized Workbench (%d files)\n\n", len(bundle.Workbench))
	if len(bundle.Workbench) == 0 {
		b.WriteString("_None_\n\n")
	} else {
		for _, item := range bundle.Workbench {
			fmt.Fprintf(&b, "### `%s` (~%d tokens)\n\n", item.Path, item.TokenCount)
			writeFencedSection(&b, "", item.Content)
			b.WriteString("\n\n")
		}
	}

	if len(bundle.ContextSources) > 0 {
		fmt.Fprintf(&b, "## 7. Attached Context Sources (%d)\n\n", len(bundle.ContextSources))
		for _, src := range bundle.ContextSources {
			fmt.Fprintf(&b, "- **%s** (`%s`): %s (retrieval: %s)\n", src.Title, src.Kind, src.URL, src.RetrievalURL)
		}
		b.WriteString("\n")
	}

	fmt.Fprintf(&b, "## 8. Catalyst (`%s`)\n\n", bundle.Trajectory.Catalyst.Role)
	writeFencedSection(&b, "text", bundle.Trajectory.Catalyst.Content)
	b.WriteByte('\n')

	if len(bundle.Trajectory.InTurnEvents) > 0 {
		fmt.Fprintf(&b, "\n## 9. In-Turn Tool Exchanges (%d events)\n\n", len(bundle.Trajectory.InTurnEvents))
		for i, ev := range bundle.Trajectory.InTurnEvents {
			if ev.ToolCall != nil {
				rawArgs, _ := json.Marshal(ev.ToolCall.Args)
				fmt.Fprintf(&b, "### In-Turn %d (`model` FunctionCall `%s`, id=`%s`, sig_bytes=%d)\n\n",
					i+1, ev.ToolCall.Name, ev.ToolCall.ID, len(ev.ToolCall.ThoughtSignature))
				writeFencedSection(&b, "json", string(rawArgs))
				b.WriteString("\n\n")
			} else if ev.ToolResponse != nil {
				fmt.Fprintf(&b, "### In-Turn %d (`user` FunctionResponse `%s`, id=`%s`)\n\n",
					i+1, ev.ToolResponse.Name, ev.ToolResponse.ID)
				writeFencedSection(&b, "text", ev.ToolResponse.Output)
				b.WriteString("\n\n")
			} else {
				fmt.Fprintf(&b, "### In-Turn %d (`%s`)\n\n", i+1, ev.Role)
				writeFencedSection(&b, "text", ev.Content)
				b.WriteString("\n\n")
			}
		}
	}

	return b.String()
}

func pruneOldMarkdownFiles(ctx context.Context, logger *slog.Logger, directory string, maxKeep int) error {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return fmt.Errorf("reading directory for pruning: %w", err)
	}

	var files []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") {
			files = append(files, entry.Name())
		}
	}
	if len(files) <= maxKeep {
		return nil
	}
	sort.Strings(files)

	for i := 0; i < len(files)-maxKeep; i++ {
		oldFile := filepath.Join(directory, files[i])
		if rmErr := os.Remove(oldFile); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) && logger != nil {
			logger.WarnContext(ctx, "failed to prune old LLM context file", "path", oldFile, "error", rmErr)
		}
	}
	return nil
}

func (c *LoggingModelClient) writeContextTempFile(ctx context.Context, spec thinkstate.ModelSpec, bundle cognition.ThinkBundle) (string, error) {
	if err := os.MkdirAll(c.debugDir, 0755); err != nil {
		return "", fmt.Errorf("creating llm debug temp directory %s: %w", c.debugDir, err)
	}

	pattern := fmt.Sprintf("llm-%019d-%s-*.md", time.Now().UTC().UnixNano(), sanitizeModelPrefix(spec.Name))
	tmpFile, err := os.CreateTemp(c.debugDir, pattern)
	if err != nil {
		return "", fmt.Errorf("creating llm debug temp file: %w", err)
	}
	tmpPath := tmpFile.Name()

	content := formatThinkBundleMarkdown(spec, bundle)
	if _, writeErr := tmpFile.WriteString(content); writeErr != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("writing llm debug temp file: %w", writeErr)
	}
	if closeErr := tmpFile.Close(); closeErr != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("closing llm debug temp file: %w", closeErr)
	}

	if pruneErr := pruneOldMarkdownFiles(ctx, c.logger, c.debugDir, 50); pruneErr != nil && c.logger != nil {
		c.logger.WarnContext(ctx, "failed pruning llm debug directory", "dir", c.debugDir, "error", pruneErr)
	}

	return tmpPath, nil
}

func (c *LoggingModelClient) GenerateContentStream(
	ctx context.Context,
	model thinkstate.ModelSpec,
	bundle cognition.ThinkBundle,
	registry *tools.Registry,
	config thinkstate.Config,
) iter.Seq2[StreamChunk, error] {
	if c == nil || c.inner == nil {
		return func(yield func(StreamChunk, error) bool) {
			yield(StreamChunk{}, fmt.Errorf("inner model client is nil"))
		}
	}

	logger := c.logger
	if logger == nil {
		logger = slog.Default()
	}

	filePath, err := c.writeContextTempFile(ctx, model, bundle)
	if err != nil {
		logger.WarnContext(ctx, "Failed recording LLM request context to temp file",
			"model", model.Name,
			"thinking", model.Thinking,
			"error", err,
		)
	} else {
		logger.InfoContext(ctx, "Recorded LLM request context",
			"family", model.Family,
			"model", model.Name,
			"thinking", model.Thinking,
			"context_strategy", bundle.ContextStrategy,
			"file", filePath,
			"active_tags", bundle.ActiveTags,
			"stable_memory_items", len(bundle.Trajectory.EffectiveStableMemory()),
			"recalled_memory_items", len(bundle.Trajectory.EffectiveRecalledMemory()),
			"workbench_files", len(bundle.Workbench),
			"context_sources", len(bundle.ContextSources),
			"working_memory_events", len(bundle.Trajectory.WorkingMemory),
			"in_turn_events", len(bundle.Trajectory.InTurnEvents),
		)
	}

	innerStream := c.inner.GenerateContentStream(ctx, model, bundle, registry, config)
	return func(yield func(StreamChunk, error) bool) {
		var lastUsage *UsageMetadata
		for chunk, streamErr := range innerStream {
			if chunk.Usage != nil {
				lastUsage = chunk.Usage
			}
			if !yield(chunk, streamErr) {
				break
			}
		}
		if lastUsage != nil {
			logger.InfoContext(ctx, "LLM stream token usage",
				"model", model.Name,
				"context_strategy", bundle.ContextStrategy,
				"prompt_tokens", lastUsage.PromptTokens,
				"cached_tokens", lastUsage.CachedTokens,
				"thoughts_tokens", lastUsage.ThoughtsTokens,
				"candidate_tokens", lastUsage.CandidateTokens,
				"total_tokens", lastUsage.TotalTokens,
			)
		}
	}
}