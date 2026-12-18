package main

import (
	"flag"
	"log"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/tinywideclouds.com/badgerview/pkg/badgerview"
)

func main() {
	dbDir := flag.String("dir", "", "Path to BadgerDB directory to inspect in read-only mode")
	configPath := flag.String("config", "", "Optional path to navigator.yaml descriptor")
	storeName := flag.String("name", "", "Display name for the store (defaults to directory basename)")
	listenAddr := flag.String("serve", "127.0.0.1:8094", "HTTP listen address")
	flag.Parse()

	trimmedDir := strings.TrimSpace(*dbDir)
	if trimmedDir == "" {
		log.Fatal("-dir is required")
	}
	name := strings.TrimSpace(*storeName)
	if name == "" {
		name = filepath.Base(trimmedDir)
	}

	srv := badgerview.New(badgerview.DefaultConfig())
	defer func() { _ = srv.Close() }()

	if err := srv.MountReadOnlyDir(name, trimmedDir, *configPath); err != nil {
		log.Fatalf("mounting badger directory %s: %v", trimmedDir, err)
	}

	log.Printf("badgerview serving store %q on http://%s/v1/stores", name, *listenAddr)
	log.Fatal(http.ListenAndServe(*listenAddr, srv.Handler()))
}
