package index_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/tinywideclouds.com/fileindex/internal/db/badgerstore"
	"github.com/tinywideclouds.com/fileindex/internal/index"
)

type countingFS struct {
	inner     fs.FS
	openCount atomic.Int32
}

func (c *countingFS) Open(name string) (fs.File, error) {
	if name != "." {
		c.openCount.Add(1)
	}
	return c.inner.Open(name)
}

func (c *countingFS) ReadDir(name string) ([]fs.DirEntry, error) {
	return fs.ReadDir(c.inner, name)
}

func (c *countingFS) Stat(name string) (fs.FileInfo, error) {
	return fs.Stat(c.inner, name)
}

func TestService_RegisterScopeSkipsIgnoredDirsAndFindsFuzzyUrNammuAndIncrementalMutations(t *testing.T) {
	ctx := context.Background()
	bStore, err := badgerstore.OpenInMemory()
	if err != nil {
		t.Fatalf("OpenInMemory failed: %v", err)
	}
	svc := index.NewService(index.Options{Store: bStore})
	t.Cleanup(func() { _ = svc.Close() })

	memFS := fstest.MapFS{
		"main/sumerian/ur-3/death-of-ur-nammu.md": &fstest.MapFile{
			Data:    []byte("---\ntitle: \"The Death of Ur-Nammu (Ur-Namma A)\"\noverview: \"Royal elegy of Ur-Nammu in the Netherworld.\"\ntags: [\"ur-3\", \"elegy\"]\n---\n# The Death of Ur-Nammu\n"),
			ModTime: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
		},
		"main/sumerian/ur-3/code-of-ur-nammu.md": &fstest.MapFile{
			Data:    []byte("---\ntitle: \"The Code of Ur-Nammu\"\noverview: \"Casuistic laws.\"\ntags: [\"ur-3\", \"law\"]\n---\n# The Code of Ur-Nammu\n"),
			ModTime: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
		},
		"main/chats/chat-1/ledger/logs/main/00000.jsonl": &fstest.MapFile{
			Data: []byte(`{"content":"The Death of Ur-Nammu internal chat log should be ignored"}`),
		},
		"main/.git/HEAD": &fstest.MapFile{
			Data: []byte("ref: refs/heads/main\n"),
		},
	}

	if err := svc.RegisterScope("epic-nodes", memFS); err != nil {
		t.Fatalf("RegisterScope failed: %v", err)
	}

	all, err := svc.Search(ctx, "epic-nodes", "", 10)
	if err != nil || len(all) != 2 {
		t.Fatalf("expected 2 indexed workbench files, got %d (%+v, err=%v)", len(all), all, err)
	}

	hits, err := svc.Search(ctx, "epic-nodes", "The death of Unama", 5)
	if err != nil || len(hits) == 0 {
		t.Fatalf("expected fuzzy matches for 'The death of Unama', got %+v (err=%v)", hits, err)
	}
	if hits[0].Path != "main/sumerian/ur-3/death-of-ur-nammu.md" {
		t.Errorf("expected top hit main/sumerian/ur-3/death-of-ur-nammu.md, got %+v", hits[0])
	}
	if hits[0].URI != "fs://main/sumerian/ur-3/death-of-ur-nammu.md" {
		t.Errorf("unexpected canonical URI: %q", hits[0].URI)
	}

	parsedPath, ok := index.ParseURI(hits[0].URI)
	if !ok || parsedPath != "main/sumerian/ur-3/death-of-ur-nammu.md" {
		t.Errorf("ParseURI round-trip failed: ok=%v path=%q", ok, parsedPath)
	}

	var obs index.Observer = svc
	obs.UpsertFile("epic-nodes", "main/akkadian/epic-of-gilgamesh.md", []byte("---\ntitle: \"Epic of Gilgamesh\"\noverview: \"Standard Babylonian twelve-tablet epic.\"\ntags: [\"akkadian\"]\n---\n# Gilgamesh\n"))

	gilHits, err := svc.Search(ctx, "epic-nodes", "gilgames", 5)
	if err != nil || len(gilHits) == 0 || gilHits[0].Path != "main/akkadian/epic-of-gilgamesh.md" {
		t.Fatalf("expected live upserted Gilgamesh file to match 'gilgames', got %+v (err=%v)", gilHits, err)
	}

	obs.RemoveFile("epic-nodes", "main/akkadian/epic-of-gilgamesh.md")
	afterRm, _ := svc.Search(ctx, "epic-nodes", "gilgamesh", 5)
	if len(afterRm) != 0 {
		t.Errorf("expected removed file not to appear in search, got %+v", afterRm)
	}

	obs.RemovePrefix("epic-nodes", "main/sumerian/ur-3")
	remaining, _ := svc.Search(ctx, "epic-nodes", "", 10)
	if len(remaining) != 0 {
		t.Errorf("expected RemovePrefix('main/sumerian/ur-3') to clear directory entries, got %+v", remaining)
	}
}

func TestService_ColdRestartReusesBadgerWithoutOpeningUnchangedFilesAndReconcilesExternalEdits(t *testing.T) {
	ctx := context.Background()
	wbDir := t.TempDir()
	dbDir := t.TempDir()

	writeWBFile := func(relPath, body string, mtime time.Time) {
		t.Helper()
		full := filepath.Join(wbDir, filepath.FromSlash(relPath))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("MkdirAll failed: %v", err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatalf("WriteFile(%s) failed: %v", relPath, err)
		}
		if err := os.Chtimes(full, mtime, mtime); err != nil {
			t.Fatalf("Chtimes(%s) failed: %v", relPath, err)
		}
	}

	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	writeWBFile(
		"main/sumerian/ur-3/death-of-ur-nammu.md",
		"---\ntitle: \"The Death of Ur-Nammu\"\noverview: \"Initial edition.\"\n---\n# The Death of Ur-Nammu\n",
		t0,
	)
	writeWBFile(
		"main/sumerian/ur-3/code-of-ur-nammu.md",
		"---\ntitle: \"The Code of Ur-Nammu\"\n---\n# The Code of Ur-Nammu\n",
		t0,
	)

	store1, err := badgerstore.Open(dbDir)
	if err != nil {
		t.Fatalf("badgerstore.Open(1) failed: %v", err)
	}
	svc1 := index.NewService(index.Options{Store: store1})
	if err := svc1.RegisterScope("epic-nodes", os.DirFS(wbDir)); err != nil {
		t.Fatalf("svc1.RegisterScope failed: %v", err)
	}
	if err := svc1.Close(); err != nil {
		t.Fatalf("svc1.Close failed: %v", err)
	}

	store2, err := badgerstore.Open(dbDir)
	if err != nil {
		t.Fatalf("badgerstore.Open(2) failed: %v", err)
	}
	now := t0.Add(time.Minute)
	svc2 := index.NewService(index.Options{
		Store:           store2,
		MinSyncInterval: 5 * time.Second,
		Now:             func() time.Time { return now },
	})
	t.Cleanup(func() { _ = svc2.Close() })

	spyFS := &countingFS{inner: os.DirFS(wbDir)}
	if err := svc2.RegisterScope("epic-nodes", spyFS); err != nil {
		t.Fatalf("svc2.RegisterScope failed: %v", err)
	}
	if gotOpens := spyFS.openCount.Load(); gotOpens != 0 {
		t.Fatalf("expected 0 file opens on cold boot when Badger size+mtime match, got %d opens", gotOpens)
	}

	t1 := t0.Add(10 * time.Minute)
	writeWBFile(
		"main/sumerian/ur-3/death-of-ur-nammu.md",
		"---\ntitle: \"The Death of Ur-Nammu (Susa & Nippur Edition)\"\n---\n# Ur-Nammu\n",
		t1,
	)
	if err := os.Remove(filepath.Join(wbDir, "main", "sumerian", "ur-3", "code-of-ur-nammu.md")); err != nil {
		t.Fatalf("Remove(code-of-ur-nammu.md) failed: %v", err)
	}
	writeWBFile(
		"main/sumerian/ur-3/shulgi-hymn-a.md",
		"---\ntitle: \"Šulgi Hymn A (King of the Road)\"\ntags: [\"ur-3\", \"shulgi\"]\n---\n# Šulgi A\n",
		t1,
	)

	debouncedStats, err := svc2.EnsureSynced(ctx, "epic-nodes")
	if err != nil || debouncedStats.Added != 0 || debouncedStats.Updated != 0 {
		t.Fatalf("expected EnsureSynced within MinSyncInterval to debounce, got %+v (err=%v)", debouncedStats, err)
	}

	now = now.Add(6 * time.Second)
	stats, err := svc2.EnsureSynced(ctx, "epic-nodes")
	if err != nil {
		t.Fatalf("EnsureSynced after interval failed: %v", err)
	}
	if stats.Added != 1 || stats.Updated != 1 || stats.Removed != 1 {
		t.Errorf("expected SyncStats{Added:1, Updated:1, Removed:1}, got %+v", stats)
	}

	shulgiHits, _ := svc2.Search(ctx, "epic-nodes", "sulgi king road", 5)
	if len(shulgiHits) == 0 || shulgiHits[0].Path != "main/sumerian/ur-3/shulgi-hymn-a.md" {
		t.Errorf("expected external addition shulgi-hymn-a.md to match 'sulgi king road', got %+v", shulgiHits)
	}

	urHits, _ := svc2.Search(ctx, "epic-nodes", "The death of Unama", 5)
	if len(urHits) == 0 || urHits[0].Title != "The Death of Ur-Nammu (Susa & Nippur Edition)" {
		t.Errorf("expected updated title on death-of-ur-nammu.md, got %+v", urHits)
	}
}
