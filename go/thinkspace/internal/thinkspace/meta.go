package thinkspace

import (
	"strings"
	"time"
)

const (
	WorkbenchLocation   = "workbench"
	DefaultSourceRootID = "main"
)

// NormalizeSourceRootID canonicalizes a source root identifier, defaulting empty strings to "main".
func NormalizeSourceRootID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return DefaultSourceRootID
	}
	return trimmed
}

// NormalizeSemanticTag canonicalizes a single user or model tag (e.g. "[Southern Gothic]", "#Blues")
// into a lowercase hyphenated token ("southern-gothic", "blues"), preserving slash-scoped code tags ("internal/math").
func NormalizeSemanticTag(raw string) string {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	trimmed = strings.Trim(trimmed, "[]#\"'`")
	trimmed = strings.TrimSpace(trimmed)
	if trimmed == "" {
		return ""
	}

	var sb strings.Builder
	prevHyphen := false
	for _, r := range trimmed {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '/' || r == '.':
			sb.WriteRune(r)
			prevHyphen = false
		case r == '-' || r == '_' || r == ' ':
			if sb.Len() > 0 && !prevHyphen {
				sb.WriteByte('-')
				prevHyphen = true
			}
		}
	}
	return strings.Trim(sb.String(), "-/.")
}

// NormalizeSemanticTags deduplicates and canonicalizes a slice of semantic tags in stable order.
func NormalizeSemanticTags(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw))
	var out []string
	for _, item := range raw {
		norm := NormalizeSemanticTag(item)
		if norm != "" && !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
		}
		}
	return out
}

// CreateSpaceOptions configures a newly materialized ThinkSpace directory on disk.
type CreateSpaceOptions struct {
	ID         string
	Name       string
	ThinkState string
}

// CreateChatOptions configures optional source-root binding, initial ThinkState, and per-chat
// focus/convention instructions on chat creation.
type CreateChatOptions struct {
	Name             string
	SourceRoot       string
	ActiveThinkState string
	FocusPrompt      string
}

// ChatMeta separates the stable directory ID from the mutable display name, binds the chat
// to a single SourceRoot inside the ThinkSpace's Workbench (defaulting to "main"), and tracks
// active ThinkState and branch-to-GraphID topology routing.
type ChatMeta struct {
	ID                     string            `json:"id"`
	Name                   string            `json:"name"`
	CreatedAt              time.Time         `json:"created_at"`
	SourceRoot             string            `json:"source_root,omitempty"`
	ActiveThinkState       string            `json:"active_think_state"`
	InitializedThinkStates []string          `json:"initialized_think_states"`
	ActiveBranch           string            `json:"active_branch"`
	BranchGraphIDs         map[string]string `json:"branch_graph_ids,omitempty"`
}

// EffectiveSourceRoot returns the chat's bound SourceRoot ID, defaulting to "main" when omitted.
func (m ChatMeta) EffectiveSourceRoot() string {
	return NormalizeSourceRootID(m.SourceRoot)
}