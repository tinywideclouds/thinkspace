package thinkstate

import (
	"context"
	"strings"
	"unicode"
)

// LocalVerifyLevel controls which verification and adversarial challenge commands
// are permitted to execute when a SourceRoot runs on the local host.
type LocalVerifyLevel string

const (
	VerifyLevelUnspecified LocalVerifyLevel = ""
	VerifyLevelNone        LocalVerifyLevel = "none" // Draft mode: no toolchain/test execution
	VerifyLevelSafe        LocalVerifyLevel = "safe" // Strict default: only safe_local: true commands run
	VerifyLevelFull        LocalVerifyLevel = "full" // Full host toolchain + adversarial challenges
)

// NormalizeVerifyLevel canonicalizes raw into VerifyLevelNone, VerifyLevelSafe, or VerifyLevelFull,
// returning VerifyLevelUnspecified when unrecognized or empty.
func NormalizeVerifyLevel(raw LocalVerifyLevel) LocalVerifyLevel {
	switch strings.ToLower(strings.TrimSpace(string(raw))) {
	case "none", "draft", "off", "skip":
		return VerifyLevelNone
	case "safe", "safe_local":
		return VerifyLevelSafe
	case "full", "full_local":
		return VerifyLevelFull
	default:
		return VerifyLevelUnspecified
	}
}

type verifyLevelContextKey struct{}

// WithVerifyLevel returns a derived context carrying the effective verification level for a turn.
func WithVerifyLevel(ctx context.Context, level LocalVerifyLevel) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	norm := NormalizeVerifyLevel(level)
	if norm == VerifyLevelUnspecified {
		norm = VerifyLevelSafe
	}
	return context.WithValue(ctx, verifyLevelContextKey{}, norm)
}

// ContextVerifyLevel returns the explicit LocalVerifyLevel stored on ctx and true if set,
// or (VerifyLevelUnspecified, false) when no explicit level was attached to ctx.
func ContextVerifyLevel(ctx context.Context) (LocalVerifyLevel, bool) {
	if ctx == nil {
		return VerifyLevelUnspecified, false
	}
	v, ok := ctx.Value(verifyLevelContextKey{}).(LocalVerifyLevel)
	if !ok {
		return VerifyLevelUnspecified, false
	}
	norm := NormalizeVerifyLevel(v)
	if norm == VerifyLevelUnspecified {
		return VerifyLevelUnspecified, false
	}
	return norm, true
}

// EffectiveVerifyLevel resolves the active verification level on ctx.
// When no explicit level is attached to ctx, direct programmatic callers default to VerifyLevelFull;
// session turns and scaffold transitions always attach the strict resolved space/root level via WithVerifyLevel.
func EffectiveVerifyLevel(ctx context.Context) LocalVerifyLevel {
	if lvl, ok := ContextVerifyLevel(ctx); ok {
		return lvl
	}
	return VerifyLevelFull
}

// VerifyCommand defines a single pre_verify, verify, or challenge command in YAML.
// By strict-by-default policy, SafeLocal defaults to false when omitted: a command runs
// in VerifyLevelSafe ONLY when explicitly marked `safe_local: true`.
type VerifyCommand struct {
	Cmd       string `yaml:"cmd" json:"cmd"`
	SafeLocal bool   `yaml:"safe_local,omitempty" json:"safe_local,omitempty"`
}

// CommandsFromStrings converts plain command strings into VerifyCommand values
// (used inside isolated container verification RPCs where commands have already been filtered).
func CommandsFromStrings(raw []string) []VerifyCommand {
	if len(raw) == 0 {
		return nil
	}
	out := make([]VerifyCommand, 0, len(raw))
	for _, s := range raw {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			out = append(out, VerifyCommand{Cmd: trimmed, SafeLocal: true})
		}
	}
	return out
}

// FilterVerifyCommands partitions cmds into runnable and skipped command strings for level:
//   - VerifyLevelNone: all non-empty commands are skipped.
//   - VerifyLevelSafe (or unspecified): only commands with SafeLocal == true are runnable.
//   - VerifyLevelFull: all non-empty commands are runnable.
func FilterVerifyCommands(cmds []VerifyCommand, level LocalVerifyLevel) (runnable []string, skipped []string) {
	effective := NormalizeVerifyLevel(level)
	if effective == VerifyLevelUnspecified {
		effective = VerifyLevelSafe
	}

	for _, entry := range cmds {
		trimmed := strings.TrimSpace(entry.Cmd)
		if trimmed == "" {
			continue
		}
		switch effective {
		case VerifyLevelNone:
			skipped = append(skipped, trimmed)
		case VerifyLevelSafe:
			if entry.SafeLocal {
				runnable = append(runnable, trimmed)
			} else {
				skipped = append(skipped, trimmed)
			}
		case VerifyLevelFull:
			runnable = append(runnable, trimmed)
		}
	}
	return runnable, skipped
}

// SplitCommandFields splits a shell-free command string into argv tokens while preserving
// single-quoted, double-quoted, and backslash-escaped arguments.
func SplitCommandFields(cmdStr string) []string {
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