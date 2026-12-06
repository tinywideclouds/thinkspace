package session

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
)

func isHTTPURL(raw string) bool {
	return strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://")
}

func sanitizeContextSources(raw []cognition.ContextSource) []cognition.ContextSource {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw))
	var out []cognition.ContextSource
	for _, src := range raw {
		urlStr := strings.TrimSpace(src.URL)
		if urlStr == "" || !isHTTPURL(urlStr) || seen[urlStr] {
			continue
		}
		seen[urlStr] = true
		kind := strings.ToLower(strings.TrimSpace(src.Kind))
		if kind == "" {
			kind = "web"
		}
		retrievalURL := strings.TrimSpace(src.RetrievalURL)
		if !isHTTPURL(retrievalURL) {
			retrievalURL = urlStr
		}
		out = append(out, cognition.ContextSource{
			Kind:         kind,
			Title:        strings.TrimSpace(src.Title),
			URL:          urlStr,
			RetrievalURL: retrievalURL,
			Description:  strings.TrimSpace(src.Description),
		})
	}
	return out
}

func composePromptWithAdditionalContext(base string, additional string) string {
	extra := strings.TrimSpace(additional)
	if extra == "" {
		return base
	}
	if strings.TrimSpace(base) == "" {
		return extra
	}
	return fmt.Sprintf("%s\n\nAdditional Context:\n%s", strings.TrimSpace(base), extra)
}

func applySlashCommandFromRegistry(
	slashReg *flows.SlashRegistry,
	promptText string,
	opts TurnOptions,
) (cleanPrompt string, effectiveOpts TurnOptions) {
	effectiveOpts = opts
	if effectiveOpts.FlowOverride != "" || effectiveOpts.RoleOverride != "" {
		return promptText, effectiveOpts
	}
	if slashReg == nil {
		slashReg = flows.DefaultSlashRegistry()
	}

	cmd, remainder, matched := slashReg.MatchInput(promptText)
	if !matched {
		return promptText, effectiveOpts
	}

	if cmd.FlowOverride != "" {
		effectiveOpts.FlowOverride = cmd.FlowOverride
	}
	if cmd.RoleOverride != "" {
		effectiveOpts.RoleOverride = cmd.RoleOverride
	}

	if cmd.Kind == flows.SlashKindTemplate {
		if remainder != "" {
			if strings.TrimSpace(effectiveOpts.AdditionalContext) != "" {
				effectiveOpts.AdditionalContext = remainder + "\n" + strings.TrimSpace(effectiveOpts.AdditionalContext)
			} else {
				effectiveOpts.AdditionalContext = remainder
			}
		}
		return cmd.Prompt, effectiveOpts
	}

	return remainder, effectiveOpts
}

type preparedTurnPrompt struct {
	cleanPrompt     string
	persistedPrompt string
	effectiveOpts   TurnOptions
	promptMeta      map[string]string
}

// prepareTurnPrompt resolves slash commands, composes additional context, sanitizes attached
// ContextSources, and computes both the LLM-facing cleanPrompt and the ledger-persisted prompt.
func prepareTurnPrompt(
	slashReg *flows.SlashRegistry,
	promptText string,
	opts TurnOptions,
) preparedTurnPrompt {
	opts.ContextSources = sanitizeContextSources(opts.ContextSources)

	cleanPrompt, effectiveOpts := applySlashCommandFromRegistry(slashReg, promptText, opts)
	cleanPrompt = composePromptWithAdditionalContext(cleanPrompt, effectiveOpts.AdditionalContext)

	persistedPrompt := composePromptWithAdditionalContext(promptText, opts.AdditionalContext)
	if strings.TrimSpace(persistedPrompt) == "" {
		if effectiveOpts.FlowOverride != "" {
			persistedPrompt = "/" + effectiveOpts.FlowOverride
		} else if len(effectiveOpts.ContextSources) > 0 {
			persistedPrompt = "Summarize the key points from the attached reference sources."
			cleanPrompt = persistedPrompt
		}
	}

	var promptMeta map[string]string
	if len(effectiveOpts.ContextSources) > 0 {
		if rawSources, marshalErr := json.Marshal(effectiveOpts.ContextSources); marshalErr == nil {
			promptMeta = map[string]string{"context_sources": string(rawSources)}
		}
	}

	return preparedTurnPrompt{
		cleanPrompt:     cleanPrompt,
		persistedPrompt: persistedPrompt,
		effectiveOpts:   effectiveOpts,
		promptMeta:      promptMeta,
	}
}
