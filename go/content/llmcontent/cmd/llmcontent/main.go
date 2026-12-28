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

	"github.com/tinywideclouds.com/content/llmcontent/pkg/llmcontent"
)

func main() {
	defaultDir, _ := os.UserCacheDir()
	if defaultDir == "" {
		defaultDir = os.TempDir()
	}
	defaultDir = filepath.Join(defaultDir, "thinkspace", "webcache")

	baseDir := flag.String("dir", defaultDir, "Base cache/catalog directory")
	softMax := flag.Int("soft-max-tokens", llmcontent.DefaultSoftMaxTokens, "Soft token threshold before flagging oversized / emitting TOC")
	lang := flag.String("lang", "en", "Language filter for search")
	limit := flag.Int("limit", 10, "Max search results")
	flag.Parse()

	if flag.NArg() < 1 {
		fmt.Fprintf(os.Stderr, "Usage: llmcontent [flags] <sync|search <query>|inspect <uri>|read <uri>>\n")
		os.Exit(1)
	}

	svc, err := llmcontent.New(llmcontent.Config{
		BaseDir:       *baseDir,
		SoftMaxTokens: *softMax,
	})
	if err != nil {
		log.Fatalf("init llmcontent: %v", err)
	}
	defer func() { _ = svc.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	switch flag.Arg(0) {
	case "sync":
		res, err := svc.SyncCatalogs(ctx)
		if err != nil {
			log.Fatalf("sync failed: %v", err)
		}
		printJSON(res)

	case "search":
		q := ""
		if flag.NArg() >= 2 {
			q = flag.Arg(1)
		}
		hits, err := svc.Search(ctx, "gutenberg", q, *lang, *limit)
		if err != nil {
			log.Fatalf("search failed: %v", err)
		}
		printJSON(hits)

	case "inspect":
		if flag.NArg() < 2 {
			log.Fatal("inspect requires a wiki://, gutenberg://, wikipedia.org, or gutenberg.org URI")
		}
		insp, err := svc.Inspect(ctx, flag.Arg(1))
		if err != nil {
			log.Fatalf("inspect failed: %v", err)
		}
		printJSON(insp)

	case "read":
		if flag.NArg() < 2 {
			log.Fatal("read requires a URI (e.g. gutenberg://84#letter-1, gutenberg://84#toc, wiki://en/Hurrian_songs)")
		}
		doc, err := svc.ReadForContext(ctx, flag.Arg(1))
		if err != nil {
			log.Fatalf("read failed: %v", err)
		}
		fmt.Fprintf(os.Stderr, "[%s] tokens=%d truncated=%v\n", doc.URI, doc.TokenCount, doc.Truncated)
		fmt.Print(doc.Content)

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