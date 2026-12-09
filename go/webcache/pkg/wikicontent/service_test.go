package wikicontent_test

import (
	"context"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tinywideclouds.com/webcache/pkg/content"
	"github.com/tinywideclouds.com/webcache/pkg/wikicontent"
)

func TestService_ImplementsContentSourceAndDeliversAllFormatsFromSingleCacheEntry(t *testing.T) {
	var upstreamHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamHits.Add(1)
		w.Header().Set("ETag", `W/"887766/tid"`)
		_, _ = w.Write([]byte(`<html><body>
<section data-mw-section-id="0"><p>Lead summary of <b>Hurrian songs</b>.</p></section>
<section data-mw-section-id="1"><h2 id="Hurrian_Hymn_No._6">Hurrian Hymn No. 6</h2><p>Dedicated to Nikkal & discovered at Ugarit.</p></section>
<section data-mw-section-id="2"><h2 id="Notation">Notation</h2><p>Cuneiform interval instructions.</p></section>
</body></html>`))
	}))
	t.Cleanup(srv.Close)

	var src content.Source
	svc, err := wikicontent.NewService(wikicontent.Config{
		CacheDir:       t.TempDir(),
		UserAgent:      "ThinkSpace/0.1 (dev@tinywideclouds.com)",
		BaseURLPattern: srv.URL + "/%s/page/%s/html",
	})
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}
	src = svc

	if src.Scheme() != "wiki" {
		t.Fatalf("expected scheme 'wiki', got %q", src.Scheme())
	}
	if canonical, ok := src.Match("https://en.wikipedia.org/wiki/Hurrian_songs"); !ok || canonical != "wiki://en/Hurrian_songs.md" {
		t.Fatalf("unexpected Match result: canonical=%q ok=%v", canonical, ok)
	}

	ctx := context.Background()

	// 1. Markdown delivery with structured sections
	mdDoc, err := src.Fetch(ctx, "https://en.wikipedia.org/wiki/Hurrian_songs", content.FetchOptions{})
	if err != nil {
		t.Fatalf("Markdown fetch failed: %v", err)
	}
	if mdDoc.Format != content.FormatMarkdown || len(mdDoc.Sections) != 3 || !strings.Contains(mdDoc.Body, "**Hurrian songs**") {
		t.Errorf("unexpected Markdown Document: %+v", mdDoc)
	}
	if mdDoc.SourceURL != "https://en.wikipedia.org/wiki/Hurrian_songs" || mdDoc.RevisionID != "887766" {
		t.Errorf("unexpected attribution metadata: source=%q rev=%q", mdDoc.SourceURL, mdDoc.RevisionID)
	}

	// 2. XML delivery of single section via URI extension -> shares cache (upstreamHits == 1)
	xmlDoc, err := src.Fetch(ctx, "wiki://en/Hurrian_songs.xml#Hurrian_Hymn_No._6", content.FetchOptions{})
	if err != nil {
		t.Fatalf("XML fetch failed: %v", err)
	}
	if xmlDoc.Format != content.FormatXML || len(xmlDoc.Sections) != 2 || xmlDoc.SourceURL != "https://en.wikipedia.org/wiki/Hurrian_songs#Hurrian_Hymn_No._6" {
		t.Errorf("unexpected XML section Document: %+v", xmlDoc)
	}
	var parsedXML struct {
		XMLName xml.Name `xml:"document"`
		Title   string   `xml:"title,attr"`
	}
	if err := xml.Unmarshal([]byte(xmlDoc.Body), &parsedXML); err != nil || parsedXML.Title != "Hurrian songs" {
		t.Errorf("expected valid XML document, err=%v\nbody:\n%s", err, xmlDoc.Body)
	}

	// 3. HTML delivery via explicit option -> shares cache (upstreamHits == 1)
	htmlDoc, err := src.Fetch(ctx, "wiki://en/Hurrian_songs", content.FetchOptions{
		Format: content.FormatHTML,
	})
	if err != nil {
		t.Fatalf("HTML fetch failed: %v", err)
	}
	if htmlDoc.Format != content.FormatHTML || !strings.Contains(htmlDoc.Body, "<article data-uri=\"wiki://en/Hurrian_songs.html\">") {
		t.Errorf("unexpected HTML Document: %+v", htmlDoc)
	}

	if upstreamHits.Load() != 1 {
		t.Errorf("expected all 3 formats to share 1 upstream fetch & pruned cache entry, got %d hits", upstreamHits.Load())
	}
}
