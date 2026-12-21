package api

import (
	"fmt"
	"io"
	"net/http"
)

const maxProtoRequestBytes = 4 * 1024 * 1024

func readRequestBody(r *http.Request) ([]byte, error) {
	if r == nil || r.Body == nil {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxProtoRequestBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxProtoRequestBytes {
		return nil, fmt.Errorf("request body exceeds %d bytes limit", maxProtoRequestBytes)
	}
	return data, nil
}

func writeProtoJSON(w http.ResponseWriter, statusCode int, payload []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_, _ = w.Write(payload)
}
