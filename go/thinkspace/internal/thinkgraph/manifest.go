package thinkgraph

import (
	"strings"

	"uuid"
)

type DigestKind string

const (
	DigestKindMain  DigestKind = "main"
	DigestKindAside DigestKind = "aside"
)

func NormalizeDigestKind(raw DigestKind) DigestKind {
	switch DigestKind(strings.ToLower(strings.TrimSpace(string(raw)))) {
	case DigestKindAside:
		return DigestKindAside
	default:
		return DigestKindMain
	}
}

type DigestMeta struct {
	ID               uuid.UUID   `json:"id"`
	Kind             DigestKind  `json:"kind,omitempty"`
	Title            string      `json:"title,omitempty"`
	Summary          string      `json:"summary"`
	Tags             []string    `json:"tags,omitempty"`
	IsSticky         bool        `json:"is_sticky"`
	SummarizedEvents []uuid.UUID `json:"summarized_events,omitempty"`
	Tombstoned       bool        `json:"tombstoned"`
	Detached         bool        `json:"detached,omitempty"`
}

func (d DigestMeta) EffectiveKind() DigestKind {
	return NormalizeDigestKind(d.Kind)
}

func (d DigestMeta) IsAside() bool {
	return d.EffectiveKind() == DigestKindAside
}

func (d DigestMeta) IsTombstoned() bool {
	return d.Tombstoned || d.Detached
}

type SpaceContext struct {
	ID         uuid.UUID `json:"id"`
	Content    string    `json:"content"`
	Tags       []string  `json:"tags,omitempty"`
	Tombstoned bool      `json:"tombstoned"`
	Detached   bool      `json:"detached,omitempty"`
}

func (s SpaceContext) IsTombstoned() bool {
	return s.Tombstoned || s.Detached
}

type ChatManifest struct {
	Digests       map[uuid.UUID]DigestMeta
	SpaceContexts map[uuid.UUID]SpaceContext
}

func NewChatManifest() *ChatManifest {
	return &ChatManifest{
		Digests:       make(map[uuid.UUID]DigestMeta),
		SpaceContexts: make(map[uuid.UUID]SpaceContext),
	}
}

// LensResult represents a targeted vertical slice through the read model.
type LensResult struct {
	Nodes         []Node
	Digests       []DigestMeta
	SpaceContexts []SpaceContext
}

// SummarizedMainEventSet returns the set of event UUIDs already compressed into active
// (non-tombstoned, non-aside) main-track digests.
func SummarizedMainEventSet(digests []DigestMeta) map[uuid.UUID]bool {
	if len(digests) == 0 {
		return nil
	}
	var set map[uuid.UUID]bool
	for _, d := range digests {
		if d.IsTombstoned() || d.IsAside() {
			continue
		}
		for _, evID := range d.SummarizedEvents {
			if evID == uuid.Nil() {
				continue
			}
			if set == nil {
				set = make(map[uuid.UUID]bool)
			}
			set[evID] = true
		}
	}
	return set
}