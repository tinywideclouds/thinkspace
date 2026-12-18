package badgerview

import (
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/badgerview/internal/engine"
	"github.com/tinywideclouds.com/badgerview/internal/viewhttp"
	"github.com/tinywideclouds.com/badgerview/pkg/schema"
)

// Config configures explorer page and preview limits.
type Config struct {
	DefaultPageLimit  int // Default keys per /v1/entries page (default: 100)
	MaxPreviewBytes   int // Max decoded value bytes in JSON/text previews (default: 64 KiB)
	DefaultGraphLimit int // Default max nodes per /v1/graph request (default: 120)
}

func DefaultConfig() Config {
	return Config{
		DefaultPageLimit:  engine.DefaultPageLimit,
		MaxPreviewBytes:   engine.DefaultMaxPreviewBytes,
		DefaultGraphLimit: engine.DefaultGraphNodeLimit,
	}
}

// Server exposes read-only prefix tree, KV entry, and graph projection HTTP endpoints
// over one or more mounted *badger.DB instances.
type Server struct {
	reg     *engine.Registry
	handler http.Handler
}

func New(cfg Config) *Server {
	reg := engine.NewRegistry(engine.Options{
		DefaultPageLimit:  cfg.DefaultPageLimit,
		MaxPreviewBytes:   cfg.MaxPreviewBytes,
		DefaultGraphLimit: cfg.DefaultGraphLimit,
	})
	return &Server{
		reg:     reg,
		handler: viewhttp.NewHandler(reg),
	}
}

// Mount attaches a live *badger.DB handle under name using generic heuristics (no YAML descriptor required).
func (s *Server) Mount(name string, db *badger.DB) error {
	return s.reg.Mount(name, db, false, schema.Descriptor{})
}

// MountWithYAML attaches a live *badger.DB handle configured by a YAML navigator descriptor reader.
func (s *Server) MountWithYAML(name string, db *badger.DB, yamlReader io.Reader) error {
	var desc schema.Descriptor
	if yamlReader != nil {
		raw, err := io.ReadAll(yamlReader)
		if err != nil {
			return err
		}
		parsed, err := schema.ParseYAML(raw)
		if err != nil {
			return err
		}
		desc = parsed
	}
	return s.reg.Mount(name, db, false, desc)
}

// MountWithYAMLFile attaches a live *badger.DB handle configured by a navigator YAML file on disk.
func (s *Server) MountWithYAMLFile(name string, db *badger.DB, yamlPath string) error {
	trimmed := strings.TrimSpace(yamlPath)
	if trimmed == "" {
		return s.Mount(name, db)
	}
	f, err := os.Open(trimmed)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return s.MountWithYAML(name, db, f)
}

// MountReadOnlyDir opens a disk-backed BadgerDB directory in read-only mode (for offline CLI usage)
// with an optional YAML descriptor file, closing the DB when Server.Close() is called.
func (s *Server) MountReadOnlyDir(name string, dir string, yamlPath string) error {
	var desc schema.Descriptor
	if trimmedYAML := strings.TrimSpace(yamlPath); trimmedYAML != "" {
		raw, err := os.ReadFile(trimmedYAML)
		if err != nil {
			return err
		}
		parsed, err := schema.ParseYAML(raw)
		if err != nil {
			return err
		}
		desc = parsed
	}

	opts := badger.DefaultOptions(strings.TrimSpace(dir)).
		WithReadOnly(true).
		WithLogger(nil)
	db, err := badger.Open(opts)
	if err != nil {
		return err
	}
	if err := s.reg.Mount(name, db, true, desc); err != nil {
		_ = db.Close()
		return err
	}
	return nil
}

// Handler returns the HTTP handler serving /v1/stores, /v1/tree, /v1/entries, /v1/entry, and /v1/graph.
func (s *Server) Handler() http.Handler {
	return s.handler
}

func (s *Server) Close() error {
	if s == nil || s.reg == nil {
		return nil
	}
	return s.reg.Close()
}
