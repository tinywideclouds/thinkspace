package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/tinywideclouds.com/webcache/pkg/content"
	"github.com/tinywideclouds.com/webcache/pkg/wikicontent"
)

func main() {
	defaultCache, _ := os.UserCacheDir()
	if defaultCache == "" {
		defaultCache = os.TempDir()
	}
	defaultCache = filepath.Join(defaultCache, "thinkspace", "wiki")

	cacheDir := flag.String("cache-dir", defaultCache, "Directory for sharded lookupcache files")
	userAgent := flag.String("user-agent", "ThinkSpace/0.1 (https://tinywideclouds.com; dev@tinywideclouds.com)", "Wikimedia-compliant User-Agent")
	formatStr := flag.String("format", "", "Delivery format override: markdown, xml, or html (defaults to URI extension or markdown)")
	sectionStr := flag.String("section", "", "Optional section anchor or heading filter")
	keepInfobox := flag.Bool("keep-infobox", false, "Preserve infobox tables instead of pruning them")
	keepLinks := flag.Bool("keep-links", false, "Preserve <a> tags instead of unwrapping them")
	serveAddr := flag.String("serve", "", "Optional local HTTP listen address (e.g. 127.0.0.1:8091)")
	flag.Parse()

	var explicitFormat content.DeliveryFormat
	if *formatStr != "" {
		f, err := content.ParseFormat(*formatStr)
		if err != nil {
			log.Fatal(err)
		}
		explicitFormat = f
	}

	svc, err := wikicontent.NewService(wikicontent.Config{
		CacheDir:      *cacheDir,
		UserAgent:     *userAgent,
		KeepInfoboxes: *keepInfobox,
		KeepLinks:     *keepLinks,
	})
	if err != nil {
		log.Fatalf("init failed: %v", err)
	}

	if *serveAddr != "" {
		runServer(*serveAddr, svc)
		return
	}

	if flag.NArg() < 1 {
		fmt.Fprintf(os.Stderr, "Usage: wikicontent [flags] <wikipedia-url-or-wiki://uri>\n")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	doc, err := svc.Fetch(ctx, flag.Arg(0), content.FetchOptions{
		Format:  explicitFormat,
		Section: *sectionStr,
	})
	if err != nil {
		log.Fatalf("fetch failed: %v", err)
	}

	fmt.Fprintf(os.Stderr, "[%s] format=%s sections=%d bytes=%d\n", doc.URI, doc.Format, len(doc.Sections), doc.TotalBytes)
	fmt.Print(doc.Body)
}

func runServer(addr string, src content.Source) {
	mux := http.NewServeMux()

	// GET /v1/content?uri=wiki://en/Epic_of_Gilgamesh.xml§ion=Synopsis&envelope=json
	mux.HandleFunc("GET /v1/content", func(w http.ResponseWriter, r *http.Request) {
		uri := r.URL.Query().Get("uri")
		var fmtOpt content.DeliveryFormat
		if rawFmt := r.URL.Query().Get("format"); rawFmt != "" {
			parsed, err := content.ParseFormat(rawFmt)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			fmtOpt = parsed
		}

		doc, err := src.Fetch(r.Context(), uri, content.FetchOptions{
			Format:  fmtOpt,
			Section: r.URL.Query().Get("section"),
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if r.URL.Query().Get("envelope") == "json" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(doc)
			return
		}
		w.Header().Set("Content-Type", doc.ContentType)
		_, _ = w.Write([]byte(doc.Body))
	})

	log.Printf("wikicontent listening on http://%s", addr)
	log.Fatal(http.ListenAndServe(addr, mux))
}
