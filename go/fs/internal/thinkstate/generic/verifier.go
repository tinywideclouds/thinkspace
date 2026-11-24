package generic

import (
	"context"

	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type NoOpVerifier struct{}

func NewNoOpVerifier() *NoOpVerifier {
	return &NoOpVerifier{}
}

func (v *NoOpVerifier) Verify(ctx context.Context, runner workbench.CommandRunner) error {
	// Prose does not compile. Instantly pass verification.
	return nil
}
