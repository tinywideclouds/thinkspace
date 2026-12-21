package thinkstate

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

const DefaultRequirementProbeTimeout = 3 * time.Second

// ToolchainRequirement declares a binary or CLI capability required to execute a ThinkState's
// verification toolchain on either a local host root or a remote container target.
type ToolchainRequirement struct {
	ID          string           `yaml:"id" json:"id"`
	Name        string           `yaml:"name" json:"name"`
	CheckCmd    string           `yaml:"check_cmd" json:"check_cmd"`
	RequiredFor LocalVerifyLevel `yaml:"required_for,omitempty" json:"required_for,omitempty"` // "safe" (strict default) or "full"
	InstallHint string           `yaml:"install_hint,omitempty" json:"install_hint,omitempty"`
}

// EffectiveRequiredFor resolves the minimum verification level at which r is required.
// Unspecified values default strictly to VerifyLevelSafe so omitted scopes never weaken preflight checks.
func (r ToolchainRequirement) EffectiveRequiredFor() LocalVerifyLevel {
	switch NormalizeVerifyLevel(r.RequiredFor) {
	case VerifyLevelFull:
		return VerifyLevelFull
	case VerifyLevelNone:
		return VerifyLevelNone
	default:
		return VerifyLevelSafe
	}
}

// AppliesToLevel reports whether r is required when executing at level.
func (r ToolchainRequirement) AppliesToLevel(level LocalVerifyLevel) bool {
	norm := NormalizeVerifyLevel(level)
	if norm == VerifyLevelUnspecified {
		norm = VerifyLevelSafe
	}
	switch norm {
	case VerifyLevelNone:
		return false
	case VerifyLevelSafe:
		return r.EffectiveRequiredFor() == VerifyLevelSafe
	case VerifyLevelFull:
		reqLvl := r.EffectiveRequiredFor()
		return reqLvl == VerifyLevelSafe || reqLvl == VerifyLevelFull
	default:
		return false
	}
}

// RequirementCheckResult captures the live probe outcome for a single requirement
// (covering Docker daemon checks, local host binaries, and remote container alignment uniformly).
type RequirementCheckResult struct {
	ID          string
	Name        string
	Satisfied   bool
	Detail      string
	InstallHint string
}

// AllRequirementsSatisfied reports true when every entry in checks has Satisfied == true.
func AllRequirementsSatisfied(checks []RequirementCheckResult) bool {
	for _, c := range checks {
		if !c.Satisfied {
			return false
		}
	}
	return true
}

// FilterRequirementChecksForLevel selects the subset of checks corresponding to reqs that apply at level.
func FilterRequirementChecksForLevel(
	reqs []ToolchainRequirement,
	allChecks []RequirementCheckResult,
	level LocalVerifyLevel,
) []RequirementCheckResult {
	if NormalizeVerifyLevel(level) == VerifyLevelNone || len(reqs) == 0 {
		return nil
	}
	byID := make(map[string]RequirementCheckResult, len(allChecks))
	for _, c := range allChecks {
		byID[c.ID] = c
	}

	var out []RequirementCheckResult
	for _, req := range reqs {
		if !req.AppliesToLevel(level) {
			continue
		}
		id := strings.TrimSpace(req.ID)
		if check, ok := byID[id]; ok {
			out = append(out, check)
		} else {
			name := strings.TrimSpace(req.Name)
			if name == "" {
				name = id
			}
			out = append(out, RequirementCheckResult{
				ID:          id,
				Name:        name,
				Satisfied:   false,
				Detail:      "not probed",
				InstallHint: strings.TrimSpace(req.InstallHint),
			})
		}
	}
	return out
}

func firstNonEmptyLine(raw string) string {
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			if len(trimmed) > 160 {
				return trimmed[:160] + "..."
			}
			return trimmed
		}
	}
	return ""
}

// ProbeRequirementsWithRunner executes each requirement's CheckCmd against any local or remote
// workbench.CommandRunner (such as a container WorkbenchClient or sandbox) with perCheckTimeout.
func ProbeRequirementsWithRunner(
	ctx context.Context,
	runner workbench.CommandRunner,
	reqs []ToolchainRequirement,
	perCheckTimeout time.Duration,
) []RequirementCheckResult {
	if len(reqs) == 0 {
		return nil
	}
	if perCheckTimeout <= 0 {
		perCheckTimeout = DefaultRequirementProbeTimeout
	}
	if ctx == nil {
		ctx = context.Background()
	}

	results := make([]RequirementCheckResult, 0, len(reqs))
	for _, req := range reqs {
		id := strings.TrimSpace(req.ID)
		name := strings.TrimSpace(req.Name)
		if name == "" {
			name = id
		}
		res := RequirementCheckResult{
			ID:          id,
			Name:        name,
			InstallHint: strings.TrimSpace(req.InstallHint),
		}

		if runner == nil {
			res.Detail = "command runner unavailable"
			results = append(results, res)
			continue
		}

		parts := SplitCommandFields(req.CheckCmd)
		if len(parts) == 0 {
			res.Detail = "empty check_cmd"
			results = append(results, res)
			continue
		}

		probeCtx, cancel := context.WithTimeout(ctx, perCheckTimeout)
		out, err := runner.ExecuteCommand(probeCtx, parts[0], parts[1:]...)
		cancel()

		if err == nil {
			res.Satisfied = true
			res.Detail = firstNonEmptyLine(out)
		} else {
			detail := firstNonEmptyLine(out)
			if detail == "" {
				detail = firstNonEmptyLine(err.Error())
			}
			res.Detail = detail
		}
		results = append(results, res)
	}
	return results
}

// ProbeLocalRequirements probes reqs on the local host rooted at workDir, augmenting PATH
// with workDir-local dependency bin directories (node_modules/.bin, .venv/bin, .venv/Scripts) when present.
func ProbeLocalRequirements(
	ctx context.Context,
	workDir string,
	reqs []ToolchainRequirement,
	perCheckTimeout time.Duration,
) []RequirementCheckResult {
	if len(reqs) == 0 {
		return nil
	}
	return ProbeRequirementsWithRunner(ctx, &localHostProbeRunner{workDir: strings.TrimSpace(workDir)}, reqs, perCheckTimeout)
}

type localHostProbeRunner struct {
	workDir string
}

func (r *localHostProbeRunner) ExecuteCommand(ctx context.Context, command string, args ...string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	resolvedDir := ""
	if r.workDir != "" {
		if info, err := os.Stat(r.workDir); err == nil && info.IsDir() {
			resolvedDir = r.workDir
		}
	}

	extraPath := discoverLocalToolBinDirs(resolvedDir)
	bin := command
	if extraPath != "" {
		for _, dir := range filepath.SplitList(extraPath) {
			cand := filepath.Join(dir, command)
			if _, err := os.Stat(cand); err == nil {
				bin = cand
				break
			}
			for _, ext := range []string{".cmd", ".exe", ".bat"} {
				if _, err := os.Stat(cand + ext); err == nil {
					bin = cand + ext
					break
				}
			}
			if bin != command {
				break
			}
		}
	}

	cmd := exec.CommandContext(ctx, bin, args...)
	if resolvedDir != "" {
		cmd.Dir = resolvedDir
	}
	if extraPath != "" {
		cmd.Env = append(os.Environ(), "PATH="+extraPath+string(os.PathListSeparator)+os.Getenv("PATH"))
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	combined := workbench.FormatExecOutputs(stdout.String(), stderr.String())
	if err != nil {
		return combined, err
	}
	return combined, nil
}

func discoverLocalToolBinDirs(workDir string) string {
	if workDir == "" {
		return ""
	}
	var dirs []string
	cur := filepath.Clean(workDir)
	for depth := 0; depth < 4; depth++ {
		for _, rel := range []string{
			filepath.Join("node_modules", ".bin"),
			filepath.Join(".venv", "bin"),
			filepath.Join(".venv", "Scripts"),
		} {
			cand := filepath.Join(cur, rel)
			if info, err := os.Stat(cand); err == nil && info.IsDir() {
				dirs = append(dirs, cand)
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return strings.Join(dirs, string(os.PathListSeparator))
}