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
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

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

func parseResponseChunk(ctx context.Context, modelName string, chunk *genai.GenerateContentResponse) llm.StreamChunk {
	parsed := llm.StreamChunk{}
	if chunk == nil {
		return parsed
	}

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
				if part == nil {
					continue
				}
				if part.Thought {
					if part.Text != "" {
						parsed.Thought += part.Text
					}
					continue
				}
				if part.Text != "" {
					parsed.Text += part.Text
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
					parsed.ToolCalls = append(parsed.ToolCalls, llm.ToolCall{
						Name: part.FunctionCall.Name,
						Args: part.FunctionCall.Args,
					})
				}
			}
		}
	}

	if chunk.UsageMetadata != nil {
		parsed.Usage = &llm.UsageMetadata{
			PromptTokens:    int(chunk.UsageMetadata.PromptTokenCount),
			CandidateTokens: int(chunk.UsageMetadata.CandidatesTokenCount),
			TotalTokens:     int(chunk.UsageMetadata.TotalTokenCount),
		}
	}

	return parsed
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

				parsedChunk := parseResponseChunk(ctx, modelName, chunk)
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
