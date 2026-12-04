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
	CandidateTokens int
	TotalTokens     int
}

type StreamChunk struct {
	Text      string
	Thought   string
	ToolCalls []ToolCall
	Usage     *UsageMetadata
}

type ToolCall struct {
	Name string
	Args map[string]any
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
