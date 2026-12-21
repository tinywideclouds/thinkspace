package turn_test

import (
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

type recordedTextChunk struct {
	address *thinkgraph.ChatAddress
	nodeID  uuid.UUID
	text    string
}

type stubMuxSink struct {
	chunks []recordedTextChunk
	nodes  []thinkgraph.Node
}

func (s *stubMuxSink) StreamTextChunk(address *thinkgraph.ChatAddress, nodeID uuid.UUID, text string) {
	s.chunks = append(s.chunks, recordedTextChunk{address: address, nodeID: nodeID, text: text})
}

func (s *stubMuxSink) StreamGraphEvent(_ *thinkgraph.ChatAddress, node thinkgraph.Node) {
	s.nodes = append(s.nodes, node)
}

func TestStreamMultiplexer_BuffersAndConditionallyStreams(t *testing.T) {
	sink := &stubMuxSink{}
	nodeID := uuid.NewV7()
	addr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-1",
		SubGraph:  thinkgraph.SubGraph{Name: "aside-1"},
	}

	silentMux := turn.NewStreamMultiplexer(sink, false)
	silentMux.StreamTextChunk(addr, nodeID, "patch-json")
	silentMux.StreamGraphEvent(addr, thinkgraph.Node{Event: thinkgraph.NewEvent(thinkgraph.EventModel, "node")})

	if silentMux.Text() != "patch-json" || silentMux.Len() != 10 {
		t.Errorf("expected buffer 'patch-json', got %q", silentMux.Text())
	}
	if len(sink.chunks) != 0 {
		t.Errorf("expected silent multiplexer not to forward text chunks, got %d", len(sink.chunks))
	}
	if len(sink.nodes) != 1 {
		t.Errorf("expected graph event to still forward, got %d", len(sink.nodes))
	}

	liveMux := turn.NewStreamMultiplexer(sink, true)
	liveMux.StreamTextChunk(addr, nodeID, "visible")
	if len(sink.chunks) != 1 || sink.chunks[0].text != "visible" || sink.chunks[0].address != addr || sink.chunks[0].nodeID != nodeID {
		t.Errorf("expected live multiplexer to forward addressed text chunk, got %+v", sink.chunks)
	}
}
