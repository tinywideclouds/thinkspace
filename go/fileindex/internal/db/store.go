package db

import "context"

// StoredRecord is the durable metadata snapshot persisted in a backing Store (such as BadgerDB)
// so unchanged files on disk do not need to be opened or re-parsed on startup or space switch.
type StoredRecord struct {
	Scope       string   `json:"scope"`
	Path        string   `json:"path"`
	Size        int64    `json:"size"`
	ModTimeNano int64    `json:"modTimeNano"`
	ContentHash string   `json:"contentHash"`
	Title       string   `json:"title"`
	Overview    string   `json:"overview,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Headings    []string `json:"headings,omitempty"`
}

// SyncStats summarizes the delta applied during a filesystem reconciliation scan.
type SyncStats struct {
	Scope     string `json:"scope"`
	Added     int    `json:"added"`
	Updated   int    `json:"updated"`
	Removed   int    `json:"removed"`
	Unchanged int    `json:"unchanged"`
}

// Store abstracts durable key-value persistence for indexed file metadata.
// When nil on index.Options, index.Service operates purely in-memory.
type Store interface {
	LoadScope(ctx context.Context, scope string) (map[string]StoredRecord, error)
	ApplyBatch(ctx context.Context, scope string, upserts []StoredRecord, deletePaths []string) error
	DropScope(ctx context.Context, scope string) error
	Close() error
}
