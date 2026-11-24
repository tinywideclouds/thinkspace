package thinkstate

import (
	"context"

	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// Verifier defines the contract for evaluating a candidate workspace's code.
type Verifier interface {
	Verify(ctx context.Context, runner workbench.CommandRunner) error
}
