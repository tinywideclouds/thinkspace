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
	"strings"

	"github.com/tinywideclouds.com/fileindex/internal/db"
	"github.com/tinywideclouds.com/fileindex/internal/db/badgerstore"
	"github.com/tinywideclouds.com/fileindex/internal/index"
	"github.com/tinywideclouds.com/fileindex/internal/searchhttp"
)

func main() {
	defaultDB, _ := os.UserCacheDir()
	if defaultDB == "" {
		defaultDB = os.TempDir()
	}
	defaultDB = filepath.Join(defaultDB, "thinkspace", "fileindex-db")

	rootDir := flag.String("root", ".", "Directory to index")
	dbDir := flag.String("db-dir", defaultDB, "Directory for BadgerDB persistent file index (empty string disables disk persistence)")
	scopeName := flag.String("scope", "default", "Scope name for the directory root")
	limit := flag.Int("limit", 8, "Maximum search suggestions to return")
	serveAddr := flag.String("serve", "", "Optional HTTP listen address (e.g. 127.0.0.1:8092)")
	flag.Parse()

	var store db.Store
	if trimmedDB := strings.TrimSpace(*dbDir); trimmedDB != "" {
		bs, err := badgerstore.Open(trimmedDB)
		if err != nil {
			log.Fatalf("opening badger index store at %s: %v", trimmedDB, err)
		}
		store = bs
	}

	svc := index.NewService(index.Options{Store: store})
	defer func() { _ = svc.Close() }()

	if err := svc.RegisterScope(*scopeName, os.DirFS(*rootDir)); err != nil {
		log.Fatalf("indexing %s: %v", *rootDir, err)
	}

	if *serveAddr != "" {
		log.Printf("fileindex listening on http://%s/v1/search (POST /v1/sync)", *serveAddr)
		log.Fatal(http.ListenAndServe(*serveAddr, searchhttp.NewHandler(svc)))
		return
	}

	query := strings.TrimSpace(strings.Join(flag.Args(), " "))
	hits, err := svc.Search(context.Background(), *scopeName, query, *limit)
	if err != nil {
		log.Fatalf("search failed: %v", err)
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(hits); err != nil {
		fmt.Fprintf(os.Stderr, "encode error: %v\n", err)
		os.Exit(1)
	}
}
