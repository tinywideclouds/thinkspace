package gemini

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"sort"
	"strings"
	"time"

	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	geminitools "github.com/tinywideclouds.com/thinkspace/internal/session/tools/gemini"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

const (
	DefaultResponseHeaderTimeout = 45 * time.Second
	DefaultMaxRetries            = 2
	DefaultInitialBackoff        = 800 * time.Millisecond
)

// ModelOverride allows per-model overrides inside gemini.yaml (e.g., capping thinking levels
// or overriding temperature on a specific Gemini model variant).
type ModelOverride struct {
	DefaultTemperature *float32          `yaml:"default_temperature,omitempty"`
	IncludeThoughts    *bool             `yaml:"include_thoughts,omitempty"`
	ThinkingLevels     map[string]string `yaml:"thinking_levels,omitempty"`
}

// Config holds the YAML-loaded provider settings from gemini.yaml, keeping SDK-specific
// ThinkingLevel wire strings, retry policy, and transport defaults decoupled from Go domain code.
type Config struct {
	Version                      int                      `yaml:"version"`
	Type                         string                   `yaml:"type"`
	Driver                       string                   `yaml:"driver"`
	Name                         string                   `yaml:"name"`
	DefaultTemperature           *float32                 `yaml:"default_temperature,omitempty"`
	IncludeThoughts              bool                     `yaml:"include_thoughts,omitempty"`
	ResponseHeaderTimeoutSeconds int                      `yaml:"response_header_timeout_seconds,omitempty"`
	MaxRetries                   *int                     `yaml:"max_retries,omitempty"`
	InitialBackoffMs             int                      `yaml:"initial_backoff_ms,omitempty"`
	ThinkingLevels               map[string]string        `yaml:"thinking_levels"`
	ModelOverrides               map[string]ModelOverride `yaml:"model_overrides,omitempty"`
}

// EffectiveResponseHeaderTimeout returns the configured header timeout, defaulting to 45s.
func (c Config) EffectiveResponseHeaderTimeout() time.Duration {
	if c.ResponseHeaderTimeoutSeconds > 0 {
		return time.Duration(c.ResponseHeaderTimeoutSeconds) * time.Second
	}
	return DefaultResponseHeaderTimeout
}

// EffectiveMaxRetries returns the configured pre-chunk transient retry count, defaulting to 2.
func (c Config) EffectiveMaxRetries() int {
	if c.MaxRetries != nil {
		if *c.MaxRetries < 0 {
			return 0
		}
		return *c.MaxRetries
	}
	return DefaultMaxRetries
}

// EffectiveInitialBackoff returns the base retry delay before exponential doubling, defaulting to 800ms.
func (c Config) EffectiveInitialBackoff() time.Duration {
	if c.InitialBackoffMs > 0 {
		return time.Duration(c.InitialBackoffMs) * time.Millisecond
	}
	return DefaultInitialBackoff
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

// IsTransientStreamError reports whether err is a retryable upstream capacity, rate-limit,
// or connection/header stall error (and NOT a caller-initiated context cancellation).
func IsTransientStreamError(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}

	var apiErr genai.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.Code {
		case http.StatusTooManyRequests,
			http.StatusInternalServerError,
			http.StatusBadGateway,
			http.StatusServiceUnavailable,
			http.StatusGatewayTimeout:
			return true
		}
	}

	lower := strings.ToLower(err.Error())
	for _, needle := range []string{
		"error 503",
		"error 429",
		"error 502",
		"error 504",
		"status: unavailable",
		"resource_exhausted",
		"high demand",
		"awaiting response headers",
		"connection reset by peer",
		"unexpected eof",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

// NewHTTPClient builds an *http.Client with a bounded ResponseHeaderTimeout so stalled
// upstream connections fail fast, while keeping overall Client.Timeout at 0 for long SSE streams.
func NewHTTPClient(responseHeaderTimeout time.Duration) *http.Client {
	if responseHeaderTimeout <= 0 {
		responseHeaderTimeout = DefaultResponseHeaderTimeout
	}
	var transport *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		transport = base.Clone()
	} else {
		transport = &http.Transport{}
	}
	transport.ResponseHeaderTimeout = responseHeaderTimeout
	return &http.Client{
		Transport: transport,
	}
}

type rawStreamProducer func(
	ctx context.Context,
	modelName string,
	history []*genai.Content,
	cfg *genai.GenerateContentConfig,
) iter.Seq2[*genai.GenerateContentResponse, error]

type Adapter struct {
	client         *genai.Client
	providerConfig Config
	streamFn       rawStreamProducer
	sleepFn        func(ctx context.Context, d time.Duration) error
}

func defaultSleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func NewAdapter(client *genai.Client) *Adapter {
	return NewAdapterWithConfig(client, Config{})
}

func NewAdapterWithConfig(client *genai.Client, providerConfig Config) *Adapter {
	return &Adapter{
		client:         client,
		providerConfig: providerConfig,
		sleepFn:        defaultSleepWithContext,
	}
}

// NewAdapterWithStreamFunc constructs an Adapter with an injected raw stream producer and sleep hook for unit testing.
func NewAdapterWithStreamFunc(
	providerConfig Config,
	streamFn rawStreamProducer,
	sleepFn func(ctx context.Context, d time.Duration) error,
) *Adapter {
	if sleepFn == nil {
		sleepFn = defaultSleepWithContext
	}
	return &Adapter{
		providerConfig: providerConfig,
		streamFn:       streamFn,
		sleepFn:        sleepFn,
	}
}

// NewFromConfig initializes the underlying Google GenAI SDK client with provider-managed
// HTTP transport timeouts and returns a ready-to-use Adapter.
func NewFromConfig(ctx context.Context, providerConfig Config) (*Adapter, error) {
	httpClient := NewHTTPClient(providerConfig.EffectiveResponseHeaderTimeout())
	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		HTTPClient: httpClient,
	})
	if err != nil {
		return nil, fmt.Errorf("initializing GenAI client: %w", err)
	}
	return NewAdapterWithConfig(client, providerConfig), nil
}

func declaredToolNames(genaiTools []*genai.Tool) []string {
	var names []string
	for _, t := range genaiTools {
		if t == nil {
			continue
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

func (a *Adapter) openRawStream(
	ctx context.Context,
	modelName string,
	history []*genai.Content,
	genaiConfig *genai.GenerateContentConfig,
) iter.Seq2[*genai.GenerateContentResponse, error] {
	if a.streamFn != nil {
		return a.streamFn(ctx, modelName, history, genaiConfig)
	}
	return a.client.Models.GenerateContentStream(ctx, modelName, history, genaiConfig)
}

func (a *Adapter) GenerateContentStream(
	ctx context.Context,
	model thinkstate.ModelSpec,
	bundle cognition.ThinkBundle,
	registry *tools.Registry,
	config thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	if a == nil || (a.client == nil && a.streamFn == nil) {
		return func(yield func(llm.StreamChunk, error) bool) {
			yield(llm.StreamChunk{}, fmt.Errorf("gemini client is not initialized"))
		}
	}

	modelName := strings.TrimSpace(model.Name)
	genaiConfig := a.CompileGenerateContentConfig(model, bundle, registry, config)
	history := a.compileHistory(bundle)
	toolNames := declaredToolNames(genaiConfig.Tools)
	maxRetries := a.providerConfig.EffectiveMaxRetries()
	baseBackoff := a.providerConfig.EffectiveInitialBackoff()

	return func(yield func(llm.StreamChunk, error) bool) {
		for attempt := 0; attempt <= maxRetries; attempt++ {
			startTime := time.Now()
			slog.InfoContext(ctx, "gemini stream request started",
				"model", modelName,
				"thinking", model.Thinking,
				"attempt", attempt+1,
				"max_attempts", maxRetries+1,
				"tools", toolNames,
				"history_messages", len(history),
			)

			rawStream := a.openRawStream(ctx, modelName, history, genaiConfig)
			chunkIndex := 0
			var streamErr error

			for chunk, err := range rawStream {
				if err != nil {
					streamErr = err
					break
				}
				chunkIndex++
				if chunkIndex == 1 {
					slog.InfoContext(ctx, "gemini stream first chunk received",
						"model", modelName,
						"attempt", attempt+1,
						"ttfb_ms", time.Since(startTime).Milliseconds(),
					)
				}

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

			if streamErr == nil {
				if chunkIndex == 0 {
					slog.WarnContext(ctx, "gemini stream returned 0 chunks from API",
						"model", modelName,
						"duration_ms", time.Since(startTime).Milliseconds(),
					)
				}
				return
			}

			// Retry ONLY when zero chunks were emitted and the error is transient (503/429/header stall)
			if chunkIndex == 0 && attempt < maxRetries && IsTransientStreamError(ctx, streamErr) {
				backoff := baseBackoff * time.Duration(1<<attempt)
				jitter := time.Duration(rand.Int64N(int64(baseBackoff)/4 + 1))
				wait := backoff + jitter
				slog.WarnContext(ctx, "gemini transient error before first chunk; backing off and retrying",
					"model", modelName,
					"attempt", attempt+1,
					"next_backoff_ms", wait.Milliseconds(),
					"error", streamErr,
				)
				sleepFn := a.sleepFn
				if sleepFn == nil {
					sleepFn = defaultSleepWithContext
				}
				if sleepErr := sleepFn(ctx, wait); sleepErr != nil {
					yield(llm.StreamChunk{}, sleepErr)
					return
				}
				continue
			}

			slog.ErrorContext(ctx, "gemini stream read error",
				"model", modelName,
				"attempt", attempt+1,
				"duration_ms", time.Since(startTime).Milliseconds(),
				"chunks_received", chunkIndex,
				"error", streamErr,
			)
			yield(llm.StreamChunk{}, streamErr)
			return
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
