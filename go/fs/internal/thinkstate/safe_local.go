package thinkstate

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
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

type yamlVerifyCommandItem struct {
	Cmd         string `yaml:"cmd"`
	Command     string `yaml:"command,omitempty"`
	UnsafeLocal bool   `yaml:"unsafe_local,omitempty"`
}

func decodeVerifyCommandListNode(seqNode *yaml.Node) (cmds []string, unsafeSet map[string]bool, err error) {
	if seqNode == nil || seqNode.Kind == 0 {
		return nil, nil, nil
	}
	if seqNode.Kind != yaml.SequenceNode {
		return nil, nil, fmt.Errorf("expected YAML sequence of commands, got node kind %d", seqNode.Kind)
	}

	for idx, elem := range seqNode.Content {
		switch elem.Kind {
		case yaml.ScalarNode:
			var raw string
			if decErr := elem.Decode(&raw); decErr != nil {
				return nil, nil, fmt.Errorf("decoding command[%d]: %w", idx, decErr)
			}
			trimmed := strings.TrimSpace(raw)
			if trimmed != "" {
				cmds = append(cmds, trimmed)
			}

		case yaml.MappingNode:
			var obj yamlVerifyCommandItem
			if decErr := elem.Decode(&obj); decErr != nil {
				return nil, nil, fmt.Errorf("decoding command object[%d]: %w", idx, decErr)
			}
			chosen := strings.TrimSpace(obj.Cmd)
			if chosen == "" {
				chosen = strings.TrimSpace(obj.Command)
			}
			if chosen == "" {
				return nil, nil, fmt.Errorf("command object[%d] requires a non-empty 'cmd' field", idx)
			}
			cmds = append(cmds, chosen)
			if obj.UnsafeLocal {
				if unsafeSet == nil {
					unsafeSet = make(map[string]bool)
				}
				unsafeSet[chosen] = true
			}

		default:
			return nil, nil, fmt.Errorf("command[%d] must be a string or {cmd, unsafe_local} mapping", idx)
		}
	}

	return cmds, unsafeSet, nil
}

func encodeVerifyCommandList(cmds []string, unsafeSet map[string]bool) []any {
	if len(cmds) == 0 {
		return nil
	}
	out := make([]any, 0, len(cmds))
	for _, c := range cmds {
		if unsafeSet[c] {
			out = append(out, yamlVerifyCommandItem{
				Cmd:         c,
				UnsafeLocal: true,
			})
		} else {
			out = append(out, c)
		}
	}
	return out
}

// FilterCommandsForSafeLocal partitions commands into runnable and skipped slices according to safeLocal.
func FilterCommandsForSafeLocal(cmds []string, unsafeSet map[string]bool, safeLocal bool) (runnable []string, skipped []string) {
	if !safeLocal || len(unsafeSet) == 0 {
		return slices.Clone(cmds), nil
	}
	for _, c := range cmds {
		if unsafeSet[c] {
			skipped = append(skipped, c)
		} else {
			runnable = append(runnable, c)
		}
	}
	return runnable, skipped
}
