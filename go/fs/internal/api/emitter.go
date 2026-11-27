package api

import (
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
)

type WebSocketEmitter struct {
	sendFn func([]byte)
}

func NewConnectionEmitter(cm *ConnectionManager) *WebSocketEmitter {
	return &WebSocketEmitter{
		sendFn: func(data []byte) {
			if cm != nil {
				cm.SendBytes(data)
			}
		},
	}
}

func (w *WebSocketEmitter) Emit(channel string, event telemetry.Event) {
	if w == nil || w.sendFn == nil {
		return
	}
	bytes, err := facade.MarshalTelemetryEvent(channel, event)
	if err == nil {
		w.sendFn(bytes)
	}
}
