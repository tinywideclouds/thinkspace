package workbench

import "context"

// Patcher defines how an LLM's raw output is interpreted and applied to physical files.
type Patcher interface {
	Apply(ctx context.Context, fs FileWorkspace, llmOutput string) error
	SystemInstructions() string
}
