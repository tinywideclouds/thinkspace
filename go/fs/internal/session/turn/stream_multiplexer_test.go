package turn_test

import (
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

type stubMuxSink struct {
	chunks []thinkspace.NodeChunk
	nodes  []thinkgraph.Node
	ch     chan thinkspace.NodeChunk
}

func (s *stubMuxSink) OnTextChunk(chunk thinkspace.NodeChunk) {
	s.chunks = append(s.chunks, chunk)
}

func (s *stubMuxSink) StreamGraphEvent(_ *thinkgraph.ChatAddress, node thinkgraph.Node) {
	s.nodes = append(s.nodes, node)
}

func (s *stubMuxSink) GetChunkChannel() chan<- thinkspace.NodeChunk {
	return s.ch
}

func TestStreamMultiplexer_BuffersAndConditionallyStreams(t *testing.T) {
	ch := make(chan thinkspace.NodeChunk, 1)
	sink := &stubMuxSink{ch: ch}
	nodeID := uuid.NewV7()

	silentMux := turn.NewStreamMultiplexer(sink, false)
	silentMux.OnTextChunk(thinkspace.NodeChunk{NodeID: nodeID, Text: "patch-json"})
	silentMux.StreamGraphEvent(&thinkgraph.ChatAddress{}, thinkgraph.Node{Event: thinkgraph.NewEvent(thinkgraph.EventModel, "node")})

	if silentMux.Text() != "patch-json" || silentMux.Len() != 10 {
		t.Errorf("expected buffer 'patch-json', got %q", silentMux.Text())
	}
	if len(sink.chunks) != 0 {
		t.Errorf("expected silent multiplexer not to forward text chunks, got %d", len(sink.chunks))
	}
	if len(sink.nodes) != 1 {
		t.Errorf("expected graph event to still forward, got %d", len(sink.nodes))
	}
	if silentMux.GetChunkChannel() != ch {
		t.Errorf("expected GetChunkChannel to delegate to underlying sink")
	}

	liveMux := turn.NewStreamMultiplexer(sink, true)
	liveMux.OnTextChunk(thinkspace.NodeChunk{NodeID: nodeID, Text: "visible"})
	if len(sink.chunks) != 1 || sink.chunks[0].Text != "visible" {
		t.Errorf("expected live multiplexer to forward text chunk, got %+v", sink.chunks)
	}
}
