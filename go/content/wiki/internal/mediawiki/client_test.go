package mediawiki_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/tinywideclouds.com/content/wiki/internal/mediawiki"
)

func TestClient_RejectsMissingUserAgentAndHandles429RedirectsAnd304(t *testing.T) {
	if _, err := mediawiki.NewClient(mediawiki.ClientConfig{}); err == nil {
		t.Fatalf("expected error when UserAgent is empty")
	}
	if _, err := mediawiki.NewClient(mediawiki.ClientConfig{UserAgent: "Go-http-client/2.0"}); err == nil {
		t.Fatalf("expected error for default Go-http-client User-Agent")
	}

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gotUA := r.Header.Get("User-Agent"); gotUA != "ThinkSpace/0.1 (dev@tinywideclouds.com)" {
			t.Errorf("unexpected User-Agent: %q", gotUA)
		}

		n := hits.Add(1)
		if n == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if r.URL.Path == "/en/page/Gilgamesh/html" {
			http.Redirect(w, r, "/en/page/Epic_of_Gilgamesh/html", http.StatusTemporaryRedirect)
			return
		}
		if r.Header.Get("If-None-Match") == `W/"1299001/abc-uuid"` {
			w.Header().Set("ETag", `W/"1299001/abc-uuid"`)
			w.WriteHeader(http.StatusNotModified)
			return
		}

		w.Header().Set("ETag", `W/"1299001/abc-uuid"`)
		_, _ = w.Write([]byte(`<html><body><section data-mw-section-id="0"><p>Hello</p></section></body></html>`))
	}))
	t.Cleanup(srv.Close)

	client, err := mediawiki.NewClient(mediawiki.ClientConfig{
		UserAgent:      "ThinkSpace/0.1 (dev@tinywideclouds.com)",
		BaseURLPattern: srv.URL + "/%s/page/%s/html",
	})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	resp, err := client.FetchPageHTML(context.Background(), "en", "Gilgamesh", "", "")
	if err != nil {
		t.Fatalf("FetchPageHTML failed: %v", err)
	}
	if resp.FinalTitle != "Epic of Gilgamesh" || resp.RevisionID != "1299001" {
		t.Errorf("unexpected redirect/ETag metadata: %+v", resp)
	}

	resp304, err := client.FetchPageHTML(context.Background(), "en", "Epic_of_Gilgamesh", resp.ETag, "")
	if err != nil || !resp304.NotModified {
		t.Errorf("expected 304 NotModified, got %+v (err=%v)", resp304, err)
	}
}
