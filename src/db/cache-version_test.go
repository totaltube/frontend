package db

import (
	"os"
	"testing"
	"time"

	"github.com/dgraph-io/badger/v4"
)

// openVersionTestDB swaps bdb for a fresh temporary badger instance and
// returns a restore func.
func openVersionTestDB(t *testing.T) func() {
	t.Helper()
	dir, err := os.MkdirTemp("", "ttt-cache-version-")
	if err != nil {
		t.Fatal(err)
	}
	db, err := badger.Open(badger.DefaultOptions(dir).WithLoggingLevel(badger.WARNING))
	if err != nil {
		t.Fatal(err)
	}
	oldBDB := bdb
	bdb = db
	return func() {
		bdb = oldBDB
		_ = db.Close()
		_ = os.RemoveAll(dir)
	}
}

func setBadgerPageEntry(t *testing.T, key, value string) {
	t.Helper()
	err := bdb.Update(func(txn *badger.Txn) error {
		e := badger.NewEntry([]byte(cachePrefix+key), []byte(value)).WithTTL(time.Hour)
		return txn.SetEntry(e)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func badgerKeyExists(t *testing.T, key string) bool {
	t.Helper()
	found := false
	err := bdb.View(func(txn *badger.Txn) error {
		_, err := txn.Get([]byte(key))
		if err == badger.ErrKeyNotFound {
			return nil
		}
		found = err == nil
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestEnsurePageCacheSchemaVersionFlushesAndMarks(t *testing.T) {
	restore := openVersionTestDB(t)
	defer restore()

	// Simulate an old cache: entries exist, no schema marker (pre-versioning DB).
	setBadgerPageEntry(t, "search:host:en:key1", "<html>old</html>")

	EnsurePageCacheSchemaVersion()

	if badgerKeyExists(t, cachePrefix+"search:host:en:key1") {
		t.Fatal("stale page entries must be flushed on version mismatch")
	}
	if !badgerKeyExists(t, pageCacheSchemaVersionBadgerKey) {
		t.Fatal("schema marker must be written after flush")
	}

	// Second run with matching marker must be a no-op: new entries survive.
	setBadgerPageEntry(t, "search:host:en:key2", "<html>fresh</html>")
	EnsurePageCacheSchemaVersion()
	if !badgerKeyExists(t, cachePrefix+"search:host:en:key2") {
		t.Fatal("matching schema version must not flush the page cache")
	}
}

func TestEnsurePageCacheSchemaVersionFlushesOnVersionChange(t *testing.T) {
	restore := openVersionTestDB(t)
	defer restore()

	// Marker present but outdated.
	err := bdb.Update(func(txn *badger.Txn) error {
		return txn.Set([]byte(pageCacheSchemaVersionBadgerKey), []byte("1"))
	})
	if err != nil {
		t.Fatal(err)
	}
	setBadgerPageEntry(t, "video:host:en:key", "<html>old</html>")

	EnsurePageCacheSchemaVersion()

	if badgerKeyExists(t, cachePrefix+"video:host:en:key") {
		t.Fatal("outdated schema marker must trigger a flush")
	}
	if !badgerKeyExists(t, pageCacheSchemaVersionBadgerKey) {
		t.Fatal("schema marker must be rewritten after flush")
	}
}
