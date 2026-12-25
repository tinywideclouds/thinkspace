package gemini

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	geminitools "github.com/tinywideclouds.com/thinkspace/internal/session/tools/gemini"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func declaredToolNames(genaiTools []*genai.Tool) []string {
	var names []string
	for _, t := range genaiTools {
		if t == nil {
			continue
		}
		if t.URLContext != nil {
			names = append(names, "url_context")
		}
		for _, fn := range t.FunctionDeclarations {
			if fn != nil && fn.Name != "" {
				names = append(names, fn.Name)
			}
		}
	}
	sort.Strings(names)
	return names
}

func hasNonEmptyContextSourceURL(sources []cognition.ContextSource) bool {
	for _, src := range sources {
		if strings.TrimSpace(src.RetrievalURL) != "" || strings.TrimSpace(src.URL) != "" {
			return true
		}
	}
	return false
}

// CompileGenerateContentConfig builds the Google GenAI request configuration from the ThinkBundle,
// active tool registry, ThinkState config, and YAML-loaded provider settings.
func (a *Adapter) CompileGenerateContentConfig(
	spec thinkstate.ModelSpec,
	bundle cognition.ThinkBundle,
	registry *tools.Registry,
	config thinkstate.Config,
) *genai.GenerateContentConfig {
	genaiTools := geminitools.CompileRegistryTools(registry, config)
	if len(genaiTools) == 0 && hasNonEmptyContextSourceURL(bundle.ContextSources) {
		genaiTools = []*genai.Tool{{URLContext: &genai.URLContext{}}}
	}

	sysPrompt := a.compileSystemInstruction(bundle)
	temp := a.providerConfig.EffectiveTemperature(spec.Name)

	genaiConfig := &genai.GenerateContentConfig{
		SystemInstruction: &genai.Content{Parts: []*genai.Part{{Text: sysPrompt}}},
		Tools:             genaiTools,
		Temperature:       genai.Ptr(temp),
	}

	if wireLevel := a.providerConfig.ResolveThinkingLevel(spec.Name, spec.Thinking); wireLevel != "" {
		genaiConfig.ThinkingConfig = &genai.ThinkingConfig{
			ThinkingLevel:   genai.ThinkingLevel(wireLevel),
			IncludeThoughts: a.providerConfig.EffectiveIncludeThoughts(spec.Name),
		}
	}

	return genaiConfig
}

func (a *Adapter) compileSystemInstruction(bundle cognition.ThinkBundle) string {
	var b strings.Builder
	b.WriteString(bundle.Rules.Persona)
	if bundle.Rules.FormattingConstraints != "" {
		b.WriteString("\n\n")
		b.WriteString(bundle.Rules.FormattingConstraints)
	}
	if len(bundle.Mapbook.Maps) > 0 {
		b.WriteString("\n\n### THE MAPBOOK\n")
		mapNames := make([]string, 0, len(bundle.Mapbook.Maps))
		for mapName := range bundle.Mapbook.Maps {
			mapNames = append(mapNames, mapName)
		}
		sort.Strings(mapNames)
		for _, mapName := range mapNames {
			b.WriteString(fmt.Sprintf("\n--- %s ---\n%s\n", mapName, bundle.Mapbook.Maps[mapName]))
		}
	}
	return b.String()
}

func compileInTurnPart(ev cognition.TrajectoryEvent) (role string, part *genai.Part) {
	if ev.ToolCall != nil {
		argsCopy := map[string]any{}
		if ev.ToolCall.Args != nil {
			argsCopy = maps.Clone(ev.ToolCall.Args)
		}
		return "model", &genai.Part{
			FunctionCall: &genai.FunctionCall{
				ID:   ev.ToolCall.ID,
				Name: ev.ToolCall.Name,
				Args: argsCopy,
			},
			ThoughtSignature: slices.Clone(ev.ToolCall.ThoughtSignature),
		}
	}
	if ev.ToolResponse != nil {
		return "user", &genai.Part{
			FunctionResponse: &genai.FunctionResponse{
				ID:   ev.ToolResponse.ID,
				Name: ev.ToolResponse.Name,
				Response: map[string]any{
					"output": ev.ToolResponse.Output,
				},
			},
		}
	}
	r := ev.Role
	if r != "model" {
		r = "user"
	}
	return r, &genai.Part{Text: ev.Content}
}

// appendCoalescedContent appends part to history, merging consecutive parts that share the same
// role (e.g. model text followed by model FunctionCall, or parallel FunctionCalls/FunctionResponses)
// and guaranteeing the initial message role is always "user" so Gemini strict turn alternation never 400s.
func appendCoalescedContent(history []*genai.Content, role string, part *genai.Part) []*genai.Content {
	if part == nil {
		return history
	}
	if len(history) == 0 && role == "model" {
		history = append(history, &genai.Content{
			Role:  "user",
			Parts: []*genai.Part{{Text: "[Conversation Context Continues]"}},
		})
	}
	if len(history) > 0 && history[len(history)-1].Role == role {
		last := history[len(history)-1]
		last.Parts = append(last.Parts, part)
		return history
	}
	return append(history, &genai.Content{
		Role:  role,
		Parts: []*genai.Part{part},
	})
}

func (a *Adapter) compileHistory(bundle cognition.ThinkBundle) []*genai.Content {
	var history []*genai.Content

	// 1. Prefix-stable invariants (sticky digests & global untagged SpaceContexts) stay anchored
	// ahead of WorkingMemory so they never shift token offsets mid-conversation.
	for _, memory := range bundle.Trajectory.EffectiveStableMemory() {
		if strings.TrimSpace(memory) == "" {
			continue
		}
		history = append(history, &genai.Content{
			Role:  "user",
			Parts: []*genai.Part{{Text: "[Background Memory]: " + memory}},
		})
		history = append(history, &genai.Content{
			Role:  "model",
			Parts: []*genai.Part{{Text: "Understood. I will keep this in mind."}},
		})
	}

	// 2. Append-only post-horizon WorkingMemory turns.
	for _, event := range bundle.Trajectory.WorkingMemory {
		role := event.Role
		if role != "model" {
			role = "user"
		}
		history = appendCoalescedContent(history, role, &genai.Part{Text: event.Content})
	}

	// 3. Turn-volatile tail envelope: dynamic tag-recalled digests, materialized workbench files,
	// external context URLs, and the triggering Catalyst prompt.
	var catalyst strings.Builder
	recalled := bundle.Trajectory.EffectiveRecalledMemory()
	if len(recalled) > 0 {
		hasNonEmptyRecall := false
		for _, item := range recalled {
			trimmed := strings.TrimSpace(item)
			if trimmed == "" {
				continue
			}
			if !hasNonEmptyRecall {
				catalyst.WriteString("### Recalled Context & Active Lenses\n")
				hasNonEmptyRecall = true
			}
			catalyst.WriteString("\n")
			catalyst.WriteString(trimmed)
			catalyst.WriteString("\n")
		}
		if hasNonEmptyRecall {
			catalyst.WriteString("\n")
		}
	}

	if len(bundle.Workbench) > 0 {
		catalyst.WriteString("### Materialized Workbench\n")
		for _, item := range bundle.Workbench {
			catalyst.WriteString(fmt.Sprintf("\n--- %s ---\n```\n%s\n```\n", item.Path, item.Content))
		}
		catalyst.WriteString("\n")
	}
	if hasNonEmptyContextSourceURL(bundle.ContextSources) {
		catalyst.WriteString("### Attached Reference URLs (Ground your response in these sources)\n")
		for _, src := range bundle.ContextSources {
			fetchURL := strings.TrimSpace(src.RetrievalURL)
			if fetchURL == "" {
				fetchURL = strings.TrimSpace(src.URL)
			}
			if fetchURL == "" {
				continue
			}
			title := strings.TrimSpace(src.Title)
			if title != "" {
				fmt.Fprintf(&catalyst, "- %s: %s\n", title, fetchURL)
			} else {
				fmt.Fprintf(&catalyst, "- %s\n", fetchURL)
			}
		}
		catalyst.WriteString("\n")
	}
	catalyst.WriteString(bundle.Trajectory.Catalyst.Content)
	catalystRole := bundle.Trajectory.Catalyst.Role
	if catalystRole != "model" {
		catalystRole = "user"
	}
	history = appendCoalescedContent(history, catalystRole, &genai.Part{Text: catalyst.String()})

	// 4. Post-catalyst tool calls and tool responses using native FunctionCall / FunctionResponse parts.
	for _, ev := range bundle.Trajectory.InTurnEvents {
		role, part := compileInTurnPart(ev)
		history = appendCoalescedContent(history, role, part)
	}

	return history
}