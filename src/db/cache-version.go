package db

import (
	"context"
	"log"
	"time"

	"github.com/dgraph-io/badger/v4"
	"github.com/redis/go-redis/v9"

	"sersh.com/totaltube/frontend/internal"
)

// PageCacheSchemaVersion must be bumped whenever the format of cached pages
// changes in a way that makes previously cached HTML invalid or unsafe.
// On startup the recorded version is compared against this value and the
// whole rendered-page cache is flushed automatically on mismatch.
// History:
//   "2" — dynamic block markers (<data class="_dynamic">) became HMAC-signed;
//         unsigned markers from earlier versions are no longer executed.
const PageCacheSchemaVersion = "2"

// Stored inside the badger page-cache namespace (c_): it is deleted together
// with the flush and re-written right after, so a failed flush leaves no
// marker and the flush retries on the next start.
const pageCacheSchemaVersionBadgerKey = cachePrefix + "sys:page_cache_schema_version"

// Stored outside the flushed Redis namespace as {RedisPrefix}sys:...
const pageCacheSchemaVersionRedisKey = "sys:page_cache_schema_version"

// EnsurePageCacheSchemaVersion compares the schema version recorded in every
// active page-cache store with PageCacheSchemaVersion and flushes the
// rendered-page cache on mismatch. Sessions, API negative cache and other
// namespaces are untouched. Call it once at startup, before serving traffic;
// it is a cheap no-op when versions match.
func EnsurePageCacheSchemaVersion() {
	if bdb != nil {
		ensureBadgerPageCacheSchemaVersion()
	}
	if rdb != nil {
		ensureRedisPageCacheSchemaVersion()
	}
}

func ensureBadgerPageCacheSchemaVersion() {
	var current string
	err := bdb.View(func(txn *badger.Txn) error {
		item, err := txn.Get([]byte(pageCacheSchemaVersionBadgerKey))
		if err != nil {
			return err
		}
		val, err := item.ValueCopy(nil)
		if err != nil {
			return err
		}
		current = string(val)
		return nil
	})
	if err == nil && current == PageCacheSchemaVersion {
		return
	}
	log.Printf("page cache schema version changed (%q -> %q), flushing rendered-page cache", current, PageCacheSchemaVersion)
	if err = ClearCacheByPrefix(""); err != nil {
		log.Println("page cache flush failed, will retry on next start:", err)
		return
	}
	err = bdb.Update(func(txn *badger.Txn) error {
		return txn.SetEntry(badger.NewEntry([]byte(pageCacheSchemaVersionBadgerKey), []byte(PageCacheSchemaVersion)))
	})
	if err != nil {
		log.Println("failed to store page cache schema version:", err)
	}
}

func ensureRedisPageCacheSchemaVersion() {
	key := internal.Config.Database.RedisPrefix + pageCacheSchemaVersionRedisKey
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	current, err := rdb.Get(ctx, key).Result()
	if err != nil && err != redis.Nil {
		// Fail open: keep serving the existing cache rather than flushing blindly.
		log.Println("page cache schema version check failed:", err)
		return
	}
	if err == nil && current == PageCacheSchemaVersion {
		return
	}
	log.Printf("page cache schema version changed (%q -> %q), flushing redis rendered-page cache", current, PageCacheSchemaVersion)
	if err = clearRedisPageCache(""); err != nil {
		log.Println("redis page cache flush failed, will retry on next start:", err)
		return
	}
	if err = rdb.Set(ctx, key, PageCacheSchemaVersion, 0).Err(); err != nil {
		log.Println("failed to store page cache schema version in redis:", err)
	}
}
