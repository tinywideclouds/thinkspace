package catalog_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/content/gutenberg/internal/catalog"
	"github.com/tinywideclouds.com/content/gutenberg/internal/store/badger"
)

func TestIngestCSV_ParsesGutenbergFeedIntoBadgerStore(t *testing.T) {
	ctx := context.Background()
	store, err := badger.OpenInMemory()
	if err != nil {
		t.Fatalf("OpenInMemory failed: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	sampleCSV := strings.Join([]string{
		"\ufeffText#,Type,Issued,Title,Language,Authors,Subjects,LoCC,Bookshelves",
		`1342,Text,1998-06-01,"Pride and Prejudice",en,"Austen, Jane, 1775-1817","England -- Fiction; Young women -- Fiction",PR,"Best Books Ever Listings; Browsing: Literature"`,
		`84,Text,1993-10-01,"Frankenstein; Or, The Modern Prometheus",en,"Shelley, Mary Wollstonecraft, 1797-1851","Science fiction; Monsters -- Fiction",PR,"Gothic Fiction; Science Fiction"`,
		`bad-id,Text,2000-01-01,"Should Skip",en,"","","",""`,
	}, "\n")

	n, err := catalog.IngestCSV(ctx, strings.NewReader(sampleCSV), store)
	if err != nil {
		t.Fatalf("IngestCSV failed: %v", err)
	}
	if n != 2 {
		t.Fatalf("expected 2 imported records, got %d", n)
	}

	count, err := store.Count(ctx)
	if err != nil || count != 2 {
		t.Fatalf("expected store.Count == 2, got %d (err=%v)", count, err)
	}

	book, ok, err := store.Get(ctx, 1342)
	if err != nil || !ok {
		t.Fatalf("Get(1342) failed: ok=%v err=%v", ok, err)
	}
	if book.Title != "Pride and Prejudice" ||
		book.URI() != "gutenberg://1342" ||
		!slices.Equal(book.Languages, []string{"en"}) ||
		len(book.Authors) != 1 || book.Authors[0] != "Austen, Jane, 1775-1817" ||
		len(book.Subjects) != 2 {
		t.Errorf("unexpected parsed BookRecord: %+v", book)
	}

	if parsed, err := catalog.ParseID("gutenberg://1342"); err != nil || parsed != 1342 {
		t.Errorf("ParseID(gutenberg://1342) = %d, err=%v", parsed, err)
	}
}
