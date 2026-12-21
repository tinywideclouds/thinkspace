package turn

import (
	"strings"
	"sync"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

// StreamMultiplexer buffers generated text for internal subgraph turns while forwarding
// persisted graph nodes so subgraph views stay live without leaking raw patches into the chat stream.
type StreamMultiplexer struct {
	mu               sync.Mutex
	buffer           strings.Builder
	sink             gate.EventSink
	streamTextChunks bool
}

func NewStreamMultiplexer(sink gate.EventSink, streamTextChunks bool) *StreamMultiplexer {
	return &StreamMultiplexer{
		sink:             sink,
		streamTextChunks: streamTextChunks,
	}
}

func (m *StreamMultiplexer) Text() string {
	if m == nil {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.buffer.String()
}

func (m *StreamMultiplexer) Len() int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.buffer.Len()
}

func (m *StreamMultiplexer) StreamTextChunk(address *thinkgraph.ChatAddress, nodeID uuid.UUID, text string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.buffer.WriteString(text)
	forward := m.streamTextChunks && m.sink != nil
	sink := m.sink
	m.mu.Unlock()

	if forward {
		sink.StreamTextChunk(address, nodeID, text)
	}
}

func (m *StreamMultiplexer) StreamGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node) {
	if m != nil && m.sink != nil {
		m.sink.StreamGraphEvent(address, node)
	}
}
