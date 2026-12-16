package generic

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// CIVerifier executes a YAML-defined list of commands inside the candidate workspace.
// When thinkstate.IsSafeLocal(ctx) is active, commands flagged with `unsafe_local: true`
// in ToolchainConfig.UnsafeLocalCommands are skipped cleanly without failing verification.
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

func splitCommandFields(cmdStr string) []string {
	var args []string
	var cur strings.Builder
	inToken := false
	var quote rune
	escaped := false

	for _, r := range cmdStr {
		if escaped {
			cur.WriteRune(r)
			escaped = false
			inToken = true
			continue
		}
		if r == '\\' && quote != '\'' {
			escaped = true
			inToken = true
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
			inToken = true
			continue
		}
		if r == '"' || r == '\'' {
			quote = r
			inToken = true
			continue
		}
		if unicode.IsSpace(r) {
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
			continue
		}
		cur.WriteRune(r)
		inToken = true
	}
	if inToken {
		args = append(args, cur.String())
	}
	return args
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

func (v *CIVerifier) resolveRunners(ctx context.Context, runner workbench.CommandRunner) ([]scopedRunner, error) {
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
			roots, err := thinkstate.DiscoverMarkerRoots(ctx, lister, v.toolchain.MarkerFiles...)
			if err != nil {
				return nil, fmt.Errorf("discovering marker roots (%v): %w", v.toolchain.MarkerFiles, err)
			}
			if len(roots) > 0 {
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
					return runners, nil
				}
			}
		}
	}
	return []scopedRunner{{runner: runner}}, nil
}

func (v *CIVerifier) Verify(ctx context.Context, runner workbench.CommandRunner) error {
	if runner == nil {
		return fmt.Errorf("command runner is nil")
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	safeLocal := thinkstate.IsSafeLocal(ctx)
	runnablePre, _ := thinkstate.FilterCommandsForSafeLocal(v.toolchain.PreVerify, v.toolchain.UnsafeLocalCommands, safeLocal)
	runnableVer, _ := thinkstate.FilterCommandsForSafeLocal(v.toolchain.Verify, v.toolchain.UnsafeLocalCommands, safeLocal)

	// If no runnable operations remain (e.g. all commands were marked unsafe_local in safe local mode), continue immediately.
	if len(runnablePre) == 0 && len(runnableVer) == 0 {
		return nil
	}

	verifyCtx, cancel := context.WithTimeout(ctx, v.timeout)
	defer cancel()

	targets, resolveErr := v.resolveRunners(verifyCtx, runner)
	if resolveErr != nil {
		if ctx != nil && errors.Is(ctx.Err(), context.Canceled) {
			return ctx.Err()
		}
		return resolveErr
	}

	var trace strings.Builder
	hasError := false
	var canceledErr error

	runPhase := func(target scopedRunner, phaseName string, commands []string, strict bool) {
		scopePrefix := ""
		if target.label != "" && target.label != "." {
			scopePrefix = fmt.Sprintf("(%s) ", target.label)
		}

		for _, cmdStr := range commands {
			if ctx != nil && errors.Is(ctx.Err(), context.Canceled) {
				canceledErr = ctx.Err()
				break
			}
			if verifyCtx.Err() != nil {
				fmt.Fprintf(&trace, "[%s] %s%s: TIMEOUT\n", phaseName, scopePrefix, cmdStr)
				if strict {
					hasError = true
				}
				break
			}

			parts := splitCommandFields(cmdStr)
			if len(parts) == 0 {
				continue
			}

			cmd := parts[0]
			args := parts[1:]

			output, err := target.runner.ExecuteCommand(verifyCtx, cmd, args...)
			if err != nil {
				if (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) || errors.Is(err, context.Canceled) {
					if ctx != nil && ctx.Err() != nil {
						canceledErr = ctx.Err()
					} else {
						canceledErr = err
					}
					break
				}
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
		runPhase(target, "PRE-VERIFY", runnablePre, false)
		if canceledErr != nil {
			return canceledErr
		}

		if verifyCtx.Err() == nil {
			runPhase(target, "VERIFY", runnableVer, true)
			if canceledErr != nil {
				return canceledErr
			}
		} else {
			hasError = true
		}
		if hasError {
			break
		}
	}

	if canceledErr != nil {
		return canceledErr
	}
	if hasError {
		return fmt.Errorf("verification failed:\n%s", strings.TrimSpace(trace.String()))
	}

	return nil
}
