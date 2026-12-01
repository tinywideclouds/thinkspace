package turn

import (
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

// StreamMultiplexer buffers generated text for internal subgraph turns while forwarding
// persisted graph nodes so subgraph views stay live without leaking raw patches into the chat stream.
type StreamMultiplexer struct {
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
	return m.buffer.String()
}

func (m *StreamMultiplexer) Len() int {
	return m.buffer.Len()
}

func (m *StreamMultiplexer) OnTextChunk(chunk thinkspace.NodeChunk) {
	m.buffer.WriteString(chunk.Text)
	if m.streamTextChunks && m.sink != nil {
		m.sink.OnTextChunk(chunk)
	}
}

func (m *StreamMultiplexer) StreamGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node) {
	if m.sink != nil {
		m.sink.StreamGraphEvent(address, node)
	}
}

func (m *StreamMultiplexer) GetChunkChannel() chan<- thinkspace.NodeChunk {
	if m.sink != nil {
		return m.sink.GetChunkChannel()
	}
	return nil
}
