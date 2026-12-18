package engine_test

import (
	"context"
	"errors"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/badgerview/internal/engine"
	"github.com/tinywideclouds.com/badgerview/pkg/schema"
)

func TestRegistry_MountListStoresCloseAndUnknownStore(t *testing.T) {
	ctx := context.Background()
	ownedDB, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	if err != nil {
		t.Fatalf("badger.Open failed: %v", err)
	}
	callerDB := openTestBadger(t)

	reg := engine.NewRegistry(engine.Options{})
	if err := reg.Mount("owned", ownedDB, true, schema.Descriptor{}); err != nil {
		t.Fatalf("Mount(owned) failed: %v", err)
	}
	if err := reg.Mount("caller", callerDB, false, schema.Descriptor{}); err != nil {
		t.Fatalf("Mount(caller) failed: %v", err)
	}

	stores := reg.ListStores()
	if len(stores) != 2 || stores[0].Name != "owned" || stores[1].Name != "caller" {
		t.Fatalf("unexpected ListStores: %+v", stores)
	}

	_, err = reg.ExploreTree(ctx, "does-not-exist", "", ":")
	if !errors.Is(err, engine.ErrStoreNotFound) {
		t.Fatalf("expected ErrStoreNotFound, got %v", err)
	}

	if err := reg.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if !ownedDB.IsClosed() {
		t.Errorf("expected owned DB to be closed by Registry.Close()")
	}
	if callerDB.IsClosed() {
		t.Errorf("expected caller-owned DB to stay open after Registry.Close()")
	}
}
