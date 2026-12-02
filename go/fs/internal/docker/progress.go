package docker

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
)

type progressDetail struct {
	Current int64 `json:"current"`
	Total   int64 `json:"total"`
}

type dockerProgressFrame struct {
	Status         string          `json:"status"`
	ID             string          `json:"id"`
	Progress       string          `json:"progress"`
	ProgressDetail *progressDetail `json:"progressDetail"`
	Error          string          `json:"error"`
}

// ProgressReporter emits throttled, human-readable Docker image/container lifecycle events
// to a telemetry.Emitter so the UI can display live pull/build status without flooding WebSockets.
type ProgressReporter struct {
	emitter     telemetry.Emitter
	channel     string
	minInterval time.Duration

	mu           sync.Mutex
	lastEmit     time.Time
	lastMsg      string
	lastStageKey string
}

func NewProgressReporter(emitter telemetry.Emitter, minInterval time.Duration) *ProgressReporter {
	if minInterval <= 0 {
		minInterval = 250 * time.Millisecond
	}
	return &ProgressReporter{
		emitter:     emitter,
		channel:     "system",
		minInterval: minInterval,
	}
}

func (r *ProgressReporter) EmitStatus(eventType string, message string, force bool) {
	r.emitWithStage(eventType, "", message, force)
}

func (r *ProgressReporter) emitWithStage(eventType string, stageKey string, message string, force bool) {
	if r == nil || r.emitter == nil {
		return
	}
	trimmed := strings.TrimSpace(message)
	if trimmed == "" {
		return
	}

	now := time.Now()
	r.mu.Lock()
	if !force && trimmed == r.lastMsg {
		r.mu.Unlock()
		return
	}
	stageChanged := stageKey != "" && stageKey != r.lastStageKey
	if !force && !stageChanged && !r.lastEmit.IsZero() && now.Sub(r.lastEmit) < r.minInterval {
		r.mu.Unlock()
		return
	}
	r.lastEmit = now
	r.lastMsg = trimmed
	if stageKey != "" {
		r.lastStageKey = stageKey
	}
	r.mu.Unlock()

	r.emitter.Emit(r.channel, telemetry.Event{
		ID:        uuid.NewV7(),
		Type:      eventType,
		Timestamp: now,
		Message:   trimmed,
		Summary:   trimmed,
	})
}

func formatProgressFrame(imageRef string, action string, frame dockerProgressFrame) string {
	status := strings.TrimSpace(frame.Status)
	if status == "" {
		return ""
	}
	prefix := fmt.Sprintf("[%s %s]", action, imageRef)
	if frame.ID != "" {
		prefix = fmt.Sprintf("%s (%s)", prefix, frame.ID)
	}
	if frame.ProgressDetail != nil && frame.ProgressDetail.Total > 0 {
		pct := (frame.ProgressDetail.Current * 100) / frame.ProgressDetail.Total
		if pct < 0 {
			pct = 0
		}
		if pct > 100 {
			pct = 100
		}
		return fmt.Sprintf("%s: %s (%d%%)", prefix, status, pct)
	}
	return fmt.Sprintf("%s: %s", prefix, status)
}

// ConsumeStream reads Docker daemon JSON status lines from stream, emits throttled progress
// updates, and returns an error if the daemon reports a stream error or read failure.
func (r *ProgressReporter) ConsumeStream(stream io.ReadCloser, imageRef string, action string) error {
	if stream == nil {
		return nil
	}
	defer func() { _ = stream.Close() }()

	scanner := bufio.NewScanner(stream)
	scanner.Buffer(make([]byte, 32*1024), 4*1024*1024)

	var lastErr error
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var frame dockerProgressFrame
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			r.emitWithStage("container_progress", action+":raw", fmt.Sprintf("[%s %s]: %s", action, imageRef, line), false)
			continue
		}
		if strings.TrimSpace(frame.Error) != "" {
			lastErr = fmt.Errorf("docker %s failed for %s: %s", action, imageRef, strings.TrimSpace(frame.Error))
			continue
		}
		if msg := formatProgressFrame(imageRef, action, frame); msg != "" {
			stageKey := fmt.Sprintf("%s:%s:%s", action, frame.ID, strings.ToLower(strings.TrimSpace(frame.Status)))
			force := strings.Contains(strings.ToLower(frame.Status), "pull complete") ||
				strings.Contains(strings.ToLower(frame.Status), "download complete") ||
				strings.HasPrefix(strings.ToLower(frame.Status), "step ")
			r.emitWithStage("container_progress", stageKey, msg, force)
		}
	}

	if scanErr := scanner.Err(); scanErr != nil && lastErr == nil {
		lastErr = fmt.Errorf("reading docker %s stream for %s: %w", action, imageRef, scanErr)
	}
	return lastErr
}
