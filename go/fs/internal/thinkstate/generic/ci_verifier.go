package generic

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// CIVerifier executes a YAML-defined list of commands inside the candidate workspace.
// When ToolchainConfig.MarkerFiles is configured (e.g. ["go.mod"]), CIVerifier discovers
// all matching module roots via TreeLister and executes verification through ScopedCommandRunner
// without touching host OS paths directly.
type CIVerifier struct {
	toolchain thinkstate.ToolchainConfig
	timeout   time.Duration
}

func NewCIVerifier(toolchain thinkstate.ToolchainConfig, timeout time.Duration) *CIVerifier {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &CIVerifier{
		toolchain: toolchain,
		timeout:   timeout,
	}
}

type subDirRunner struct {
	scoped workbench.ScopedCommandRunner
	relDir string
}

func (r *subDirRunner) ExecuteCommand(ctx context.Context, command string, args ...string) (string, error) {
	return r.scoped.ExecuteCommandInDir(ctx, r.relDir, command, args...)
}

type scopedRunner struct {
	label  string
	runner workbench.CommandRunner
}

func (v *CIVerifier) resolveRunners(ctx context.Context, runner workbench.CommandRunner) []scopedRunner {
	if len(v.toolchain.MarkerFiles) > 0 {
		var lister workbench.TreeLister
		if tl, ok := runner.(workbench.TreeLister); ok {
			lister = tl
		} else if fw, ok := runner.(workbench.FileWorkspace); ok {
			if rootDir := fw.ResolvePath("."); rootDir != "" {
				lister = workbench.New(rootDir)
			}
		}

		if lister != nil {
			if roots, err := thinkstate.DiscoverMarkerRoots(ctx, lister, v.toolchain.MarkerFiles...); err == nil && len(roots) > 0 {
				var scopedExec workbench.ScopedCommandRunner
				if sr, ok := runner.(workbench.ScopedCommandRunner); ok {
					scopedExec = sr
				} else if fw, ok := runner.(workbench.FileWorkspace); ok {
					if rootDir := fw.ResolvePath("."); rootDir != "" {
						scopedExec = workbench.New(rootDir)
					}
				}

				if scopedExec != nil {
					runners := make([]scopedRunner, 0, len(roots))
					for _, rel := range roots {
						runners = append(runners, scopedRunner{
							label:  rel,
							runner: &subDirRunner{scoped: scopedExec, relDir: rel},
						})
					}
					return runners
				}
			}
		}
	}
	return []scopedRunner{{runner: runner}}
}

func (v *CIVerifier) Verify(ctx context.Context, runner workbench.CommandRunner) error {
	verifyCtx, cancel := context.WithTimeout(ctx, v.timeout)
	defer cancel()

	var trace strings.Builder
	hasError := false

	targets := v.resolveRunners(verifyCtx, runner)

	runPhase := func(target scopedRunner, phaseName string, commands []string, strict bool) {
		scopePrefix := ""
		if target.label != "" && target.label != "." {
			scopePrefix = fmt.Sprintf("(%s) ", target.label)
		}

		for _, cmdStr := range commands {
			if verifyCtx.Err() != nil {
				fmt.Fprintf(&trace, "[%s] %s%s: TIMEOUT\n", phaseName, scopePrefix, cmdStr)
				if strict {
					hasError = true
				}
				break
			}

			parts := strings.Fields(cmdStr)
			if len(parts) == 0 {
				continue
			}

			cmd := parts[0]
			args := parts[1:]

			output, err := target.runner.ExecuteCommand(verifyCtx, cmd, args...)
			if err != nil {
				if errors.Is(err, context.DeadlineExceeded) || errors.Is(verifyCtx.Err(), context.DeadlineExceeded) {
					fmt.Fprintf(&trace, "[%s] %s%s: TIMEOUT\n%s\n\n", phaseName, scopePrefix, cmdStr, output)
					if strict {
						hasError = true
					}
					break
				}

				fmt.Fprintf(&trace, "[%s] %s%s: FAILED\n%s\n%v\n\n", phaseName, scopePrefix, cmdStr, output, err)

				if strict {
					hasError = true
					break
				}
			} else if output != "" {
				fmt.Fprintf(&trace, "[%s] %s%s: OK\n%s\n\n", phaseName, scopePrefix, cmdStr, output)
			}
		}
	}

	for _, target := range targets {
		runPhase(target, "PRE-VERIFY", v.toolchain.PreVerify, false)

		if verifyCtx.Err() == nil {
			runPhase(target, "VERIFY", v.toolchain.Verify, true)
		} else {
			hasError = true
		}
		if hasError {
			break
		}
	}

	if hasError {
		return fmt.Errorf("verification failed:\n%s", strings.TrimSpace(trace.String()))
	}

	return nil
}
