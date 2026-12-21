package thinkgraph

import (
	"fmt"
	"strings"
	"uuid"
)

type GraphPrefix string

const (
	PrefixChat    GraphPrefix = "c"
	PrefixAside   GraphPrefix = "a"
	PrefixFlow    GraphPrefix = "f"
	PrefixEpic    GraphPrefix = "e"
	PrefixFeature GraphPrefix = "ft"
	PrefixSystem  GraphPrefix = "s"
)

const (
	MainSubGraphName    = "main"
	MainForkPrefix      = "main-"
	SystemSubGraphName  = "system"
	AsideSubGraphPrefix = "aside-"
	FlowSubGraphPrefix  = "flow-"
	EpicSubGraphPrefix  = "epic-"
)

// IsMainTrack reports whether a subgraph name is a primary conversation track ("main" or "main-<shortid>").
func IsMainTrack(name string) bool {
	trimmed := strings.TrimSpace(name)
	return trimmed == "" || trimmed == MainSubGraphName || strings.HasPrefix(trimmed, MainForkPrefix)
}

// MainForkSubGraphName formats the canonical primary conversation track name for a forked chat UUID.
func MainForkSubGraphName(id uuid.UUID) string {
	s := id.String()
	if len(s) >= 8 {
		return MainForkPrefix + s[:8]
	}
	return MainForkPrefix + s
}

// IsAsideSubGraph reports whether a subgraph name belongs to a concurrent Aside conversation lane.
func IsAsideSubGraph(name string) bool {
	return strings.HasPrefix(strings.TrimSpace(name), AsideSubGraphPrefix)
}

// AsideSubGraphName formats the canonical subgraph name for an aside UUID.
func AsideSubGraphName(id uuid.UUID) string {
	return AsideSubGraphPrefix + id.String()
}

// IsFlowSubGraph reports whether a subgraph name belongs to an isolated flow execution.
func IsFlowSubGraph(name string) bool {
	return strings.HasPrefix(name, FlowSubGraphPrefix)
}

// FlowSubGraphName formats the canonical subgraph name for a flow UUID.
func FlowSubGraphName(id uuid.UUID) string {
	return FlowSubGraphPrefix + id.String()
}

// IsEpicSubGraph reports whether a subgraph name belongs to an isolated epic execution.
func IsEpicSubGraph(name string) bool {
	return strings.HasPrefix(name, EpicSubGraphPrefix)
}

// EpicSubGraphName formats the canonical subgraph name for an epic UUID.
func EpicSubGraphName(id uuid.UUID) string {
	return EpicSubGraphPrefix + id.String()
}

// GraphID strongly types our DAG identities while retaining native UUID v7 sorting and operations.
type GraphID struct {
	Prefix GraphPrefix
	UUID   uuid.UUID
}

// NewGraphID generates a time-ordered v7 UUID under a specific domain prefix.
func NewGraphID(prefix GraphPrefix) GraphID {
	return GraphID{
		Prefix: prefix,
		UUID:   uuid.NewV7(),
	}
}

// ParseGraphID safely reconstructs a GraphID from its string representation.
func ParseGraphID(s string) (GraphID, error) {
	parts := strings.SplitN(s, ":", 2)
	if len(parts) != 2 || parts[0] == "" {
		return GraphID{}, fmt.Errorf("invalid GraphID format: missing prefix delimiter")
	}

	parsedUUID, err := uuid.Parse(parts[1])
	if err != nil {
		return GraphID{}, fmt.Errorf("invalid UUID payload in GraphID: %w", err)
	}

	return GraphID{
		Prefix: GraphPrefix(parts[0]),
		UUID:   parsedUUID,
	}, nil
}

// String implements the fmt.Stringer interface (e.g., "s:018e6b...").
func (g GraphID) String() string {
	if g.IsZero() {
		return ""
	}
	return fmt.Sprintf("%s:%s", g.Prefix, g.UUID.String())
}

// IsZero allows for easy empty-state checking.
func (g GraphID) IsZero() bool {
	var empty uuid.UUID
	return g.UUID == empty
}

func (g GraphID) MarshalText() ([]byte, error) {
	if g.IsZero() {
		return nil, nil
	}
	return []byte(g.String()), nil
}

func (g *GraphID) UnmarshalText(data []byte) error {
	if len(data) == 0 || string(data) == ":00000000-0000-0000-0000-000000000000" {
		*g = GraphID{}
		return nil
	}
	parsed, err := ParseGraphID(string(data))
	if err != nil {
		return err
	}
	*g = parsed
	return nil
}
