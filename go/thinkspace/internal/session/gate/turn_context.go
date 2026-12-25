package gate

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// BuildCandidateReviewOptions constructs a candidate review roster pairing each candidate branch
// with its agent label, verification status/trace, and lightweight changed-file pointers.
func BuildCandidateReviewOptions(candidates []flows.Candidate, records []flows.AgentRecord) []CandidateReviewOption {
	if len(candidates) == 0 {
		return nil
	}
	recordByCand := make(map[string]flows.AgentRecord, len(records))
	recordByAgent := make(map[string]flows.AgentRecord, len(records))
	for _, r := range records {
		if r.CandidateID != "" {
			recordByCand[candidate.NormalizeID(r.CandidateID)] = r
		}
		if r.AgentID != "" {
			recordByAgent[r.AgentID] = r
		}
	}

	opts := make([]CandidateReviewOption, 0, len(candidates))
	for _, c := range candidates {
		normID := candidate.NormalizeID(c.ID)
		rec, hasRec := recordByCand[normID]
		if !hasRec && c.AgentID != "" {
			rec, hasRec = recordByAgent[c.AgentID]
		}

		agentID := c.AgentID
		if agentID == "" && hasRec {
			agentID = rec.AgentID
		}

		trace := strings.TrimSpace(c.Trace)
		if trace == "" && hasRec {
			trace = strings.TrimSpace(rec.VerificationTrace)
		}

		var filesCopy []workbench.FileChangeRef
		if hasRec && len(rec.Files) > 0 {
			filesCopy = append([]workbench.FileChangeRef(nil), rec.Files...)
		} else if len(c.Diff) > 0 {
			filesCopy = workbench.SummarizeUnifiedDiff(c.Diff)
		}

		opts = append(opts, CandidateReviewOption{
			CandidateID:       normID,
			BranchRef:         c.BranchRef(),
			AgentID:           agentID,
			Passed:            c.Passed,
			IsSynthesis:       strings.EqualFold(agentID, "synthesis") || strings.Contains(normID, "-synthesis"),
			VerificationTrace: trace,
			Files:             filesCopy,
		})
	}
	return opts
}

// ProjectTurnContext projects a ThinkBundle and attention focus into a TurnContext.
// LongTermMemory uses Trajectory.CombinedLongTermMemory() (StableMemory followed by RecalledMemory)
// so RetainedDigestIndices maps deterministically back onto both partitions.
func ProjectTurnContext(spaceID, chatID string, responseID uuid.UUID, stage ContextStage, bundle *cognition.ThinkBundle, focus thinkgraph.AttentionFocus) TurnContext {
	var recentHistory []string
	if bundle != nil {
		for _, memory := range bundle.Trajectory.WorkingMemory {
			recentHistory = append(recentHistory, fmt.Sprintf("[%s] %s", memory.Role, memory.Content))
		}
		if bundle.Trajectory.Catalyst.Content != "" {
			recentHistory = append(recentHistory, fmt.Sprintf("[catalyst] %s", bundle.Trajectory.Catalyst.Content))
		}
	}

	var fileContexts []FileContext
	seenPaths := make(map[string]bool)

	if bundle != nil {
		for _, item := range bundle.Workbench {
			seenPaths[item.Path] = true
			fileContexts = append(fileContexts, FileContext{
				Path:       item.Path,
				Level:      "injected",
				TokenCount: item.TokenCount,
			})
		}

		for _, mf := range extractMapbookFileContexts(bundle.Mapbook.Maps, seenPaths) {
			seenPaths[mf.Path] = true
			fileContexts = append(fileContexts, mf)
		}
	}

	turnContext := TurnContext{
		SpaceID:       spaceID,
		ChatID:        chatID,
		ResponseID:    responseID,
		Stage:         stage,
		RecentHistory: recentHistory,
		FileContexts:  fileContexts,
		Focus:         focus,
	}

	if bundle != nil {
		turnContext.ManagerSystemPrompt = bundle.Rules.Persona
		turnContext.LongTermMemory = bundle.Trajectory.CombinedLongTermMemory()
	}

	return turnContext
}

// BuildBundledWorkerThinkBundle merges multiple parallel sub-agent ThinkBundles into a single
// aggregate ThinkBundle for unified context review and token estimation.
func BuildBundledWorkerThinkBundle(tasks []flows.SubAgentTask, bundles []*cognition.ThinkBundle) cognition.ThinkBundle {
	if len(bundles) == 0 {
		return cognition.ThinkBundle{}
	}

	var combined cognition.ThinkBundle
	for _, b := range bundles {
		if b != nil {
			combined.Rules = b.Rules
			combined.Mapbook = b.Mapbook
			break
		}
	}

	seenDigests := make(map[string]bool)
	seenPaths := make(map[string]bool)

	for i, b := range bundles {
		if b == nil {
			continue
		}
		for _, ltm := range b.Trajectory.LongTermMemory {
			if ltm != "" && !seenDigests[ltm] {
				seenDigests[ltm] = true
				combined.Trajectory.LongTermMemory = append(combined.Trajectory.LongTermMemory, ltm)
			}
		}

		agentLabel := fmt.Sprintf("agent-%d", i+1)
		if i < len(tasks) && strings.TrimSpace(tasks[i].AgentID) != "" {
			agentLabel = tasks[i].AgentID
		}
		if b.Trajectory.Catalyst.Content != "" {
			combined.Trajectory.WorkingMemory = append(combined.Trajectory.WorkingMemory, cognition.TrajectoryEvent{
				Role:    agentLabel,
				Content: b.Trajectory.Catalyst.Content,
			})
		}

		for _, item := range b.Workbench {
			if !seenPaths[item.Path] {
				seenPaths[item.Path] = true
				combined.Workbench = append(combined.Workbench, item)
			}
		}
	}

	if len(combined.Trajectory.WorkingMemory) > 0 {
		last := combined.Trajectory.WorkingMemory[len(combined.Trajectory.WorkingMemory)-1]
		combined.Trajectory.WorkingMemory = combined.Trajectory.WorkingMemory[:len(combined.Trajectory.WorkingMemory)-1]
		combined.Trajectory.Catalyst = last
	}

	return combined
}

// FormatBundlePreviewMarkdown renders a human-readable Markdown snapshot of a ThinkBundle
// for persistence via Service.SaveContextPreview.
func FormatBundlePreviewMarkdown(title string, bundle *cognition.ThinkBundle) string {
	if bundle == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", title)

	if bundle.ContextStrategy != "" {
		fmt.Fprintf(&b, "- **Context Strategy:** `%s`\n\n", bundle.ContextStrategy)
	}

	b.WriteString("## System Persona\n\n```text\n")
	b.WriteString(bundle.Rules.Persona)
	b.WriteString("\n```\n\n")

	if bundle.Rules.FormattingConstraints != "" {
		b.WriteString("## Formatting Constraints\n\n```text\n")
		b.WriteString(bundle.Rules.FormattingConstraints)
		b.WriteString("\n```\n\n")
	}

	combinedLTM := bundle.Trajectory.CombinedLongTermMemory()
	if len(combinedLTM) > 0 {
		b.WriteString("## Long-Term Memory / Context Digest\n\n")
		for i, item := range combinedLTM {
			fmt.Fprintf(&b, "### Item %d\n\n%s\n\n", i+1, item)
		}
	}

	if len(bundle.Trajectory.WorkingMemory) > 0 {
		b.WriteString("## Working Memory\n\n")
		for _, ev := range bundle.Trajectory.WorkingMemory {
			fmt.Fprintf(&b, "- **[%s]**: %s\n", ev.Role, ev.Content)
		}
		b.WriteString("\n")
	}

	if len(bundle.Workbench) > 0 {
		b.WriteString("## Materialized Workbench Files\n\n")
		for _, item := range bundle.Workbench {
			fmt.Fprintf(&b, "### `%s` (~%d tokens)\n\n```\n%s\n```\n\n", item.Path, item.TokenCount, item.Content)
		}
	}

	if bundle.Trajectory.Catalyst.Content != "" {
		fmt.Fprintf(&b, "## Catalyst (`%s`)\n\n%s\n", bundle.Trajectory.Catalyst.Role, bundle.Trajectory.Catalyst.Content)
	}

	return b.String()
}

func extractMapbookFileContexts(maps map[string]string, alreadySeen map[string]bool) []FileContext {
	if len(maps) == 0 {
		return nil
	}

	layers := make([]string, 0, len(maps))
	for k := range maps {
		layers = append(layers, k)
	}
	sort.Slice(layers, func(i, j int) bool {
		li, lj := strings.ToLower(layers[i]), strings.ToLower(layers[j])
		if li != lj {
			if strings.Contains(li, "skeleton") || strings.Contains(li, "ast") {
				return true
			}
			if strings.Contains(lj, "skeleton") || strings.Contains(lj, "ast") {
				return false
			}
		}
		return li < lj
	})

	var results []FileContext
	localSeen := make(map[string]bool)

	for _, layer := range layers {
		content := maps[layer]
		if strings.TrimSpace(content) == "" {
			continue
		}

		level := "structural"
		lowerLayer := strings.ToLower(layer)
		if strings.Contains(lowerLayer, "skeleton") || strings.Contains(lowerLayer, "ast") {
			level = "skeleton"
		}

		for _, rawLine := range strings.Split(content, "\n") {
			cand := parseFilePathCandidate(rawLine)
			if cand == "" || alreadySeen[cand] || localSeen[cand] {
				continue
			}
			localSeen[cand] = true
			results = append(results, FileContext{
				Path:       cand,
				Level:      level,
				TokenCount: 0,
			})
		}
	}

	return results
}

func parseFilePathCandidate(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return ""
	}

	for _, prefix := range []string{"// File:", "// file:", "File:", "file:", "===", "---"} {
		if strings.HasPrefix(trimmed, prefix) {
			trimmed = strings.TrimPrefix(trimmed, prefix)
			trimmed = strings.TrimSuffix(trimmed, "===")
			trimmed = strings.TrimSuffix(trimmed, "---")
			trimmed = strings.TrimSpace(trimmed)
			break
		}
	}

	trimmed = strings.TrimLeft(trimmed, "│├└─ \t")
	trimmed = strings.TrimSpace(trimmed)

	if trimmed == "" || strings.HasSuffix(trimmed, "/") || strings.ContainsAny(trimmed, " \t(){};=") {
		return ""
	}

	base := filepath.Base(trimmed)
	ext := filepath.Ext(base)
	if ext != "" || base == "Dockerfile" || base == "Makefile" {
		return filepath.ToSlash(trimmed)
	}

	return ""
}
