package generic

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

// CIVerifier executes a YAML-defined list of commands inside the candidate workspace.
// When ToolchainConfig.MarkerFiles is configured (e.g. ["go.mod"]), CIVerifier discovers
// all matching module roots across single-repo, multi-repo, or monorepo workbenches and
// runs verification scoped to each module root.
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

type dirCommandRunner struct {
	dir string
}

func (r *dirCommandRunner) ExecuteCommand(ctx context.Context, command string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Dir = r.dir

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("exec %s failed: %w - %s", command, err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

type scopedRunner struct {
	label  string
	runner workspace.CommandRunner
}

func (v *CIVerifier) resolveRunners(runner workspace.CommandRunner) []scopedRunner {
	if len(v.toolchain.MarkerFiles) > 0 {
		if fw, ok := runner.(workspace.FileWorkspace); ok {
			rootDir := fw.ResolvePath(".")
			if rootDir != "" {
				if info, err := os.Stat(rootDir); err == nil && info.IsDir() {
					if roots, discErr := thinkstate.DiscoverMarkerRoots(rootDir, v.toolchain.MarkerFiles...); discErr == nil && len(roots) > 0 {
						runners := make([]scopedRunner, 0, len(roots))
						for _, rel := range roots {
							targetDir := filepath.Join(rootDir, filepath.FromSlash(rel))
							runners = append(runners, scopedRunner{
								label:  rel,
								runner: &dirCommandRunner{dir: targetDir},
							})
						}
						return runners
					}
				}
			}
		}
	}
	return []scopedRunner{{runner: runner}}
}

func (v *CIVerifier) Verify(ctx context.Context, runner workspace.CommandRunner) error {
	verifyCtx, cancel := context.WithTimeout(ctx, v.timeout)
	defer cancel()

	var trace strings.Builder
	hasError := false

	targets := v.resolveRunners(runner)

	runPhase := func(target scopedRunner, phaseName string, commands []string, strict bool) {
		scopePrefix := ""
		if target.label != "" && target.label != "." {
			scopePrefix = fmt.Sprintf("(%s) ", target.label)
		}

		for _, cmdStr := range commands {
			if verifyCtx.Err() != nil {
				trace.WriteString(fmt.Sprintf("[%s] %s%s: TIMEOUT\n", phaseName, scopePrefix, cmdStr))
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
					trace.WriteString(fmt.Sprintf("[%s] %s%s: TIMEOUT\n%s\n\n", phaseName, scopePrefix, cmdStr, output))
					if strict {
						hasError = true
					}
					break
				}

				trace.WriteString(fmt.Sprintf("[%s] %s%s: FAILED\n%s\n%v\n\n", phaseName, scopePrefix, cmdStr, output, err))

				if strict {
					hasError = true
					break
				}
			} else if output != "" {
				trace.WriteString(fmt.Sprintf("[%s] %s%s: OK\n%s\n\n", phaseName, scopePrefix, cmdStr, output))
			}
		}
	}

	for _, target := range targets {
		// Phase 1: Best-effort auto-fixing (Non-Strict)
		runPhase(target, "PRE-VERIFY", v.toolchain.PreVerify, false)

		// Phase 2: Actual Verification (Strict)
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
