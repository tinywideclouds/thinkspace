package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/tinywideclouds.com/content/gutenberg/pkg/gutenberg"
	"github.com/tinywideclouds.com/webcache/pkg/content"
)

func main() {
	defaultBase, _ := os.UserCacheDir()
	if defaultBase == "" {
		defaultBase = os.TempDir()
	}
	defaultDB := filepath.Join(defaultBase, "thinkspace", "gutenberg", "catalog")
	defaultTextCache := filepath.Join(defaultBase, "thinkspace", "gutenberg", "texts")

	dbDir := flag.String("db", defaultDB, "BadgerDB catalog directory")
	cacheDir := flag.String("cache-dir", defaultTextCache, "Directory for cached normalized book texts")
	feedURL := flag.String("feed-url", "", "Optional pg_catalog.csv(.gz) URL override")
	userAgent := flag.String("user-agent", "ThinkSpace/0.1 (https://tinywideclouds.com; dev@tinywideclouds.com)", "HTTP User-Agent")
	lang := flag.String("lang", "", "Optional ISO-639 language filter for search (e.g. en)")
	section := flag.String("section", "", "Optional section slug for fetch (e.g. chapter-i, toc, full)")
	formatStr := flag.String("format", "", "Optional delivery format for fetch (markdown, xml, html)")
	limit := flag.Int("limit", 10, "Maximum search results")
	flag.Parse()

	if flag.NArg() < 1 {
		fmt.Fprintf(os.Stderr, "Usage: pgcatalog [flags] <sync|import <file>|search <query>|get <id>|toc <id>|fetch <uri-or-id>|stats>\n")
		os.Exit(1)
	}

	var explicitFmt content.DeliveryFormat
	if *formatStr != "" {
		f, err := content.ParseFormat(*formatStr)
		if err != nil {
			log.Fatal(err)
		}
		explicitFmt = f
	}

	svc, err := gutenberg.NewService(gutenberg.Config{
		DBDir:     *dbDir,
		CacheDir:  *cacheDir,
		FeedURL:   *feedURL,
		UserAgent: *userAgent,
	})
	if err != nil {
		log.Fatalf("init gutenberg service: %v", err)
	}
	defer func() { _ = svc.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	switch flag.Arg(0) {
	case "sync":
		res, err := svc.Sync(ctx)
		if err != nil {
			log.Fatalf("sync failed: %v", err)
		}
		printJSON(res)

	case "import":
		if flag.NArg() < 2 {
			log.Fatal("import requires a path to pg_catalog.csv")
		}
		f, err := os.Open(flag.Arg(1))
		if err != nil {
			log.Fatalf("open csv: %v", err)
		}
		defer func() { _ = f.Close() }()
		n, err := svc.ImportCSV(ctx, f)
		if err != nil {
			log.Fatalf("import failed: %v", err)
		}
		fmt.Printf("imported %d records\n", n)

	case "search":
		q := ""
		if flag.NArg() >= 2 {
			q = flag.Arg(1)
		}
		hits := svc.Search(gutenberg.SearchQuery{
			Text:     q,
			Language: *lang,
			Limit:    *limit,
		})
		printJSON(hits)

	case "get":
		if flag.NArg() < 2 {
			log.Fatal("get requires a Gutenberg ID or gutenberg://<id>")
		}
		id, err := gutenberg.ParseID(flag.Arg(1))
		if err != nil {
			log.Fatal(err)
		}
		book, ok, err := svc.Get(ctx, id)
		if err != nil {
			log.Fatal(err)
		}
		if !ok {
			log.Fatalf("book %d not found", id)
		}
		printJSON(book)

	case "toc":
		if flag.NArg() < 2 {
			log.Fatal("toc requires a Gutenberg ID or gutenberg://<id>")
		}
		id, err := gutenberg.ParseID(flag.Arg(1))
		if err != nil {
			log.Fatal(err)
		}
		book, toc, err := svc.GetTOC(ctx, id)
		if err != nil {
			log.Fatal(err)
		}
		printJSON(map[string]any{
			"id":         book.ID,
			"title":      book.Title,
			"authors":    book.Authors,
			"mirror":     book.MirrorName,
			"totalBytes": book.TotalBytes,
			"sections":   toc,
		})

	case "fetch":
		if flag.NArg() < 2 {
			log.Fatal("fetch requires a Gutenberg ID, URL, or gutenberg:// URI")
		}
		doc, err := svc.Fetch(ctx, flag.Arg(1), content.FetchOptions{
			Format:  explicitFmt,
			Section: *section,
		})
		if err != nil {
			log.Fatalf("fetch failed: %v", err)
		}
		fmt.Fprintf(os.Stderr, "[%s] format=%s sections=%d bytes=%d\n", doc.URI, doc.Format, len(doc.Sections), doc.TotalBytes)
		fmt.Print(doc.Body)

	case "stats":
		count, meta, hasMeta, err := svc.Stats(ctx)
		if err != nil {
			log.Fatal(err)
		}
		printJSON(map[string]any{
			"count":   count,
			"hasMeta": hasMeta,
			"meta":    meta,
		})

	default:
		log.Fatalf("unknown command %q", flag.Arg(0))
	}
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		log.Fatal(err)
	}
}