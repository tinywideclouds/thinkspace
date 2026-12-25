package llm

import (
	"context"
	"iter"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

type UsageMetadata struct {
	PromptTokens    int
	CachedTokens    int
	ThoughtsTokens  int
	CandidateTokens int
	TotalTokens     int
}

// URLSourceStatus records the retrieval status reported by URLContextMetadata or GroundingChunks.
type URLSourceStatus struct {
	URL    string `json:"url"`
	Title  string `json:"title,omitempty"`
	Status string `json:"status,omitempty"`
}

// CitationSpan maps a UTF-8 byte range [StartIndex, EndIndex) in the generated response text to a source URL.
type CitationSpan struct {
	StartIndex int    `json:"startIndex"`
	EndIndex   int    `json:"endIndex"`
	URL        string `json:"url"`
	Title      string `json:"title,omitempty"`
}

type StreamChunk struct {
	Text       string
	Thought    string
	ToolCalls  []ToolCall
	Usage      *UsageMetadata
	URLSources []URLSourceStatus
	Citations  []CitationSpan
}

// ToolCall represents a structured tool invocation emitted by the model.
// ID and ThoughtSignature preserve provider-level call correlation and reasoning signatures
// required when replaying multi-step in-turn tool exchanges back to the model.
type ToolCall struct {
	ID               string
	Name             string
	Args             map[string]any
	ThoughtSignature []byte
}

type ModelClient interface {
	GenerateContentStream(
		ctx context.Context,
		model thinkstate.ModelSpec,
		bundle cognition.ThinkBundle,
		registry *tools.Registry,
		config thinkstate.Config,
	) iter.Seq2[StreamChunk, error]
}