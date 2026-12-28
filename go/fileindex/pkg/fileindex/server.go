package fileindex

import (
	"context"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/tinywideclouds.com/fileindex/internal/db"
	"github.com/tinywideclouds.com/fileindex/internal/db/badgerstore"
	"github.com/tinywideclouds.com/fileindex/internal/index"
	"github.com/tinywideclouds.com/fileindex/internal/searchhttp"
)

type Suggestion = index.Suggestion
type RelatedFile = index.RelatedFile
type RelationKind = index.RelationKind

const (
	RelationOutbound = index.RelationOutbound
	RelationBacklink = index.RelationBacklink
	RelationSibling  = index.RelationSibling
	RelationTopic    = index.RelationTopic
)

// FileObserver is the write-through file mutation interface imported by filesystem/workbench writers.
type FileObserver interface {
	UpsertFile(scope string, relPath string, content []byte)
	RemoveFile(scope string, relPath string)
	RemovePrefix(scope string, relPrefix string)
}

// RootManager is the directory-lifecycle notification interface imported by workspace managers:
//   - RegisterRoot notifies the indexer that a named directory root exists or was just created.
//   - CheckRoot notifies the indexer that a named directory root was selected/switched to and may have external edits.
type RootManager interface {
	RegisterRoot(scope string, root fs.FS) error
	CheckRoot(ctx context.Context, scope string) error
}

// GraphQuery is the optional local Information AST neighbor lookup interface implemented by Server.
type GraphQuery interface {
	Related(ctx context.Context, scope string, target string, limit int) ([]RelatedFile, error)
}

// Config configures a fileindex Server instance.
type Config struct {
	DBDir           string        // Directory for persistent BadgerDB metadata store; empty runs without disk persistence
	InMemoryDB      bool          // Uses an ephemeral in-memory BadgerDB store (for tests)
	MaxFileBytes    int64         // Maximum file size to index (default: 2 MiB)
	MinSyncInterval time.Duration // Minimum interval between debounced CheckRoot filesystem walks (default: 2s)
	IgnoreDir       func(relDir string, baseName string) bool
}

// Server owns the internal fuzzy catalog, BadgerDB store, and HTTP lookup handler.
type Server struct {
	svc     *index.Service
	handler http.Handler
}

var (
	_ FileObserver = (*Server)(nil)
	_ RootManager  = (*Server)(nil)
	_ GraphQuery   = (*Server)(nil)
)

// New initializes a fileindex Server.
func New(cfg Config) (*Server, error) {
	var store db.Store
	switch {
	case cfg.InMemoryDB:
		bs, err := badgerstore.OpenInMemory()
		if err != nil {
			return nil, err
		}
		store = bs
	case strings.TrimSpace(cfg.DBDir) != "":
		bs, err := badgerstore.Open(cfg.DBDir)
		if err != nil {
			return nil, err
		}
		store = bs
	}

	svc := index.NewService(index.Options{
		Store:           store,
		MaxFileBytes:    cfg.MaxFileBytes,
		MinSyncInterval: cfg.MinSyncInterval,
		IgnoreDir:       cfg.IgnoreDir,
	})
	return &Server{
		svc:     svc,
		handler: searchhttp.NewHandler(svc),
	}, nil
}

// Handler returns an http.Handler serving GET /v1/search, GET /v1/related, and POST /v1/sync.
// When mounted under a sub-path on a host mux, wrap with http.StripPrefix("/api/fileindex", srv.Handler()).
func (s *Server) Handler() http.Handler {
	return s.handler
}

// RegisterRoot registers (or re-binds) a directory root under scope and reconciles it against BadgerDB.
func (s *Server) RegisterRoot(scope string, root fs.FS) error {
	return s.svc.RegisterScope(scope, root)
}

// CheckRoot performs a fast debounced check for external filesystem changes under scope.
func (s *Server) CheckRoot(ctx context.Context, scope string) error {
	_, err := s.svc.EnsureSynced(ctx, scope)
	return err
}

// ForceCheckRoot forces an immediate metadata-first delta scan of scope regardless of MinSyncInterval.
func (s *Server) ForceCheckRoot(ctx context.Context, scope string) error {
	_, err := s.svc.SyncScope(ctx, scope)
	return err
}

func (s *Server) Search(ctx context.Context, scope string, query string, limit int) ([]Suggestion, error) {
	return s.svc.Search(ctx, scope, query, limit)
}

// Related returns connected files present in scope via outbound links, backlinks, sibling parent URIs, or shared tags.
func (s *Server) Related(ctx context.Context, scope string, target string, limit int) ([]RelatedFile, error) {
	return s.svc.Related(ctx, scope, target, limit)
}

func (s *Server) UpsertFile(scope string, relPath string, content []byte) {
	s.svc.UpsertFile(scope, relPath, content)
}

func (s *Server) RemoveFile(scope string, relPath string) {
	s.svc.RemoveFile(scope, relPath)
}

func (s *Server) RemovePrefix(scope string, relPrefix string) {
	s.svc.RemovePrefix(scope, relPrefix)
}

func (s *Server) Close() error {
	if s == nil || s.svc == nil {
		return nil
	}
	return s.svc.Close()
}