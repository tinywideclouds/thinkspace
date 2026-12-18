package viewhttp

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/tinywideclouds.com/badgerview/internal/engine"
)

type StoresResponse struct {
	Stores []engine.StoreSummary `json:"stores"`
}

func NewHandler(reg *engine.Registry) http.Handler {
	mux := http.NewServeMux()
	registerRoutes(mux, reg)
	return mux
}

func registerRoutes(mux *http.ServeMux, reg *engine.Registry) {
	for _, path := range []string{"/v1/stores", "/v1/tree", "/v1/entries", "/v1/entry", "/v1/graph"} {
		mux.HandleFunc("OPTIONS "+path, func(w http.ResponseWriter, _ *http.Request) {
			setCORSHeaders(w)
			w.WriteHeader(http.StatusNoContent)
		})
	}

	mux.HandleFunc("GET /v1/stores", func(w http.ResponseWriter, _ *http.Request) {
		setCORSHeaders(w)
		if reg == nil {
			http.Error(w, "badgerview registry is not initialized", http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, StoresResponse{Stores: reg.ListStores()})
	})

	mux.HandleFunc("GET /v1/tree", func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		if reg == nil {
			http.Error(w, "badgerview registry is not initialized", http.StatusServiceUnavailable)
			return
		}
		q := r.URL.Query()
		res, err := reg.ExploreTree(
			r.Context(),
			q.Get("store"),
			q.Get("prefix"),
			q.Get("delimiter"),
		)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, res)
	})

	mux.HandleFunc("GET /v1/entries", func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		if reg == nil {
			http.Error(w, "badgerview registry is not initialized", http.StatusServiceUnavailable)
			return
		}
		q := r.URL.Query()
		limit := parseIntQuery(q.Get("limit"), 0)
		reverse := parseBoolQuery(q.Get("reverse"), false)
		includeValues := parseBoolQuery(q.Get("values"), true)

		page, err := reg.ListEntries(
			r.Context(),
			q.Get("store"),
			q.Get("prefix"),
			q.Get("filter"),
			q.Get("cursor"),
			limit,
			reverse,
			includeValues,
		)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, page)
	})

	mux.HandleFunc("GET /v1/entry", func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		if reg == nil {
			http.Error(w, "badgerview registry is not initialized", http.StatusServiceUnavailable)
			return
		}
		q := r.URL.Query()
		key := q.Get("key")
		if key == "" {
			http.Error(w, "key query parameter is required", http.StatusBadRequest)
			return
		}
		rec, err := reg.GetEntry(r.Context(), q.Get("store"), key)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, rec)
	})

	mux.HandleFunc("GET /v1/graph", func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		if reg == nil {
			http.Error(w, "badgerview registry is not initialized", http.StatusServiceUnavailable)
			return
		}
		q := r.URL.Query()
		snap, err := reg.BuildGraph(r.Context(), q.Get("store"), engine.GraphQuery{
			Prefix:         q.Get("prefix"),
			Filter:         q.Get("filter"),
			SeedKey:        q.Get("seed"),
			Hops:           parseIntQuery(q.Get("hops"), 1),
			Limit:          parseIntQuery(q.Get("limit"), 0),
			IncludeIndexes: parseBoolQuery(q.Get("include_indexes"), false),
		})
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, snap)
	})
}

func parseIntQuery(raw string, fallback int) int {
	if trimmed := strings.TrimSpace(raw); trimmed != "" {
		if n, err := strconv.Atoi(trimmed); err == nil {
			return n
		}
	}
	return fallback
}

func parseBoolQuery(raw string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes":
		return true
	case "0", "false", "no":
		return false
	default:
		return fallback
	}
}

func writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, engine.ErrStoreNotFound), errors.Is(err, engine.ErrKeyNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	default:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func writeJSON(w http.ResponseWriter, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(payload)
}

func setCORSHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Accept, Content-Type")
}
