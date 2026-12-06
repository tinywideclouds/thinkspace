package gemini_test

import (
	"context"
	"errors"
	"iter"
	"net/http"
	"strings"
	"testing"
	"time"

	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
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

	carbonMax := adapter.CompileGenerateContentConfig(
		thinkstate.ModelSpec{Family: "gemini", Name: "gemini-4-carbon", Thinking: "max"},
		bundle,
		tools.NewRegistry(),
		thinkstate.Config{},
	)
	if carbonMax.ThinkingConfig == nil || carbonMax.ThinkingConfig.ThinkingLevel != genai.ThinkingLevel("XHIGH") {
		t.Fatalf("expected ThinkingLevel 'XHIGH' for gemini-4-carbon (max), got %+v", carbonMax.ThinkingConfig)
	}

	flashMax := adapter.CompileGenerateContentConfig(
		thinkstate.ModelSpec{Family: "gemini", Name: "gemini-3.8-flash", Thinking: "max"},
		bundle,
		tools.NewRegistry(),
		thinkstate.Config{},
	)
	if flashMax.ThinkingConfig == nil || flashMax.ThinkingConfig.ThinkingLevel != genai.ThinkingLevel("HIGH") {
		t.Fatalf("expected model_overrides to cap gemini-3.8-flash (max) to 'HIGH', got %+v", flashMax.ThinkingConfig)
	}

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

func TestAdapter_URLContextUsesGenericEffectiveRetrievalURLAndExtractsGrounding(t *testing.T) {
	ctx := context.Background()

	canonicalURL := "https://docs.example.com/articles/raft"
	retrievalURL := "https://api.example.com/v1/clean-html/raft"

	var capturedCfg *genai.GenerateContentConfig
	var capturedHistory []*genai.Content
	adapter := gemini.NewAdapterWithStreamFunc(
		gemini.Config{},
		func(_ context.Context, _ string, history []*genai.Content, cfg *genai.GenerateContentConfig) iter.Seq2[*genai.GenerateContentResponse, error] {
			capturedCfg = cfg
			capturedHistory = history
			return func(yield func(*genai.GenerateContentResponse, error) bool) {
				yield(&genai.GenerateContentResponse{
					Candidates: []*genai.Candidate{{
						Content: &genai.Content{
							Parts: []*genai.Part{
								{Text: "Raft elects a single leader per term."},
							},
						},
						URLContextMetadata: &genai.URLContextMetadata{
							URLMetadata: []*genai.URLMetadata{{
								RetrievedURL:       retrievalURL,
								URLRetrievalStatus: genai.URLRetrievalStatusSuccess,
							}},
						},
						GroundingMetadata: &genai.GroundingMetadata{
							GroundingChunks: []*genai.GroundingChunk{{
								Web: &genai.GroundingChunkWeb{
									URI:   retrievalURL,
									Title: "Raft Consensus",
								},
							}},
							GroundingSupports: []*genai.GroundingSupport{{
								Segment: &genai.Segment{
									StartIndex: 0,
									EndIndex:   37,
									Text:       "Raft elects a single leader per term.",
								},
								GroundingChunkIndices: []int32{0},
							}},
						},
					}},
				}, nil)
			}
		},
		nil,
	)

	bundle := cognition.ThinkBundle{
		ContextSources: []cognition.ContextSource{{
			Kind:         "web",
			Title:        "Raft Consensus",
			URL:          canonicalURL,
			RetrievalURL: retrievalURL,
		}},
		Trajectory: cognition.Trajectory{
			Catalyst: cognition.TrajectoryEvent{
				Role:    "user",
				Content: "How does leader election work?",
			},
		},
	}

	var gotSources []llm.URLSourceStatus
	var gotCitations []llm.CitationSpan
	for chunk, err := range adapter.GenerateContentStream(ctx, thinkstate.ModelSpec{Name: "gemini-4-neon"}, bundle, tools.NewRegistry(), thinkstate.Config{}) {
		if err != nil {
			t.Fatalf("unexpected stream error: %v", err)
		}
		gotSources = append(gotSources, chunk.URLSources...)
		gotCitations = append(gotCitations, chunk.Citations...)
	}

	if capturedCfg == nil || len(capturedCfg.Tools) != 1 || capturedCfg.Tools[0].URLContext == nil {
		t.Fatalf("expected URLContext tool to be enabled on tool-free grounded request, got %+v", capturedCfg)
	}
	if len(capturedHistory) != 1 || !strings.Contains(capturedHistory[0].Parts[0].Text, retrievalURL) || strings.Contains(capturedHistory[0].Parts[0].Text, canonicalURL) {
		t.Fatalf("expected generic RetrievalURL %q injected into catalyst part, got %+v", retrievalURL, capturedHistory)
	}
	if len(gotSources) != 1 || gotSources[0].URL != retrievalURL || gotSources[0].Status != string(genai.URLRetrievalStatusSuccess) {
		t.Errorf("unexpected extracted URLSources: %+v", gotSources)
	}
	if len(gotCitations) != 1 || gotCitations[0].EndIndex != 37 || gotCitations[0].URL != retrievalURL {
		t.Errorf("unexpected extracted Citations: %+v", gotCitations)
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
