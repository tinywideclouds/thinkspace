package thinkstate

import (
	"context"
	"strings"
)

type safeLocalContextKey struct{}

// WithSafeLocal returns a derived context carrying the space's SafeLocal execution posture.
// When enabled == true, verifiers and toolchains skip operations flagged with unsafe_local: true.
func WithSafeLocal(ctx context.Context, enabled bool) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, safeLocalContextKey{}, enabled)
}

// IsSafeLocal reports whether ctx enforces Safe Local execution (skipping unsafe_local: true commands).
func IsSafeLocal(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, ok := ctx.Value(safeLocalContextKey{}).(bool)
	return ok && v
}

// VerifyCommand defines a single pre-verify, verify, or challenge command in YAML,
// optionally tagged with UnsafeLocal when the operation executes untrusted code, builds, or downloads
// and should be skipped in Safe Local mode.
type VerifyCommand struct {
	Cmd         string `yaml:"cmd" json:"cmd"`
	UnsafeLocal bool   `yaml:"unsafe_local,omitempty" json:"unsafe_local,omitempty"`
}

// CommandsFromStrings converts plain command strings into safe-by-default VerifyCommand values.
func CommandsFromStrings(raw []string) []VerifyCommand {
	if len(raw) == 0 {
		return nil
	}
	out := make([]VerifyCommand, 0, len(raw))
	for _, s := range raw {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			out = append(out, VerifyCommand{Cmd: trimmed})
		}
	}
	return out
}

// FilterVerifyCommands returns runnable command strings, skipping UnsafeLocal entries when safeLocal is true.
func FilterVerifyCommands(cmds []VerifyCommand, safeLocal bool) (runnable []string, skipped []string) {
	for _, entry := range cmds {
		trimmed := strings.TrimSpace(entry.Cmd)
		if trimmed == "" {
			continue
		}
		if safeLocal && entry.UnsafeLocal {
			skipped = append(skipped, trimmed)
		} else {
			runnable = append(runnable, trimmed)
		}
	}
	return runnable, skipped
}
