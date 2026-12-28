package docker_test

import (
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tinywideclouds.com/docker/pkg/docker"
)

type recordedStatus struct {
	eventType string
	message   string
}

type recordingCallback struct {
	mu     sync.Mutex
	events []recordedStatus
}

func (r *recordingCallback) callback(eventType string, message string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, recordedStatus{
		eventType: eventType,
		message:   message,
	})
}

func (r *recordingCallback) snapshot() []recordedStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]recordedStatus, len(r.events))
	copy(out, r.events)
	return out
}

func TestProgressReporter_ThrottlingAndStreamParsing(t *testing.T) {
	rec := &recordingCallback{}
	rep := docker.NewProgressReporter(rec.callback, 80*time.Millisecond)

	// Rapid duplicate messages within throttle window should emit once
	rep.EmitStatus("container_progress", "Pulling layer...", false)
	rep.EmitStatus("container_progress", "Pulling layer...", false)
	if got := len(rec.snapshot()); got != 1 {
		t.Fatalf("expected throttled duplicate message to emit once, got %d", got)
	}

	time.Sleep(90 * time.Millisecond)
	rep.EmitStatus("container_progress", "Pulling layer... 50%", false)
	if got := len(rec.snapshot()); got != 2 {
		t.Fatalf("expected message after interval to emit, got %d", got)
	}

	streamJSON := strings.Join([]string{
		`{"status":"Downloading","id":"layer1","progressDetail":{"current":50,"total":100}}`,
		`{"status":"Pull complete","id":"layer1"}`,
	}, "\n")
	if err := rep.ConsumeStream(io.NopCloser(strings.NewReader(streamJSON)), "example/golang-plugin:latest", "pull"); err != nil {
		t.Fatalf("ConsumeStream failed: %v", err)
	}

	all := rec.snapshot()
	foundPct := false
	foundComplete := false
	for _, ev := range all {
		if strings.Contains(ev.message, "(50%)") {
			foundPct = true
		}
		if strings.Contains(ev.message, "Pull complete") {
			foundComplete = true
		}
	}
	if !foundPct || !foundComplete {
		t.Errorf("expected percentage and completion frames in status events, got %+v", all)
	}
}