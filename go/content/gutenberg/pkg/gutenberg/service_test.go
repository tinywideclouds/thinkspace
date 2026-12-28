package gutenberg_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tinywideclouds.com/content/gutenberg/pkg/gutenberg"
	"github.com/tinywideclouds.com/webcache/pkg/content"
)

func TestService_MinSyncIntervalConditional304AndBadgerPrefixSearch(t *testing.T) {
	csvBody := strings.Join([]string{
		"Text#,Type,Issued,Title,Language,Authors,Subjects,LoCC,Bookshelves",
		`101,Text,1998-06-01,"Synthetic Clockwork Treatise",en,"Artisans, Guild","Horology",TJ,"Engineering"`,
		`202,Text,2006-01-10,"Traité Mécanique",fr,"Dupont, Jean","Mécanique",TJ,"Sciences"`,
	}, "\n")

	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, _ = gzw.Write([]byte(csvBody))
	_ = gzw.Close()
	gzBytes := gzBuf.Bytes()

	var feedHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		feedHits.Add(1)
		if r.Header.Get("If-None-Match") == `"pg-v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"pg-v1"`)
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(gzBytes)
	}))
	t.Cleanup(srv.Close)

	var clockMu sync.Mutex
	now := time.Date(2026, 12, 27, 20, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	svc, err := gutenberg.NewService(gutenberg.Config{
		InMemoryDB:      true,
		CacheDir:        t.TempDir(),
		FeedURL:         srv.URL + "/pg_catalog.csv.gz",
		MinSyncInterval: 24 * time.Hour,
		UserAgent:       "ThinkSpace/0.1 (dev@tinywideclouds.com)",
		Now:             clock,
	})
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()

	// 1. Initial sync downloads & ingests gzipped CSV (feedHits == 1)
	res1, err := svc.Sync(ctx)
	if err != nil || res1.NotModified || res1.Skipped || res1.RecordCount != 2 || feedHits.Load() != 1 {
		t.Fatalf("initial Sync failed: res=%+v hits=%d err=%v", res1, feedHits.Load(), err)
	}

	// 2. Sync 1 hour later -> MinSyncInterval short-circuits with ZERO network calls (feedHits == 1)
	advance(time.Hour)
	res2, err := svc.Sync(ctx)
	if err != nil || !res2.Skipped || !res2.NotModified || feedHits.Load() != 1 {
		t.Fatalf("expected MinSyncInterval to skip HTTP request, res=%+v hits=%d err=%v", res2, feedHits.Load(), err)
	}

	// 3. Sync 25 hours later -> window expired, sends If-None-Match and receives HTTP 304 (feedHits == 2)
	advance(25 * time.Hour)
	res3, err := svc.Sync(ctx)
	if err != nil || res3.Skipped || !res3.NotModified || feedHits.Load() != 2 {
		t.Fatalf("expected conditional 304 after interval expiry, res=%+v hits=%d err=%v", res3, feedHits.Load(), err)
	}

	// 4. Badger key-only prefix search matches multi-token prefix ("artisans clock") and diacritic-folded French ("mecan")
	enHits := svc.Search(gutenberg.SearchQuery{Text: "artisans clock", Language: "en"})
	if len(enHits) != 1 || enHits[0].Book.ID != 101 {
		t.Fatalf("expected book 101 from Badger prefix search, got %+v", enHits)
	}

	frHits := svc.Search(gutenberg.SearchQuery{Text: "mecan", Language: "fr"})
	if len(frHits) != 1 || frHits[0].Book.ID != 202 {
		t.Fatalf("expected book 202 from diacritic-folded prefix search, got %+v", frHits)
	}
}

func TestService_ContentSourceOutlineFullDeliverySectionSliceAndSingleCacheAcrossFormats(t *testing.T) {
	ctx := context.Background()

	syntheticBook := strings.Join([]string{
		"Header preamble before marker",
		"*** START OF THE PROJECT GUTENBERG EBOOK SYNTHETIC ASTRONOMY ***",
		"",
		"CHAPTER I",
		"",
		strings.Repeat("Orbital observation notes for the inner planets. ", 20),
		"",
		"CHAPTER II",
		"",
		strings.Repeat("Telescopic calibration tables for lunar parallax measurements. ", 5),
		"",
		"*** END OF THE PROJECT GUTENBERG EBOOK SYNTHETIC ASTRONOMY ***",
		"Footer license block after marker",
	}, "\n")

	var mirrorHits atomic.Int32
	deadPrimary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(deadPrimary.Close)

	shardedBackup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mirrorHits.Add(1)
		if r.URL.Path == "/5/0/505/505-0.txt" {
			w.Header().Set("ETag", `"book-505-v1"`)
			_, _ = w.Write([]byte(syntheticBook))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(shardedBackup.Close)

	svc, err := gutenberg.NewService(gutenberg.Config{
		InMemoryDB: true,
		CacheDir:   t.TempDir(),
		Mirrors: []gutenberg.Mirror{
			gutenberg.NewFlatCacheMirror("down-primary", deadPrimary.URL),
			gutenberg.NewShardedMirror("sharded-backup", shardedBackup.URL),
		},
		UserAgent: "ThinkSpace/0.1 (dev@tinywideclouds.com)",
	})
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	_, _ = svc.ImportCSV(ctx, strings.NewReader(
		"Text#,Type,Issued,Title,Language,Authors,Subjects,LoCC,Bookshelves\n"+
			`505,Text,2001-01-01,"Synthetic Astronomy Handbook",en,"KeplerTest, A.","Astronomy",QB,"Science"`+"\n",
	))

	var src content.Source = svc
	var outliner content.Outliner = svc

	if src.Scheme() != "gutenberg" {
		t.Fatalf("expected scheme 'gutenberg', got %q", src.Scheme())
	}
	if canonical, ok := src.Match("https://www.gutenberg.org/ebooks/505"); !ok || canonical != "gutenberg://505.md" {
		t.Fatalf("unexpected Match result: canonical=%q ok=%v", canonical, ok)
	}
	if _, ok := src.Match("505"); ok {
		t.Errorf("expected bare numeric string not to match global URI router")
	}

	// 1. Outline returns section metadata and byte counts without synthetic LLM stubs
	outline, err := outliner.Outline(ctx, "https://www.gutenberg.org/ebooks/505")
	if err != nil {
		t.Fatalf("Outline failed: %v", err)
	}
	if len(outline.Sections) != 2 || outline.Sections[0].ID != "chapter-i" || outline.Sections[1].ID != "chapter-ii" {
		t.Fatalf("unexpected Outline sections: %+v", outline.Sections)
	}

	// 2. Un-fragmented Fetch returns the full 2-chapter document
	fullDoc, err := src.Fetch(ctx, "https://www.gutenberg.org/ebooks/505", content.FetchOptions{})
	if err != nil {
		t.Fatalf("full Fetch failed: %v", err)
	}
	if len(fullDoc.Sections) != 2 ||
		!strings.Contains(fullDoc.Body, "inner planets") ||
		!strings.Contains(fullDoc.Body, "lunar parallax measurements") ||
		strings.Contains(fullDoc.Body, "Footer license block") {
		t.Errorf("unexpected full Markdown Document:\n%s", fullDoc.Body)
	}

	// 3. Section Fetch (#chapter-ii) returns only Chapter II from lookupcache
	ch2Doc, err := src.Fetch(ctx, "gutenberg://505.md#chapter-ii", content.FetchOptions{})
	if err != nil {
		t.Fatalf("section Fetch failed: %v", err)
	}
	if len(ch2Doc.Sections) != 1 ||
		!strings.Contains(ch2Doc.Body, "lunar parallax measurements") ||
		strings.Contains(ch2Doc.Body, "inner planets") {
		t.Errorf("expected isolated chapter-ii slice, got:\n%s", ch2Doc.Body)
	}

	// 4. XML delivery of #chapter-ii shares the same cached book
	xmlDoc, err := src.Fetch(ctx, "gutenberg://505.xml#chapter-ii", content.FetchOptions{})
	if err != nil {
		t.Fatalf("XML Fetch failed: %v", err)
	}
	var parsedXML struct {
		XMLName xml.Name `xml:"document"`
		Title   string   `xml:"title,attr"`
	}
	if err := xml.Unmarshal([]byte(xmlDoc.Body), &parsedXML); err != nil || parsedXML.Title != "Synthetic Astronomy Handbook" {
		t.Errorf("invalid XML output (err=%v):\n%s", err, xmlDoc.Body)
	}

	if mirrorHits.Load() != 1 {
		t.Errorf("expected single mirror download cached across Outline, full Fetch, section Fetch, and XML, got %d hits", mirrorHits.Load())
	}
}