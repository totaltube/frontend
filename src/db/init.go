package db

import (
	"log"
	"math/rand"
	"strings"
	"time"

	"github.com/dgraph-io/badger/v4"

	"sersh.com/totaltube/frontend/helpers"
	"sersh.com/totaltube/frontend/internal"
)

var bdb *badger.DB

// InitDB initializes the database
func InitDB() {
	rand.Seed(time.Now().UnixNano())
	initRedis()
	launchCacheWorkers()

	// When Redis is enabled, BadgerDB is not needed for cache or sessions.
	// Skip opening BadgerDB entirely.
	if internal.Config.Database.RedisEnabled && rdb != nil {
		log.Println("Redis mode: BadgerDB disabled")
		return
	}

	var err error
	for {
		if internal.Config.Database.LowMemory {
			// low memory options
			options := badger.DefaultOptions(internal.Config.Database.Path).
				WithDetectConflicts(internal.Config.Database.DetectConflicts).
				WithValueLogFileSize(500 << 20). // 500 MB
				WithIndexCacheSize(50 << 20).    // 50 MB
				WithBlockCacheSize(10 << 20).    // 10 MB
				WithValueThreshold(10 << 10).    // 10 KB
				WithNumMemtables(2).
				WithSyncWrites(internal.Config.Database.SyncWrites).
				WithLoggingLevel(badger.WARNING).
				WithVerifyValueChecksum(true)
			bdb, err = badger.Open(options)
		} else {
			options := badger.DefaultOptions(internal.Config.Database.Path).
				WithDetectConflicts(internal.Config.Database.DetectConflicts).
				WithSyncWrites(internal.Config.Database.SyncWrites).
				WithIndexCacheSize(2000 << 20). // 2 GB
				WithBlockCacheSize(512 << 20).  // 512 MB
				WithNumMemtables(2).
				WithNumLevelZeroTables(2).
				WithNumLevelZeroTablesStall(5).
				WithValueThreshold(10 << 10). // 10 KB
				WithNumCompactors(2).         // reduce compaction I/O pressure
				WithLoggingLevel(badger.WARNING).
				WithVerifyValueChecksum(true)
			bdb, err = badger.Open(options)
		}
		if err != nil {
			// Waiting until not closed process will close the database.
			if strings.Contains(err.Error(), "Cannot acquire directory lock") {
				log.Println("waiting for database unlocking...")
				time.Sleep(time.Millisecond * 200)
				continue
			}
		}
		break
	}
	if err != nil {
		log.Fatalln("Badger DB initialization error:", err, "Try to remove files from db directory",
			internal.Config.Database.Path, "if nothing helps")
	}
	// Garbage collector
	go func() {
		for {
			time.Sleep(time.Second*30 + time.Second*time.Duration(rand.Intn(10)))
			func() {
				helpers.KeyMutex.Lock("db_operations_lock")
				defer helpers.KeyMutex.Unlock("db_operations_lock")
				defer func() {
					if r := recover(); r != nil {
						log.Println("recover in badger db maintenance", r)
					}
				}()
				// Запускаем GC до тех пор, пока он не вернёт ошибку badger.ErrNoRewrite
				for {
					err := bdb.RunValueLogGC(0.01)
					if err == badger.ErrNoRewrite {
						break
					}
					if err != nil {
						log.Println("Ошибка очистки badger: ", err)
						break
					}
				}
			}()
		}
	}()

	if internal.Config.Database.DebugBadger {
		go func() {
			log.Println("Badger DB debug started")
			log.Println("Histogram for all keys")
			bdb.PrintHistogram(nil)
			log.Println("Histogram for s_ prefix")
			bdb.PrintHistogram([]byte("s_"))
			log.Println("Histogram for c_ prefix")
			bdb.PrintHistogram([]byte("c_"))
			log.Println("Levels")
			helpers.DumpJSON(bdb.Levels())
			onDisk, uncompressed := bdb.EstimateSize([]byte("c_"))
			log.Println("Size of c_ prefix on disk:", onDisk, "uncompressed:", uncompressed)
		}()
	}
}

// BeforeClose closes the database before the server is closed
func BeforeClose() {
	closeRedis()
	if bdb != nil {
		err := bdb.Close()
		if err != nil {
			log.Println(err)
		}
	}
}
