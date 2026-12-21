package session

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
)

// ContextSourceMatcher validates whether an attached ContextSource (built-in `fs://`,
// registered virtual scheme `wiki://`, or `http(s)://` URL) is accepted.
type ContextSourceMatcher func(kind string, rawURI string) (canonicalURI string, accepted bool)

func isHTTPURL(raw string) bool {
	return strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://")
}

func defaultContextSourceMatcher(_ string, rawURI string) (string, bool) {
	trimmed := strings.TrimSpace(rawURI)
	if isHTTPURL(trimmed) {
		return trimmed, true
	}
	return "", false
}

func sanitizeContextSources(raw []cognition.ContextSource) []cognition.ContextSource {
	return sanitizeContextSourcesWithMatcher(raw, nil)
}

func sanitizeContextSourcesWithMatcher(
	raw []cognition.ContextSource,
	matcher ContextSourceMatcher,
) []cognition.ContextSource {
	if len(raw) == 0 {
		return nil
	}
	if matcher == nil {
		matcher = defaultContextSourceMatcher
	}

	seen := make(map[string]bool, len(raw))
	var out []cognition.ContextSource
	for _, src := range raw {
		kind := strings.ToLower(strings.TrimSpace(src.Kind))
		urlStr, ok := matcher(kind, src.URL)
		if !ok || urlStr == "" || seen[urlStr] {
			continue
		}
		seen[urlStr] = true
		if kind == "" {
			kind = "web"
		}
		retrievalURL := urlStr
		if rawRet := strings.TrimSpace(src.RetrievalURL); rawRet != "" {
			if matchedRet, retOK := matcher(kind, rawRet); retOK && matchedRet != "" {
				retrievalURL = matchedRet
			}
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
	return prepareTurnPromptWithMatcher(slashReg, nil, promptText, opts)
}

func prepareTurnPromptWithMatcher(
	slashReg *flows.SlashRegistry,
	matcher ContextSourceMatcher,
	promptText string,
	opts TurnOptions,
) preparedTurnPrompt {
	opts.ContextSources = sanitizeContextSourcesWithMatcher(opts.ContextSources, matcher)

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
