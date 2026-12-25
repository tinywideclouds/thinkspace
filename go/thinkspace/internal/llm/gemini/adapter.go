package gemini

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func isTransientHTTPCode(code int) bool {
	switch code {
	case http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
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
		return isTransientHTTPCode(apiErr.Code)
	}
	var apiErrPtr *genai.APIError
	if errors.As(err, &apiErrPtr) && apiErrPtr != nil {
		return isTransientHTTPCode(apiErrPtr.Code)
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

func extractCandidateGrounding(ctx context.Context, modelName string, candidate *genai.Candidate) ([]llm.URLSourceStatus, []llm.CitationSpan) {
	if candidate == nil {
		return nil, nil
	}

	var sources []llm.URLSourceStatus
	sourceIdxByURL := make(map[string]int)
	upsertSource := func(rawURL, title, status string) {
		u := strings.TrimSpace(rawURL)
		if u == "" {
			return
		}
		if idx, exists := sourceIdxByURL[u]; exists {
			if sources[idx].Title == "" && strings.TrimSpace(title) != "" {
				sources[idx].Title = strings.TrimSpace(title)
			}
			if sources[idx].Status == "" && strings.TrimSpace(status) != "" {
				sources[idx].Status = strings.TrimSpace(status)
			}
			return
		}
		sourceIdxByURL[u] = len(sources)
		sources = append(sources, llm.URLSourceStatus{
			URL:    u,
			Title:  strings.TrimSpace(title),
			Status: strings.TrimSpace(status),
		})
	}

	if candidate.URLContextMetadata != nil {
		for _, meta := range candidate.URLContextMetadata.URLMetadata {
			if meta == nil {
				continue
			}
			slog.InfoContext(ctx, "gemini url_context retrieval status",
				"model", modelName,
				"retrieved_url", meta.RetrievedURL,
				"status", meta.URLRetrievalStatus,
			)
			upsertSource(meta.RetrievedURL, "", string(meta.URLRetrievalStatus))
		}
	}

	var citations []llm.CitationSpan
	if gm := candidate.GroundingMetadata; gm != nil {
		type chunkRef struct {
			url   string
			title string
		}
		chunks := make([]chunkRef, len(gm.GroundingChunks))
		for i, ch := range gm.GroundingChunks {
			if ch != nil && ch.Web != nil {
				chunks[i] = chunkRef{
					url:   strings.TrimSpace(ch.Web.URI),
					title: strings.TrimSpace(ch.Web.Title),
				}
				upsertSource(ch.Web.URI, ch.Web.Title, "")
			}
		}

		for _, sup := range gm.GroundingSupports {
			if sup == nil || sup.Segment == nil {
				continue
			}
			start := int(sup.Segment.StartIndex)
			end := int(sup.Segment.EndIndex)
			if end <= 0 || end < start {
				continue
			}
			for _, rawIdx := range sup.GroundingChunkIndices {
				idx := int(rawIdx)
				if idx < 0 || idx >= len(chunks) || chunks[idx].url == "" {
					continue
				}
				citations = append(citations, llm.CitationSpan{
					StartIndex: start,
					EndIndex:   end,
					URL:        chunks[idx].url,
					Title:      chunks[idx].title,
				})
			}
		}
	}

	if cm := candidate.CitationMetadata; cm != nil {
		for _, cit := range cm.Citations {
			if cit == nil || strings.TrimSpace(cit.URI) == "" {
				continue
			}
			end := int(cit.EndIndex)
			start := int(cit.StartIndex)
			if end <= 0 || end < start {
				continue
			}
			upsertSource(cit.URI, cit.Title, "")
			citations = append(citations, llm.CitationSpan{
				StartIndex: start,
				EndIndex:   end,
				URL:        strings.TrimSpace(cit.URI),
				Title:      strings.TrimSpace(cit.Title),
			})
		}
	}

	return sources, citations
}

func parseResponseChunk(ctx context.Context, modelName string, chunk *genai.GenerateContentResponse) (llm.StreamChunk, genai.FinishReason) {
	parsed := llm.StreamChunk{}
	var finishReason genai.FinishReason
	if chunk == nil {
		return parsed, finishReason
	}

	if len(chunk.Candidates) > 0 {
		candidate := chunk.Candidates[0]
		finishReason = candidate.FinishReason
		if finishReason != "" && finishReason != genai.FinishReasonStop {
			slog.WarnContext(ctx, "gemini non-standard finish reason",
				"model", modelName,
				"finish_reason", finishReason,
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
						"call_id", part.FunctionCall.ID,
						"has_thought_signature", len(part.ThoughtSignature) > 0,
						"args", argKeys,
					)
					var argsCopy map[string]any
					if part.FunctionCall.Args != nil {
						argsCopy = maps.Clone(part.FunctionCall.Args)
					}
					parsed.ToolCalls = append(parsed.ToolCalls, llm.ToolCall{
						ID:               part.FunctionCall.ID,
						Name:             part.FunctionCall.Name,
						Args:             argsCopy,
						ThoughtSignature: slices.Clone(part.ThoughtSignature),
					})
				}
			}
		}

		parsed.URLSources, parsed.Citations = extractCandidateGrounding(ctx, modelName, candidate)
	}

	if chunk.UsageMetadata != nil {
		parsed.Usage = &llm.UsageMetadata{
			PromptTokens:    int(chunk.UsageMetadata.PromptTokenCount),
			CachedTokens:    int(chunk.UsageMetadata.CachedContentTokenCount),
			ThoughtsTokens:  int(chunk.UsageMetadata.ThoughtsTokenCount),
			CandidateTokens: int(chunk.UsageMetadata.CandidatesTokenCount),
			TotalTokens:     int(chunk.UsageMetadata.TotalTokenCount),
		}
	}

	return parsed, finishReason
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
	if modelName == "" {
		return func(yield func(llm.StreamChunk, error) bool) {
			yield(llm.StreamChunk{}, fmt.Errorf("gemini model name cannot be empty (unresolved intention %q)", model.Intention))
		}
	}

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
			emittedOutput := false
			var lastFinishReason genai.FinishReason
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

				parsedChunk, finishReason := parseResponseChunk(ctx, modelName, chunk)
				if finishReason != "" {
					lastFinishReason = finishReason
				}
				if parsedChunk.Text != "" || len(parsedChunk.ToolCalls) > 0 {
					emittedOutput = true
				}
				if !yield(parsedChunk, nil) {
					return
				}
			}

			if streamErr == nil && !emittedOutput && lastFinishReason == genai.FinishReasonMalformedFunctionCall {
				streamErr = fmt.Errorf("gemini model %s terminated with MALFORMED_FUNCTION_CALL", modelName)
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

			if chunkIndex == 0 && attempt < maxRetries && IsTransientStreamError(ctx, streamErr) {
				shift := min(attempt, 6)
				backoff := baseBackoff * time.Duration(1<<shift)
				jitter := time.Duration(rand.Int64N(max(int64(baseBackoff)/4, 1) + 1))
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
