package llmcontent

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

type SearchResponse struct {
	Source      string       `json:"source"`
	Query       string       `json:"query"`
	Suggestions []Suggestion `json:"suggestions"`
}

func newHTTPHandler(svc *Service) http.Handler {
	mux := http.NewServeMux()

	for _, route := range []string{
		"/v1/search",
		"/v1/inspect",
		"/v1/content",
		"/v1/sync",
		"/v1/research-mode",
		"/v1/discover",
	} {
		mux.HandleFunc("OPTIONS "+route, func(w http.ResponseWriter, _ *http.Request) {
			setCORSHeaders(w)
			w.WriteHeader(http.StatusNoContent)
		})
	}

	mux.HandleFunc("GET /v1/search", func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		q := r.URL.Query()
		source := strings.TrimSpace(q.Get("source"))
		if source == "" {
			source = "gutenberg"
		}
		query := q.Get("q")
		lang := strings.TrimSpace(q.Get("lang"))
		limit := 10
		if rawLim := strings.TrimSpace(q.Get("limit")); rawLim != "" {
			if n, err := strconv.Atoi(rawLim); err == nil && n > 0 {
				limit = n
			}
		}

		hits, err := svc.Search(r.Context(), source, query, lang, limit)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, SearchResponse{
			Source:      source,
			Query:       query,
			Suggestions: hits,
		})
	})

	mux.HandleFunc("GET /v1/inspect", func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		uri := strings.TrimSpace(r.URL.Query().Get("uri"))
		if uri == "" {
			http.Error(w, "uri query parameter is required", http.StatusBadRequest)
			return
		}
		insp, err := svc.Inspect(r.Context(), uri)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, insp)
	})

	mux.HandleFunc("GET /v1/content", func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		uri := strings.TrimSpace(r.URL.Query().Get("uri"))
		if uri == "" {
			http.Error(w, "uri query parameter is required", http.StatusBadRequest)
			return
		}
		doc, err := svc.ReadForContext(r.Context(), uri)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, doc)
	})

	mux.HandleFunc("POST /v1/sync", func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		res, err := svc.SyncCatalogs(r.Context())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("GET /v1/research-mode", func(w http.ResponseWriter, _ *http.Request) {
		setCORSHeaders(w)
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled": svc.ResearchMode(),
		})
	})

	mux.HandleFunc("PUT /v1/research-mode", func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid JSON body", http.StatusBadRequest)
			return
		}
		if err := svc.SetResearchMode(r.Context(), req.Enabled); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled": svc.ResearchMode(),
		})
	})

	mux.HandleFunc("GET /v1/discover", func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		q := r.URL.Query()
		rawTopics := strings.TrimSpace(q.Get("topics"))
		var topics []string
		if rawTopics != "" {
			for p := range strings.SplitSeq(rawTopics, ",") {
				if clean := strings.TrimSpace(p); clean != "" {
					topics = append(topics, clean)
				}
			}
		}
		lang := strings.TrimSpace(q.Get("lang"))
		limit := 10
		if rawLim := strings.TrimSpace(q.Get("limit")); rawLim != "" {
			if n, err := strconv.Atoi(rawLim); err == nil && n > 0 {
				limit = n
			}
		}
		suggestions := svc.DiscoverGutenbergByTopics(topics, nil, lang, limit)
		writeJSON(w, http.StatusOK, map[string]any{
			"researchMode": svc.ResearchMode(),
			"topics":       topics,
			"suggestions":  suggestions,
		})
	})

	return mux
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func setCORSHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Accept, Content-Type")
}