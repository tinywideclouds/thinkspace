package telemetry

import (
	"log/slog"
	"sync"
	"time"

	"uuid"
)

// Payload defines a domain-specific telemetry payload that can summarize itself
// for structured logging and UI fallback displays.
type Payload interface {
	Summary() string
}

// Event is the universal structured event for all background observability.
type Event struct {
	ID        uuid.UUID
	Type      string
	Timestamp time.Time
	Message   string
	Summary   string
	Payload   Payload
}

// Emitter provides a decoupled Pub/Sub pipeline for orchestrators
// to stream their state back to the application layer.
type Emitter interface {
	Emit(channel string, event Event)
}

// MultiEmitter broadcasts a single event to multiple underlying emitters sequentially.
type MultiEmitter []Emitter

func (m MultiEmitter) Emit(channel string, event Event) {
	for _, e := range m {
		if e != nil {
			e.Emit(channel, event)
		}
	}
}

// AsyncEmitter wraps an underlying Emitter with a non-blocking channel to prevent
// I/O log contention from stalling orchestrator routines.
type AsyncEmitter struct {
	mu     sync.RWMutex
	closed bool
	target Emitter
	ch     chan asyncPayload
	done   chan struct{}
}

type asyncPayload struct {
	channel string
	event   Event
}

func NewAsyncEmitter(target Emitter, bufferSize int) *AsyncEmitter {
	if bufferSize <= 0 {
		bufferSize = 1000
	}
	ae := &AsyncEmitter{
		target: target,
		ch:     make(chan asyncPayload, bufferSize),
		done:   make(chan struct{}),
	}
	go ae.worker()
	return ae
}

func (a *AsyncEmitter) worker() {
	defer close(a.done)
	for payload := range a.ch {
		if a.target != nil {
			a.target.Emit(payload.channel, payload.event)
		}
	}
}

func (a *AsyncEmitter) Emit(channel string, event Event) {
	if a == nil {
		return
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.closed {
		return
	}
	select {
	case a.ch <- asyncPayload{channel: channel, event: event}:
	default:
		// Drop rather than stalling the agent's cognition cycle if buffer is full.
	}
}

// Close stops accepting new events, drains all buffered telemetry events, and terminates the worker goroutine.
func (a *AsyncEmitter) Close() error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		<-a.done
		return nil
	}
	a.closed = true
	close(a.ch)
	a.mu.Unlock()

	<-a.done
	return nil
}

// SlogEmitter translates structured telemetry events into terminal/system logs.
type SlogEmitter struct {
	logger *slog.Logger
}

func NewSlogEmitter(logger *slog.Logger) *SlogEmitter {
	return &SlogEmitter{logger: logger}
}

func (s *SlogEmitter) Emit(channel string, event Event) {
	logger := s.logger
	if logger == nil {
		logger = slog.Default()
	}

	log := logger.With(
		"channel", channel,
		"event_id", event.ID.String(),
		"event_type", event.Type,
	)

	summary := event.Summary
	if summary == "" && event.Payload != nil {
		summary = event.Payload.Summary()
	}

	if summary != "" {
		log = log.With("summary", summary)
	}

	if event.Type == "error" || event.Type == "flow_error" {
		log.Warn(event.Message)
	} else {
		log.Info(event.Message)
	}
}
