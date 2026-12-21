package golang

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/generic"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

const defaultScaffoldedGoMod = "module thinkspace/app\n\ngo 1.24\n"

// Options holds Go-specific settings extracted from thinkstate.Config.Options.
type Options struct {
	FormatImports bool
}

func parseOptions(raw map[string]any) Options {
	opts := Options{
		FormatImports: true,
	}
	if raw == nil {
		return opts
	}
	if v, ok := raw["format_imports"].(bool); ok {
		opts.FormatImports = v
	}
	return opts
}

// ThinkState implements thinkstate.ThinkState for the Go programming language.
type ThinkState struct {
	config  thinkstate.Config
	options Options
}

func New(cfg thinkstate.Config) *ThinkState {
	return &ThinkState{
		config:  cfg,
		options: parseOptions(cfg.Options),
	}
}

func (s *ThinkState) Config() thinkstate.Config {
	return s.config
}

func (s *ThinkState) Options() Options {
	return s.options
}

func (s *ThinkState) Verifier() thinkstate.Verifier {
	return generic.NewCIVerifier(s.config.Toolchain, s.config.VerifyTimeout())
}

func (s *ThinkState) Mapbook() thinkstate.Mapbook {
	return NewMapbook()
}

func (s *ThinkState) Patcher() workbench.Patcher {
	return s.PatcherForModel(s.config.Roles.Worker.Model)
}

func (s *ThinkState) PatcherForModel(workerModel string) workbench.Patcher {
	format, instructions := s.config.Roles.Worker.PatcherSpecForModel(workerModel, thinkstate.PatchFormatASTJSON)
	base, ok := thinkstate.DefaultPatcherRegistry().Build(format, instructions)
	if !ok {
		base = NewGoASTPatcher(instructions, false)
	}
	if s.options.FormatImports {
		return thinkstate.WrapPatcherWithHook(base, formatGoSourceHook)
	}
	return base
}

func (s *ThinkState) Initialize(ctx context.Context, workspace workbench.WorkspaceFS) error {
	if workspace == nil {
		return fmt.Errorf("workspace filesystem is nil")
	}

	if len(s.config.ScaffoldDirectories) > 0 {
		if err := thinkstate.ScaffoldDirectories(ctx, workspace, s.config.ScaffoldDirectories); err != nil {
			return err
		}
	}

	existingMods, err := thinkstate.DiscoverMarkerRoots(ctx, workspace, "go.mod")
	if err != nil {
		return fmt.Errorf("discovering existing go.mod files: %w", err)
	}
	if len(existingMods) > 0 {
		return nil
	}

	if err := workspace.MkdirAll(ctx, "src"); err != nil {
		return fmt.Errorf("scaffolding src directory: %w", err)
	}

	if _, readErr := workspace.ReadFile(ctx, "src/go.mod"); readErr == nil {
		return nil
	} else if !errors.Is(readErr, os.ErrNotExist) && !strings.Contains(strings.ToLower(readErr.Error()), "not exist") && !strings.Contains(strings.ToLower(readErr.Error()), "not found") {
		return fmt.Errorf("checking existing go.mod: %w", readErr)
	}

	// In Draft (VerifyLevelNone) mode, avoid invoking the host `go` binary and write go.mod directly.
	if thinkstate.EffectiveVerifyLevel(ctx) != thinkstate.VerifyLevelNone {
		if scoped, ok := workspace.(workbench.ScopedCommandRunner); ok {
			if _, runErr := scoped.ExecuteCommandInDir(ctx, "src", "go", "mod", "init", "thinkspace/app"); runErr == nil {
				return nil
			} else if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
		}
	}

	return workspace.WriteFile(ctx, "src/go.mod", []byte(defaultScaffoldedGoMod))
}

func isDependencyFocusTag(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(strings.TrimPrefix(raw, "#"))) {
	case "dependencies", "module":
		return true
	default:
		return false
	}
}

func (g *ThinkState) EnrichBundle(ctx context.Context, bundle *cognition.ThinkBundle, focus thinkgraph.AttentionFocus, workspace workbench.WorkspaceFS) error {
	if workspace == nil || bundle == nil {
		return nil
	}

	requiresDependencies := false
	for _, tag := range focus.PrimaryFocus {
		if isDependencyFocusTag(tag) {
			requiresDependencies = true
			break
		}
	}
	if !requiresDependencies {
		for _, tag := range focus.RelatedContext {
			if isDependencyFocusTag(tag) {
				requiresDependencies = true
				break
			}
		}
	}

	if !requiresDependencies {
		return nil
	}

	loadedPaths := make(map[string]bool, len(bundle.Workbench))
	for _, item := range bundle.Workbench {
		loadedPaths[item.Path] = true
	}

	modRoots, err := thinkstate.DiscoverMarkerRoots(ctx, workspace, "go.mod", "go.work")
	if err != nil {
		return fmt.Errorf("discovering Go module roots for enrichment: %w", err)
	}
	if len(modRoots) == 0 {
		modRoots = []string{"src"}
	}

	for _, relRoot := range modRoots {
		for _, marker := range []string{"go.work", "go.mod"} {
			var relFile string
			if relRoot == "." {
				relFile = marker
			} else {
				relFile = relRoot + "/" + marker
			}
			if loadedPaths[relFile] {
				continue
			}

			content, readErr := workspace.ReadFile(ctx, relFile)
			if readErr != nil {
				if errors.Is(readErr, os.ErrNotExist) || strings.Contains(strings.ToLower(readErr.Error()), "not exist") || strings.Contains(strings.ToLower(readErr.Error()), "not found") {
					continue
				}
				return fmt.Errorf("reading %s for bundle enrichment: %w", relFile, readErr)
			}

			strContent := string(content)
			loadedPaths[relFile] = true
			bundle.Workbench = append(bundle.Workbench, cognition.WorkbenchItem{
				Path:       relFile,
				Content:    strContent,
				TokenCount: cognition.EstimateTextTokens(strContent),
			})
		}
	}

	return nil
}