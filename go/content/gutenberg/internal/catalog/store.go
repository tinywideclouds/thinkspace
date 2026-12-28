package catalog

import "context"

// Store abstracts durable persistence and indexed prefix lookup for Gutenberg catalog records.
type Store interface {
	Get(ctx context.Context, id int) (BookRecord, bool, error)
	PutBatch(ctx context.Context, records []BookRecord) error
	Search(ctx context.Context, q SearchQuery) ([]SearchHit, error)
	Iterate(ctx context.Context, fn func(BookRecord) error) error
	Count(ctx context.Context) (int, error)
	SaveMeta(ctx context.Context, meta SourceMeta) error
	LoadMeta(ctx context.Context) (SourceMeta, bool, error)
	Close() error
}