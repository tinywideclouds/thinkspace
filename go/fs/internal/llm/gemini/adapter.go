package gemini

import (
	"context"
	"fmt"
	"iter"
	"log/slog"
	"sort"
	"strings"

	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	geminitools "github.com/tinywideclouds.com/thinkspace/internal/session/tools/gemini"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// ModelOverride allows per-model overrides inside gemini.yaml (e.g., capping thinking levels
// or overriding temperature on a specific Gemini model variant).
type ModelOverride struct {
	DefaultTemperature *float32          `yaml:"default_temperature,omitempty"`
	IncludeThoughts    *bool             `yaml:"include_thoughts,omitempty"`
	ThinkingLevels     map[string]string `yaml:"thinking_levels,omitempty"`
}

// Config holds the YAML-loaded provider settings from gemini.yaml, keeping SDK-specific
// ThinkingLevel wire strings and defaults decoupled from Go domain code.
type Config struct {
	Version            int                      `yaml:"version"`
	Type               string                   `yaml:"type"`
	Driver             string                   `yaml:"driver"`
	Name               string                   `yaml:"name"`
	DefaultTemperature *float32                 `yaml:"default_temperature,omitempty"`
	IncludeThoughts    bool                     `yaml:"include_thoughts,omitempty"`
	ThinkingLevels     map[string]string        `yaml:"thinking_levels"`
	ModelOverrides     map[string]ModelOverride `yaml:"model_overrides,omitempty"`
}

// ResolveThinkingLevel translates a semantic thinking key (e.g., "low", "medium", "high", "max")
// into the provider wire value defined in gemini.yaml for modelName.
func (c Config) ResolveThinkingLevel(modelName string, semanticThinking string) string {
	key := strings.ToLower(strings.TrimSpace(semanticThinking))
	if key == "" {
		return ""
	}
	trimmedModel := strings.TrimSpace(modelName)
	if trimmedModel != "" && c.ModelOverrides != nil {
		if ov, ok := c.ModelOverrides[trimmedModel]; ok && ov.ThinkingLevels != nil {
			if wire, hasWire := ov.ThinkingLevels[key]; hasWire {
				return strings.TrimSpace(wire)
			}
		}
	}
	if c.ThinkingLevels != nil {
		if wire, ok := c.ThinkingLevels[key]; ok {
			return strings.TrimSpace(wire)
		}
	}
	return ""
}

// EffectiveTemperature resolves the temperature for modelName, falling back to 0.2 when unset.
func (c Config) EffectiveTemperature(modelName string) float32 {
	trimmedModel := strings.TrimSpace(modelName)
	if trimmedModel != "" && c.ModelOverrides != nil {
		if ov, ok := c.ModelOverrides[trimmedModel]; ok && ov.DefaultTemperature != nil {
			return *ov.DefaultTemperature
		}
	}
	if c.DefaultTemperature != nil {
		return *c.DefaultTemperature
	}
	return 0.2
}

// EffectiveIncludeThoughts resolves whether thought parts should be requested for modelName.
func (c Config) EffectiveIncludeThoughts(modelName string) bool {
	trimmedModel := strings.TrimSpace(modelName)
	if trimmedModel != "" && c.ModelOverrides != nil {
		if ov, ok := c.ModelOverrides[trimmedModel]; ok && ov.IncludeThoughts != nil {
			return *ov.IncludeThoughts
		}
	}
	return c.IncludeThoughts
}

type Adapter struct {
	client         *genai.Client
	providerConfig Config
}

func NewAdapter(client *genai.Client) *Adapter {
	return &Adapter{client: client}
}

func NewAdapterWithConfig(client *genai.Client, providerConfig Config) *Adapter {
	return &Adapter{
		client:         client,
		providerConfig: providerConfig,
	}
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

func (a *Adapter) GenerateContentStream(
	ctx context.Context,
	model thinkstate.ModelSpec,
	bundle cognition.ThinkBundle,
	registry *tools.Registry,
	config thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	if a == nil || a.client == nil {
		return func(yield func(llm.StreamChunk, error) bool) {
			yield(llm.StreamChunk{}, fmt.Errorf("gemini client is not initialized"))
		}
	}

	modelName := strings.TrimSpace(model.Name)
	genaiConfig := a.CompileGenerateContentConfig(model, bundle, registry, config)
	history := a.compileHistory(bundle)
	rawStream := a.client.Models.GenerateContentStream(ctx, modelName, history, genaiConfig)

	return func(yield func(llm.StreamChunk, error) bool) {
		chunkIndex := 0
		for chunk, err := range rawStream {
			if err != nil {
				slog.ErrorContext(ctx, "gemini stream read error", "model", modelName, "error", err)
				yield(llm.StreamChunk{}, err)
				return
			}
			chunkIndex++

			parsedChunk := llm.StreamChunk{}
			if len(chunk.Candidates) > 0 {
				candidate := chunk.Candidates[0]
				if candidate.FinishReason != "" && candidate.FinishReason != genai.FinishReasonStop {
					slog.WarnContext(ctx, "gemini non-standard finish reason",
						"model", modelName,
						"finish_reason", candidate.FinishReason,
					)
				}

				if candidate.Content != nil {
					for _, part := range candidate.Content.Parts {
						if part.Thought {
							continue
						}
						if part.Text != "" {
							parsedChunk.Text += part.Text
						}
						if part.FunctionCall != nil {
							argKeys := make([]string, 0, len(part.FunctionCall.Args))
							for k := range part.FunctionCall.Args {
								argKeys = append(argKeys, k)
							}
							sort.Strings(argKeys)
							slog.InfoContext(ctx, "gemini stream yielded function call",
								"model", modelName,
								"tool_name", part.FunctionCall.Name,
								"args", argKeys,
							)
							parsedChunk.ToolCalls = append(parsedChunk.ToolCalls, llm.ToolCall{
								Name: part.FunctionCall.Name,
								Args: part.FunctionCall.Args,
							})
						}
					}
				}
			}

			if chunk.UsageMetadata != nil {
				parsedChunk.Usage = &llm.UsageMetadata{
					PromptTokens:    int(chunk.UsageMetadata.PromptTokenCount),
					CandidateTokens: int(chunk.UsageMetadata.CandidatesTokenCount),
					TotalTokens:     int(chunk.UsageMetadata.TotalTokenCount),
				}
			}

			if !yield(parsedChunk, nil) {
				return
			}
		}

		if chunkIndex == 0 {
			slog.WarnContext(ctx, "gemini stream returned 0 chunks from API", "model", modelName)
		}
	}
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
