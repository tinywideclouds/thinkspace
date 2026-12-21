package tools_test

import "github.com/tinywideclouds.com/thinkspace/internal/telemetry"

type mockTransitionGate struct {
	confirmResult bool
}

func (m *mockTransitionGate) ConfirmTransition(string, string) bool {
	return m.confirmResult
}

type mockToolEmitter struct {
	channels []string
	events   []telemetry.Event
}

func (m *mockToolEmitter) Emit(channel string, event telemetry.Event) {
	m.channels = append(m.channels, channel)
	m.events = append(m.events, event)
}
