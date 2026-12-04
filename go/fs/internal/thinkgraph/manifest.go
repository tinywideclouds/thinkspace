package thinkgraph

import "uuid"

type DigestMeta struct {
	ID               uuid.UUID   `json:"id"`
	Title            string      `json:"title,omitempty"`
	Summary          string      `json:"summary"`
	Tags             []string    `json:"tags,omitempty"`
	IsSticky         bool        `json:"is_sticky"`
	SummarizedEvents []uuid.UUID `json:"summarized_events,omitempty"`
	Tombstoned       bool        `json:"tombstoned"`
	Detached         bool        `json:"detached,omitempty"`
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
