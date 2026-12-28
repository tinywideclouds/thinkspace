package searchhttp

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/tinywideclouds.com/fileindex/internal/index"
)

// SearchResponse is the JSON envelope returned by GET /v1/search.
type SearchResponse struct {
	Scope       string             `json:"scope,omitempty"`
	Query       string             `json:"query"`
	Suggestions []index.Suggestion `json:"suggestions"`
}

// RelatedResponse is the JSON envelope returned by GET /v1/related.
type RelatedResponse struct {
	Scope   string              `json:"scope"`
	Target  string              `json:"target"`
	Related []index.RelatedFile `json:"related"`
}

// NewHandler builds an HTTP handler serving GET /v1/search, GET /v1/related, and POST /v1/sync.
func NewHandler(catalog index.Catalog) http.Handler {
	mux := http.NewServeMux()
	RegisterRoutes(mux, "/v1/search", catalog)
	RegisterRelatedRoute(mux, "/v1/related", catalog)
	RegisterSyncRoute(mux, "/v1/sync", catalog)
	return mux
}

// RegisterRoutes mounts the GET & OPTIONS search endpoint at pattern on an existing ServeMux.
func RegisterRoutes(mux *http.ServeMux, pattern string, catalog index.Catalog) {
	if mux == nil {
		return
	}
	cleanPattern := strings.TrimSpace(pattern)
	if cleanPattern == "" {
		cleanPattern = "/v1/search"
	}

	mux.HandleFunc("OPTIONS "+cleanPattern, func(w http.ResponseWriter, _ *http.Request) {
		setCORSHeaders(w)
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("GET "+cleanPattern, func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		if catalog == nil {
			http.Error(w, "fileindex catalog is not initialized", http.StatusServiceUnavailable)
			return
		}

		q := r.URL.Query()
		scope := strings.TrimSpace(q.Get("scope"))
		rawQuery := q.Get("q")

		if scope != "" {
			_, _ = catalog.EnsureSynced(r.Context(), scope)
		}

		limit := index.DefaultLimit
		if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
			if parsed, err := strconv.Atoi(rawLimit); err == nil && parsed > 0 {
				limit = parsed
			}
		}

		results, err := catalog.Search(r.Context(), scope, rawQuery, limit)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(SearchResponse{
			Scope:       scope,
			Query:       rawQuery,
			Suggestions: results,
		})
	})
}

// RegisterRelatedRoute mounts GET /v1/related?scope=...&target=... for Information AST neighborhood queries.
func RegisterRelatedRoute(mux *http.ServeMux, pattern string, catalog index.Catalog) {
	if mux == nil {
		return
	}
	cleanPattern := strings.TrimSpace(pattern)
	if cleanPattern == "" {
		cleanPattern = "/v1/related"
	}

	mux.HandleFunc("OPTIONS "+cleanPattern, func(w http.ResponseWriter, _ *http.Request) {
		setCORSHeaders(w)
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("GET "+cleanPattern, func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		if catalog == nil {
			http.Error(w, "fileindex catalog is not initialized", http.StatusServiceUnavailable)
			return
		}

		q := r.URL.Query()
		scope := strings.TrimSpace(q.Get("scope"))
		target := strings.TrimSpace(q.Get("target"))
		if scope == "" || target == "" {
			http.Error(w, "scope and target query parameters are required", http.StatusBadRequest)
			return
		}

		_, _ = catalog.EnsureSynced(r.Context(), scope)

		limit := index.DefaultLimit
		if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
			if parsed, err := strconv.Atoi(rawLimit); err == nil && parsed > 0 {
				limit = parsed
			}
		}

		related, err := catalog.Related(r.Context(), scope, target, limit)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(RelatedResponse{
			Scope:   scope,
			Target:  target,
			Related: related,
		})
	})
}

// RegisterSyncRoute mounts POST /v1/sync?scope=... for explicit on-demand delta checks.
func RegisterSyncRoute(mux *http.ServeMux, pattern string, catalog index.Catalog) {
	if mux == nil {
		return
	}
	cleanPattern := strings.TrimSpace(pattern)
	if cleanPattern == "" {
		cleanPattern = "/v1/sync"
	}

	mux.HandleFunc("OPTIONS "+cleanPattern, func(w http.ResponseWriter, _ *http.Request) {
		setCORSHeaders(w)
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST "+cleanPattern, func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		if catalog == nil {
			http.Error(w, "fileindex catalog is not initialized", http.StatusServiceUnavailable)
			return
		}

		scope := strings.TrimSpace(r.URL.Query().Get("scope"))
		if scope == "" {
			http.Error(w, "scope query parameter is required", http.StatusBadRequest)
			return
		}

		stats, err := catalog.SyncScope(r.Context(), scope)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(stats)
	})
}

func setCORSHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Accept, Content-Type")
}