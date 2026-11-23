package session

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// ProjectCandidateForSpace delegates candidate projection to the active ThinkState when it
// implements thinkstate.CandidateProjector, falling back to clean file snapshots or diffs.
func ProjectCandidateForSpace(ctx context.Context, space thinkstate.ThinkState, cand flows.Candidate) string {
	if space != nil {
		if projector, ok := space.(thinkstate.CandidateProjector); ok {
			projected, err := projector.ProjectCandidate(ctx, thinkstate.CandidateSnapshot{
				Files:      cand.Files,
				RawPayload: cand.RawPayload,
				Diff:       cand.Diff,
			})
			if err == nil && strings.TrimSpace(projected) != "" {
				return projected
			}
		}
	}

	if len(cand.Files) > 0 {
		paths := make([]string, 0, len(cand.Files))
		for p := range cand.Files {
			paths = append(paths, p)
		}
		slices.Sort(paths)

		var sb strings.Builder
		for _, p := range paths {
			content := cand.Files[p]
			fmt.Fprintf(&sb, "#### File `%s`\n```%s\n%s\n```\n\n", p, fenceLanguageForPath(p), strings.TrimRight(content, "\n"))
		}
		return strings.TrimSpace(sb.String())
	}

	if strings.TrimSpace(cand.Diff) != "" {
		return fmt.Sprintf("```diff\n%s\n```", strings.TrimSpace(cand.Diff))
	}

	if strings.TrimSpace(cand.RawPayload) != "" {
		return strings.TrimSpace(cand.RawPayload)
	}

	return "_(No file changes recorded)_"
}

func fenceLanguageForPath(path string) string {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	switch ext {
	case "go", "mod", "sum", "md", "yaml", "yml", "json", "sh", "sql", "ts", "js", "html", "css":
		return ext
	default:
		return ""
	}
}

// extractSynthesisReasoning extracts the synthesis worker's architectural merge rationale
// from either a JSON patch payload ("thought" field) or introductory prose before patch blocks.
func extractSynthesisReasoning(rawPayload string) string {
	trimmed := strings.TrimSpace(rawPayload)
	if trimmed == "" {
		return ""
	}

	cleaned := trimmed
	if healed, modified := llm.DefaultJSONHealer().Heal(trimmed); modified {
		cleaned = healed
	}

	var jsonEnvelope struct {
		Thought string `json:"thought"`
	}
	if err := json.Unmarshal([]byte(cleaned), &jsonEnvelope); err == nil && strings.TrimSpace(jsonEnvelope.Thought) != "" {
		return strings.TrimSpace(jsonEnvelope.Thought)
	}

	if idx := strings.Index(trimmed, "\n### "); idx > 0 {
		return strings.TrimSpace(trimmed[:idx])
	}
	if strings.HasPrefix(trimmed, "### ") {
		return ""
	}

	return trimmed
}
