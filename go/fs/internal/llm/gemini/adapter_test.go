package gemini_test

import (
	"context"
	"errors"
	"iter"
	"net/http"
	"testing"
	"time"

	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/llm/gemini"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func TestAdapter_CompileGenerateContentConfig_FromGeminiYAML(t *testing.T) {
	registry, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	var provCfg gemini.Config
	if err := registry.DecodeProviderConfig("gemini", &provCfg); err != nil {
		t.Fatalf("DecodeProviderConfig(gemini) failed: %v", err)
	}

	adapter := gemini.NewAdapterWithConfig(nil, provCfg)
	bundle := cognition.ThinkBundle{
		Rules: cognition.SystemRules{Persona: "Architect rules"},
	}

	// 1. Gemini 4 Neon with "low" thinking -> maps to "LOW" and enables IncludeThoughts from gemini.yaml
	neonLow := adapter.CompileGenerateContentConfig(
		thinkstate.ModelSpec{Family: "gemini", Name: "gemini-4-neon", Thinking: "low"},
		bundle,
		tools.NewRegistry(),
		thinkstate.Config{},
	)
	if neonLow.ThinkingConfig == nil || neonLow.ThinkingConfig.ThinkingLevel != genai.ThinkingLevel("LOW") || !neonLow.ThinkingConfig.IncludeThoughts {
		t.Fatalf("expected ThinkingLevel 'LOW' with IncludeThoughts=true for gemini-4-neon (low), got %+v", neonLow.ThinkingConfig)
	}
	if neonLow.Temperature == nil || *neonLow.Temperature != float32(0.2) {
		t.Errorf("expected default temperature 0.2, got %v", neonLow.Temperature)
	}

	// 2. Gemini 4 Carbon with "max" thinking -> maps to "XHIGH"
	carbonMax := adapter.CompileGenerateContentConfig(
		thinkstate.ModelSpec{Family: "gemini", Name: "gemini-4-carbon", Thinking: "max"},
		bundle,
		tools.NewRegistry(),
		thinkstate.Config{},
	)
	if carbonMax.ThinkingConfig == nil || carbonMax.ThinkingConfig.ThinkingLevel != genai.ThinkingLevel("XHIGH") {
		t.Fatalf("expected ThinkingLevel 'XHIGH' for gemini-4-carbon (max), got %+v", carbonMax.ThinkingConfig)
	}

	// 3. Per-model override in gemini.yaml: gemini-3.8-flash caps "max" to "HIGH"
	flashMax := adapter.CompileGenerateContentConfig(
		thinkstate.ModelSpec{Family: "gemini", Name: "gemini-3.8-flash", Thinking: "max"},
		bundle,
		tools.NewRegistry(),
		thinkstate.Config{},
	)
	if flashMax.ThinkingConfig == nil || flashMax.ThinkingConfig.ThinkingLevel != genai.ThinkingLevel("HIGH") {
		t.Fatalf("expected model_overrides to cap gemini-3.8-flash (max) to 'HIGH', got %+v", flashMax.ThinkingConfig)
	}

	// 4. Empty thinking leaves ThinkingConfig nil so non-thinking / default behavior is preserved
	unspecified := adapter.CompileGenerateContentConfig(
		thinkstate.ModelSpec{Family: "gemini", Name: "gemini-4-hydrogen"},
		bundle,
		tools.NewRegistry(),
		thinkstate.Config{},
	)
	if unspecified.ThinkingConfig != nil {
		t.Errorf("expected nil ThinkingConfig when Thinking is empty, got %+v", unspecified.ThinkingConfig)
	}
}

func TestAdapter_SeparatesThoughtPartsFromTextParts(t *testing.T) {
	ctx := context.Background()
	adapter := gemini.NewAdapterWithStreamFunc(
		gemini.Config{IncludeThoughts: true},
		func(_ context.Context, _ string, _ []*genai.Content, _ *genai.GenerateContentConfig) iter.Seq2[*genai.GenerateContentResponse, error] {
			return func(yield func(*genai.GenerateContentResponse, error) bool) {
				if !yield(&genai.GenerateContentResponse{
					Candidates: []*genai.Candidate{{
						Content: &genai.Content{
							Parts: []*genai.Part{
								{Text: "**Evaluating context**\nChecking mapbook layers.", Thought: true},
							},
						},
					}},
				}, nil) {
					return
				}
				yield(&genai.GenerateContentResponse{
					Candidates: []*genai.Candidate{{
						Content: &genai.Content{
							Parts: []*genai.Part{
								{Text: "Final answer text.", Thought: false},
							},
						},
					}},
				}, nil)
			}
		},
		nil,
	)

	var thoughts, texts []string
	for chunk, err := range adapter.GenerateContentStream(ctx, thinkstate.ModelSpec{Name: "gemini-4-carbon", Thinking: "high"}, cognition.ThinkBundle{}, nil, thinkstate.Config{}) {
		if err != nil {
			t.Fatalf("unexpected stream error: %v", err)
		}
		if chunk.Thought != "" {
			thoughts = append(thoughts, chunk.Thought)
		}
		if chunk.Text != "" {
			texts = append(texts, chunk.Text)
		}
	}

	if len(thoughts) != 1 || thoughts[0] != "**Evaluating context**\nChecking mapbook layers." {
		t.Errorf("expected isolated thought chunk, got %v", thoughts)
	}
	if len(texts) != 1 || texts[0] != "Final answer text." {
		t.Errorf("expected isolated text chunk without thought leakage, got %v", texts)
	}
}

func TestNewHTTPClient_SetsResponseHeaderTimeoutWithoutOverallStreamTimeout(t *testing.T) {
	defaultCfg := gemini.Config{}
	if got := defaultCfg.EffectiveResponseHeaderTimeout(); got != gemini.DefaultResponseHeaderTimeout {
		t.Fatalf("expected default timeout %v, got %v", gemini.DefaultResponseHeaderTimeout, got)
	}

	customCfg := gemini.Config{ResponseHeaderTimeoutSeconds: 30}
	httpClient := gemini.NewHTTPClient(customCfg.EffectiveResponseHeaderTimeout())
	if httpClient.Timeout != 0 {
		t.Errorf("expected http.Client.Timeout to remain 0 for long SSE streams, got %v", httpClient.Timeout)
	}
	tr, ok := httpClient.Transport.(*http.Transport)
	if !ok || tr.ResponseHeaderTimeout != 30*time.Second {
		t.Fatalf("expected Transport.ResponseHeaderTimeout 30s, got %+v", httpClient.Transport)
	}
}

func TestAdapter_PreChunk503RetriesAndNeverRetriesAfterFirstChunk(t *testing.T) {
	ctx := context.Background()
	retries := 2
	cfg := gemini.Config{
		MaxRetries:       &retries,
		InitialBackoffMs: 5,
	}

	// 1. Two 503 failures before chunk 1 -> succeeds on attempt 3
	attempts := 0
	var sleeps []time.Duration
	adapter := gemini.NewAdapterWithStreamFunc(
		cfg,
		func(_ context.Context, _ string, _ []*genai.Content, _ *genai.GenerateContentConfig) iter.Seq2[*genai.GenerateContentResponse, error] {
			attempts++
			currentAttempt := attempts
			return func(yield func(*genai.GenerateContentResponse, error) bool) {
				if currentAttempt <= 2 {
					yield(nil, errors.New("Error 503, Message: This model is currently experiencing high demand., Status: UNAVAILABLE"))
					return
				}
				yield(&genai.GenerateContentResponse{
					Candidates: []*genai.Candidate{{
						Content: &genai.Content{Parts: []*genai.Part{{Text: "Recovered Song of Release"}}},
					}},
				}, nil)
			}
		},
		func(_ context.Context, d time.Duration) error {
			sleeps = append(sleeps, d)
			return nil
		},
	)

	var text string
	for chunk, err := range adapter.GenerateContentStream(ctx, thinkstate.ModelSpec{Name: "gemini-4-neon"}, cognition.ThinkBundle{}, nil, thinkstate.Config{}) {
		if err != nil {
			t.Fatalf("expected pre-chunk 503s to recover, got error: %v", err)
		}
		text += chunk.Text
	}
	if attempts != 3 || len(sleeps) != 2 || text != "Recovered Song of Release" {
		t.Fatalf("expected 3 attempts, 2 sleeps, and recovered text, got attempts=%d sleeps=%d text=%q", attempts, len(sleeps), text)
	}

	// 2. Mid-stream 503 AFTER chunk 1 was yielded must NOT retry (prevents duplicate text)
	midStreamCalls := 0
	midAdapter := gemini.NewAdapterWithStreamFunc(
		cfg,
		func(_ context.Context, _ string, _ []*genai.Content, _ *genai.GenerateContentConfig) iter.Seq2[*genai.GenerateContentResponse, error] {
			midStreamCalls++
			return func(yield func(*genai.GenerateContentResponse, error) bool) {
				if !yield(&genai.GenerateContentResponse{
					Candidates: []*genai.Candidate{{
						Content: &genai.Content{Parts: []*genai.Part{{Text: "Partial "}}},
					}},
				}, nil) {
					return
				}
				yield(nil, errors.New("Error 503, Status: UNAVAILABLE"))
			}
		},
		func(_ context.Context, _ time.Duration) error { return nil },
	)

	var gotMidErr error
	for _, err := range midAdapter.GenerateContentStream(ctx, thinkstate.ModelSpec{Name: "gemini-4-neon"}, cognition.ThinkBundle{}, nil, thinkstate.Config{}) {
		if err != nil {
			gotMidErr = err
		}
	}
	if gotMidErr == nil || midStreamCalls != 1 {
		t.Fatalf("expected mid-stream error not to retry (calls=1), got calls=%d err=%v", midStreamCalls, gotMidErr)
	}
}
