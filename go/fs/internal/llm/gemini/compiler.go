package gemini

import (
	"fmt"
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

// CompileGenerateContentConfig builds the Google GenAI request configuration from the ThinkBundle,
// active tool registry, ThinkState config, and YAML-loaded provider settings.
func (a *Adapter) CompileGenerateContentConfig(
	spec thinkstate.ModelSpec,
	bundle cognition.ThinkBundle,
	registry *tools.Registry,
	config thinkstate.Config,
) *genai.GenerateContentConfig {
	genaiTools := geminitools.CompileRegistryTools(registry, config)
	if len(genaiTools) == 0 && len(bundle.ContextSources) > 0 {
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

func (a *Adapter) compileHistory(bundle cognition.ThinkBundle) []*genai.Content {
	var history []*genai.Content
	for _, memory := range bundle.Trajectory.LongTermMemory {
		history = append(history, &genai.Content{
			Role:  "user",
			Parts: []*genai.Part{{Text: "[Background Memory]: " + memory}},
		})
		history = append(history, &genai.Content{
			Role:  "model",
			Parts: []*genai.Part{{Text: "Understood. I will keep this in mind."}},
		})
	}
	for _, event := range bundle.Trajectory.WorkingMemory {
		role := event.Role
		if role != "model" {
			role = "user"
		}
		history = append(history, &genai.Content{
			Role:  role,
			Parts: []*genai.Part{{Text: event.Content}},
		})
	}
	var catalyst strings.Builder
	if len(bundle.Workbench) > 0 {
		catalyst.WriteString("### Materialized Workbench\n")
		for _, item := range bundle.Workbench {
			catalyst.WriteString(fmt.Sprintf("\n--- %s ---\n```\n%s\n```\n", item.Path, item.Content))
		}
		catalyst.WriteString("\n")
	}
	if len(bundle.ContextSources) > 0 {
		catalyst.WriteString("### Attached Reference URLs (Ground your response in these sources)\n")
		for _, src := range bundle.ContextSources {
			fetchURL := strings.TrimSpace(src.RetrievalURL)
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
	history = append(history, &genai.Content{
		Role:  catalystRole,
		Parts: []*genai.Part{{Text: catalyst.String()}},
	})
	return history
}
