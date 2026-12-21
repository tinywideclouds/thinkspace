package docker_test

import (
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/docker"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
)

type recordingEmitter struct {
	mu     sync.Mutex
	events []telemetry.Event
}

func (e *recordingEmitter) Emit(_ string, ev telemetry.Event) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.events = append(e.events, ev)
}

func (e *recordingEmitter) snapshot() []telemetry.Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]telemetry.Event, len(e.events))
	copy(out, e.events)
	return out
}

func TestProgressReporter_ThrottlingAndStreamParsing(t *testing.T) {
	em := &recordingEmitter{}
	rep := docker.NewProgressReporter(em, 80*time.Millisecond)

	// Rapid duplicate messages within throttle window should emit once
	rep.EmitStatus("container_progress", "Pulling layer...", false)
	rep.EmitStatus("container_progress", "Pulling layer...", false)
	if got := len(em.snapshot()); got != 1 {
		t.Fatalf("expected throttled duplicate message to emit once, got %d", got)
	}

	time.Sleep(90 * time.Millisecond)
	rep.EmitStatus("container_progress", "Pulling layer... 50%", false)
	if got := len(em.snapshot()); got != 2 {
		t.Fatalf("expected message after interval to emit, got %d", got)
	}

	streamJSON := strings.Join([]string{
		`{"status":"Downloading","id":"layer1","progressDetail":{"current":50,"total":100}}`,
		`{"status":"Pull complete","id":"layer1"}`,
	}, "\n")
	if err := rep.ConsumeStream(io.NopCloser(strings.NewReader(streamJSON)), "thinkspace/golang-plugin:latest", "pull"); err != nil {
		t.Fatalf("ConsumeStream failed: %v", err)
	}

	all := em.snapshot()
	foundPct := false
	foundComplete := false
	for _, ev := range all {
		if strings.Contains(ev.Message, "(50%)") {
			foundPct = true
		}
		if strings.Contains(ev.Message, "Pull complete") {
			foundComplete = true
		}
	}
	if !foundPct || !foundComplete {
		t.Errorf("expected percentage and completion frames in telemetry events, got %+v", all)
	}
}
