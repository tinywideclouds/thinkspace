package gemini_test

import (
	"bytes"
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

func TestAdapter_CompileGenerateContentConfig_FromGeminiYAMLAndModelsCatalog(t *testing.T) {
	registry, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	var provCfg gemini.Config
	if err := registry.DecodeProviderConfig("gemini", &provCfg); err != nil {
		t.Fatalf("DecodeProviderConfig(gemini) failed: %v", err)
	}

	customTemp := float32(0.75)
	falseVal := false
	if provCfg.Models == nil {
		provCfg.Models = make(map[string]gemini.ModelDefinition)
	}
	provCfg.Models["creative"] = gemini.ModelDefinition{
		WireName:           "gemini-custom-creative",
		Description:        "Custom creative test model",
		DefaultTemperature: &customTemp,
		IncludeThoughts:    &falseVal,
		ThinkingLevels:     map[string]string{"high": "MEDIUM"},
	}

	adapter := gemini.NewAdapterWithConfig(nil, provCfg)
	bundle := cognition.ThinkBundle{
		Rules: cognition.SystemRules{
			Persona:               "Architect rules",
			FormattingConstraints: "Strict JSON",
		},
		Mapbook: cognition.Mapbook{
			Maps: map[string]string{"Structural": "src/main.go"},
		},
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
	sysText := neonLow.SystemInstruction.Parts[0].Text
	if !strings.Contains(sysText, "Architect rules") || !strings.Contains(sysText, "Strict JSON") || !strings.Contains(sysText, "src/main.go") {
		t.Errorf("expected SystemInstruction to include persona, constraints, and mapbook, got:\n%s", sysText)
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

	heliumMax := adapter.CompileGenerateContentConfig(
		thinkstate.ModelSpec{Family: "gemini", Name: "gemini-4-helium", Thinking: "max"},
		bundle,
		tools.NewRegistry(),
		thinkstate.Config{},
	)
	if heliumMax.ThinkingConfig == nil || heliumMax.ThinkingConfig.ThinkingLevel != genai.ThinkingLevel("HIGH") {
		t.Fatalf("expected gemini.yaml models.helium to cap gemini-4-helium (max) to 'HIGH', got %+v", heliumMax.ThinkingConfig)
	}

	creativeCfg := adapter.CompileGenerateContentConfig(
		thinkstate.ModelSpec{Family: "gemini", Name: "gemini-custom-creative", Thinking: "high"},
		bundle,
		tools.NewRegistry(),
		thinkstate.Config{},
	)
	if creativeCfg.Temperature == nil || *creativeCfg.Temperature != 0.75 {
		t.Errorf("expected overridden temperature 0.75, got %v", creativeCfg.Temperature)
	}
	if creativeCfg.ThinkingConfig == nil || creativeCfg.ThinkingConfig.IncludeThoughts {
		t.Errorf("expected IncludeThoughts=false override, got %+v", creativeCfg.ThinkingConfig)
	}

	unspecified := adapter.CompileGenerateContentConfig(
		thinkstate.ModelSpec{Family: "gemini", Name: "gemini-4-helium"},
		bundle,
		tools.NewRegistry(),
		thinkstate.Config{},
	)
	if unspecified.ThinkingConfig != nil {
		t.Errorf("expected nil ThinkingConfig when Thinking is empty, got %+v", unspecified.ThinkingConfig)
	}
}

func TestAdapter_RoundTripsFunctionCallIDAndThoughtSignatureAndCoalescesRoles(t *testing.T) {
	ctx := context.Background()
	expectedSig := []byte("encrypted-gemini-4-thought-signature-xyz")

	var capturedHistory []*genai.Content
	callCount := 0

	adapter := gemini.NewAdapterWithStreamFunc(
		gemini.Config{IncludeThoughts: true},
		func(_ context.Context, _ string, history []*genai.Content, _ *genai.GenerateContentConfig) iter.Seq2[*genai.GenerateContentResponse, error] {
			callCount++
			capturedHistory = history
			return func(yield func(*genai.GenerateContentResponse, error) bool) {
				if callCount == 1 {
					yield(&genai.GenerateContentResponse{
						Candidates: []*genai.Candidate{{
							Content: &genai.Content{
								Role: "model",
								Parts: []*genai.Part{
									{Text: "**Checking workspace**\nNeed directory layout.", Thought: true},
									{
										FunctionCall: &genai.FunctionCall{
											ID:   "call-scout-1",
											Name: "inspect_workspace",
											Args: map[string]any{"paths": []any{"docs"}, "question": "Existing folders?"},
										},
										ThoughtSignature: expectedSig,
									},
								},
							},
						}},
						UsageMetadata: &genai.GenerateContentResponseUsageMetadata{
							PromptTokenCount:     120,
							CandidatesTokenCount: 45,
							TotalTokenCount:      165,
						},
					}, nil)
					return
				}

				yield(&genai.GenerateContentResponse{
					Candidates: []*genai.Candidate{{
						Content: &genai.Content{Parts: []*genai.Part{{Text: "Completed second pass"}}},
					}},
				}, nil)
			}
		},
		nil,
	)

	var streamCalls []llm.ToolCall
	var usage *llm.UsageMetadata
	for chunk, err := range adapter.GenerateContentStream(ctx, thinkstate.ModelSpec{Name: "gemini-4-carbon", Thinking: "high"}, cognition.ThinkBundle{}, tools.NewRegistry(), thinkstate.Config{}) {
		if err != nil {
			t.Fatalf("Pass 1 stream error: %v", err)
		}
		streamCalls = append(streamCalls, chunk.ToolCalls...)
		if chunk.Usage != nil {
			usage = chunk.Usage
		}
	}

	if len(streamCalls) != 1 {
		t.Fatalf("expected 1 ToolCall from stream, got %d", len(streamCalls))
	}
	if streamCalls[0].ID != "call-scout-1" || !bytes.Equal(streamCalls[0].ThoughtSignature, expectedSig) {
		t.Fatalf("expected ID 'call-scout-1' and ThoughtSignature preserved on ToolCall, got %+v", streamCalls[0])
	}
	if usage == nil || usage.TotalTokens != 165 {
		t.Errorf("unexpected UsageMetadata: %+v", usage)
	}

	bundle := cognition.ThinkBundle{
		Trajectory: cognition.Trajectory{
			LongTermMemory: []string{"Workspace rule"},
			WorkingMemory: []cognition.TrajectoryEvent{
				{Role: "user", Content: "Earlier question"},
				{Role: "model", Content: "Earlier answer"},
			},
			Catalyst: cognition.TrajectoryEvent{
				Role:    "user",
				Content: "Write Hurrian Hymn No. 6 to a sensible path.",
			},
			InTurnEvents: []cognition.TrajectoryEvent{
				{
					Role:    "model",
					Content: "Let me check existing folders first.",
				},
				{
					Role: "model",
					ToolCall: &cognition.ToolCallRecord{
						ID:               streamCalls[0].ID,
						Name:             streamCalls[0].Name,
						Args:             streamCalls[0].Args,
						ThoughtSignature: streamCalls[0].ThoughtSignature,
					},
				},
				{
					Role: "model",
					ToolCall: &cognition.ToolCallRecord{
						ID:   "call-lens-2",
						Name: "query_lens",
						Args: map[string]any{"tag": "hurrian"},
					},
				},
				{
					Role: "user",
					ToolResponse: &cognition.ToolResponseRecord{
						ID:     "call-scout-1",
						Name:   "inspect_workspace",
						Output: "docs/hittites/ exists; no docs/hurrians/ yet.",
					},
				},
				{
					Role: "user",
					ToolResponse: &cognition.ToolResponseRecord{
						ID:     "call-lens-2",
						Name:   "query_lens",
						Output: "Nikkal is consort of the Moon God.",
					},
				},
			},
		},
	}

	for _, err := range adapter.GenerateContentStream(ctx, thinkstate.ModelSpec{Name: "gemini-4-carbon", Thinking: "high"}, bundle, tools.NewRegistry(), thinkstate.Config{}) {
		if err != nil {
			t.Fatalf("Pass 2 stream error: %v", err)
		}
	}

	if len(capturedHistory) != 7 {
		t.Fatalf("expected 7 strictly alternating Content messages, got %d", len(capturedHistory))
	}
	for i := 1; i < len(capturedHistory); i++ {
		if capturedHistory[i].Role == capturedHistory[i-1].Role {
			t.Errorf("consecutive messages [%d] and [%d] have identical role %q (violates Gemini alternation)", i-1, i, capturedHistory[i].Role)
		}
	}

	modelTurn := capturedHistory[5]
	if modelTurn.Role != "model" || len(modelTurn.Parts) != 3 {
		t.Fatalf("expected coalesced model turn with 3 parts [text, call1, call2], got role=%q parts=%d", modelTurn.Role, len(modelTurn.Parts))
	}
	if modelTurn.Parts[0].Text != "Let me check existing folders first." {
		t.Errorf("unexpected model prose part: %+v", modelTurn.Parts[0])
	}
	if modelTurn.Parts[1].FunctionCall == nil ||
		modelTurn.Parts[1].FunctionCall.ID != "call-scout-1" ||
		modelTurn.Parts[1].FunctionCall.Name != "inspect_workspace" ||
		!bytes.Equal(modelTurn.Parts[1].ThoughtSignature, expectedSig) {
		t.Errorf("expected FunctionCall 1 with ID and ThoughtSignature intact, got %+v", modelTurn.Parts[1])
	}
	if modelTurn.Parts[2].FunctionCall == nil || modelTurn.Parts[2].FunctionCall.ID != "call-lens-2" {
		t.Errorf("expected FunctionCall 2 with ID 'call-lens-2', got %+v", modelTurn.Parts[2])
	}

	userRespTurn := capturedHistory[6]
	if userRespTurn.Role != "user" || len(userRespTurn.Parts) != 2 {
		t.Fatalf("expected coalesced user FunctionResponse turn with 2 parts, got role=%q parts=%d", userRespTurn.Role, len(userRespTurn.Parts))
	}
	if userRespTurn.Parts[0].FunctionResponse == nil || userRespTurn.Parts[0].FunctionResponse.ID != "call-scout-1" {
		t.Errorf("expected FunctionResponse 1 with ID 'call-scout-1', got %+v", userRespTurn.Parts[0])
	}
	if userRespTurn.Parts[1].FunctionResponse == nil || userRespTurn.Parts[1].FunctionResponse.ID != "call-lens-2" {
		t.Errorf("expected FunctionResponse 2 with ID 'call-lens-2', got %+v", userRespTurn.Parts[1])
	}
}

func TestAdapter_LeadingModelWorkingMemoryPrependsUserAnchorAndSurfacesMalformedFunctionCall(t *testing.T) {
	ctx := context.Background()

	var capturedHistory []*genai.Content
	adapter := gemini.NewAdapterWithStreamFunc(
		gemini.Config{},
		func(_ context.Context, _ string, history []*genai.Content, _ *genai.GenerateContentConfig) iter.Seq2[*genai.GenerateContentResponse, error] {
			capturedHistory = history
			return func(yield func(*genai.GenerateContentResponse, error) bool) {
				yield(&genai.GenerateContentResponse{
					Candidates: []*genai.Candidate{{
						FinishReason: genai.FinishReasonMalformedFunctionCall,
						Content:      &genai.Content{Role: "model"},
					}},
				}, nil)
			}
		},
		nil,
	)

	// Regression: WorkingMemory starting with Role="model" (e.g. after DigestionHorizon splits mid-pair)
	// with empty LongTermMemory must still compile history starting with Role="user".
	bundle := cognition.ThinkBundle{
		Trajectory: cognition.Trajectory{
			WorkingMemory: []cognition.TrajectoryEvent{
				{Role: "model", Content: "Prior assistant reply after horizon"},
			},
			Catalyst: cognition.TrajectoryEvent{
				Role:    "user",
				Content: "Follow-up question",
			},
		},
	}

	var gotErr error
	for _, err := range adapter.GenerateContentStream(ctx, thinkstate.ModelSpec{Name: "gemini-4-carbon"}, bundle, tools.NewRegistry(), thinkstate.Config{}) {
		if err != nil {
			gotErr = err
		}
	}

	if len(capturedHistory) == 0 || capturedHistory[0].Role != "user" {
		t.Fatalf("expected compiled Gemini history to ALWAYS start with Role='user', got %+v", capturedHistory)
	}
	for i := 1; i < len(capturedHistory); i++ {
		if capturedHistory[i].Role == capturedHistory[i-1].Role {
			t.Errorf("role alternation violated at [%d]: %q", i, capturedHistory[i].Role)
		}
	}
	if gotErr == nil || !strings.Contains(gotErr.Error(), "MALFORMED_FUNCTION_CALL") {
		t.Errorf("expected MALFORMED_FUNCTION_CALL with empty output to surface error, got: %v", gotErr)
	}
}

func TestAdapter_URLContextAndCitationMetadataFallback(t *testing.T) {
	ctx := context.Background()

	canonicalURL := "https://docs.example.com/articles/raft"
	retrievalURL := "https://api.example.com/v1/clean-html/raft"
	secondaryURL := "https://docs.example.com/articles/paxos"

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
						CitationMetadata: &genai.CitationMetadata{
							Citations: []*genai.Citation{{
								StartIndex: 0,
								EndIndex:   20,
								URI:        secondaryURL,
								Title:      "Paxos Comparison",
							}},
						},
					}},
				}, nil)
			}
		},
		nil,
	)

	bundle := cognition.ThinkBundle{
		Workbench: []cognition.WorkbenchItem{
			{Path: "docs/notes.md", Content: "# Raft Notes"},
		},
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
	catText := capturedHistory[0].Parts[0].Text
	if !strings.Contains(catText, retrievalURL) || strings.Contains(catText, canonicalURL) || !strings.Contains(catText, "docs/notes.md") {
		t.Fatalf("expected Catalyst to include Workbench and RetrievalURL %q, got:\n%s", retrievalURL, catText)
	}
	if len(gotSources) != 2 || gotSources[0].URL != retrievalURL || gotSources[1].URL != secondaryURL {
		t.Errorf("expected both GroundingMetadata and CitationMetadata sources, got %+v", gotSources)
	}
	if len(gotCitations) != 2 {
		t.Errorf("expected 2 citation spans (grounding + citation metadata), got %+v", gotCitations)
	}
}

func TestIsTransientStreamError_AndUninitializedAdapterGuards(t *testing.T) {
	ctx := context.Background()

	if gemini.IsTransientStreamError(ctx, nil) {
		t.Errorf("nil error must not be transient")
	}
	if gemini.IsTransientStreamError(ctx, context.Canceled) {
		t.Errorf("context.Canceled must not be transient")
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if gemini.IsTransientStreamError(canceledCtx, genai.APIError{Code: http.StatusServiceUnavailable}) {
		t.Errorf("caller-canceled context must never classify error as transient")
	}

	for _, code := range []int{
		http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout,
	} {
		if !gemini.IsTransientStreamError(ctx, genai.APIError{Code: code}) {
			t.Errorf("expected HTTP %d APIError to be transient", code)
		}
	}
	if gemini.IsTransientStreamError(ctx, genai.APIError{Code: http.StatusBadRequest}) {
		t.Errorf("HTTP 400 BadRequest must NOT be transient")
	}

	neg := -3
	cfg := gemini.Config{MaxRetries: &neg}
	if cfg.EffectiveMaxRetries() != 0 {
		t.Errorf("expected negative MaxRetries to clamp to 0, got %d", cfg.EffectiveMaxRetries())
	}

	uninit := gemini.NewAdapter(nil)
	var uninitErr error
	for _, err := range uninit.GenerateContentStream(ctx, thinkstate.ModelSpec{Name: "gemini-4-neon"}, cognition.ThinkBundle{}, nil, thinkstate.Config{}) {
		uninitErr = err
	}
	if uninitErr == nil || !strings.Contains(uninitErr.Error(), "not initialized") {
		t.Errorf("expected uninitialized client error, got: %v", uninitErr)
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

func TestAdapter_PrefixStabilityAcrossRecalledDigestShiftsAndCachedTokensCapture(t *testing.T) {
	ctx := context.Background()

	var histories [][]*genai.Content
	adapter := gemini.NewAdapterWithStreamFunc(
		gemini.Config{},
		func(_ context.Context, _ string, history []*genai.Content, _ *genai.GenerateContentConfig) iter.Seq2[*genai.GenerateContentResponse, error] {
			histories = append(histories, history)
			return func(yield func(*genai.GenerateContentResponse, error) bool) {
				yield(&genai.GenerateContentResponse{
					Candidates: []*genai.Candidate{{
						Content: &genai.Content{Parts: []*genai.Part{{Text: "ok"}}},
					}},
					UsageMetadata: &genai.GenerateContentResponseUsageMetadata{
						PromptTokenCount:        5400,
						CachedContentTokenCount: 4608,
						ThoughtsTokenCount:      190,
						CandidatesTokenCount:    82,
						TotalTokenCount:         5672,
					},
				}, nil)
			}
		},
		nil,
	)

	turn1Bundle := cognition.ThinkBundle{
		ContextStrategy: "long",
		Trajectory: cognition.Trajectory{
			StableMemory:   []string{"Sticky architecture rule: standard net/http"},
			RecalledMemory: []string{"[CONTEXT HORIZON METADATA]\nActive Topic Focus: auth\n", "Auth digest v1"},
			WorkingMemory: []cognition.TrajectoryEvent{
				{Role: "user", Content: "Turn 1 user"},
				{Role: "model", Content: "Turn 1 model"},
			},
			Catalyst: cognition.TrajectoryEvent{Role: "user", Content: "Turn 2 question about auth"},
		},
	}

	// Turn 2 shifts RecalledMemory completely (#database instead of #auth) and appends to WorkingMemory.
	// The prefix messages [0..3] (StableMemory + prior WorkingMemory) MUST remain byte-identical!
	turn2Bundle := cognition.ThinkBundle{
		ContextStrategy: "long",
		Trajectory: cognition.Trajectory{
			StableMemory:   []string{"Sticky architecture rule: standard net/http"},
			RecalledMemory: []string{"[CONTEXT HORIZON METADATA]\nActive Topic Focus: database\n", "Database pool digest", "Migration digest"},
			WorkingMemory: []cognition.TrajectoryEvent{
				{Role: "user", Content: "Turn 1 user"},
				{Role: "model", Content: "Turn 1 model"},
				{Role: "user", Content: "Turn 2 question about auth"},
				{Role: "model", Content: "Turn 2 answer"},
			},
			Catalyst: cognition.TrajectoryEvent{Role: "user", Content: "Turn 3 question about database"},
		},
	}

	var gotUsage *llm.UsageMetadata
	for chunk, err := range adapter.GenerateContentStream(ctx, thinkstate.ModelSpec{Name: "gemini-4-carbon"}, turn1Bundle, tools.NewRegistry(), thinkstate.Config{}) {
		if err != nil {
			t.Fatalf("Turn 1 stream error: %v", err)
		}
		if chunk.Usage != nil {
			gotUsage = chunk.Usage
		}
	}
	for _, err := range adapter.GenerateContentStream(ctx, thinkstate.ModelSpec{Name: "gemini-4-carbon"}, turn2Bundle, tools.NewRegistry(), thinkstate.Config{}) {
		if err != nil {
			t.Fatalf("Turn 2 stream error: %v", err)
		}
	}

	if gotUsage == nil || gotUsage.CachedTokens != 4608 || gotUsage.ThoughtsTokens != 190 {
		t.Fatalf("expected CachedTokens=4608 and ThoughtsTokens=190, got %+v", gotUsage)
	}

	if len(histories) != 2 {
		t.Fatalf("expected 2 captured histories, got %d", len(histories))
	}
	h1, h2 := histories[0], histories[1]
	if len(h1) < 5 || len(h2) < 7 {
		t.Fatalf("unexpected compiled history lengths: len(h1)=%d len(h2)=%d", len(h1), len(h2))
	}

	// Messages 0..3 (StableMemory pair + Turn 1 user/model pair) must be byte-for-byte identical across turns!
	for idx := 0; idx < 4; idx++ {
		if h1[idx].Role != h2[idx].Role || h1[idx].Parts[0].Text != h2[idx].Parts[0].Text {
			t.Errorf("prefix message [%d] mutated when RecalledMemory changed!\nh1: %q\nh2: %q",
				idx, h1[idx].Parts[0].Text, h2[idx].Parts[0].Text)
		}
	}

	// Verify RecalledMemory was placed in the tail Catalyst message, not ahead of WorkingMemory.
	tailText := h2[len(h2)-1].Parts[0].Text
	if !strings.Contains(tailText, "### Recalled Context & Active Lenses") ||
		!strings.Contains(tailText, "Database pool digest") ||
		!strings.Contains(tailText, "Turn 3 question about database") {
		t.Errorf("expected RecalledMemory in tail catalyst message, got:\n%s", tailText)
	}
}