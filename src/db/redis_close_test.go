package db

import (
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"sersh.com/totaltube/frontend/internal"
)

// Закрытие Redis при выходе не должно ронять фоновые записи кэша, которые
// ещё идут: раньше closeRedis обнулял rdb, и PoolStats падал на nil.
func TestRedisCloseDuringWrites(t *testing.T) {
	oldRDB, oldConfig := rdb, internal.Config
	oldShuttingDown := redisShuttingDown.Load()
	// Порт без сервера: Set/Get возвращают ошибку и идут в ветку с PoolStats.
	rdb = redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", DialTimeout: 50 * time.Millisecond, MaxRetries: -1})
	redisShuttingDown.Store(false)
	internal.Config = &internal.ConfigT{Database: internal.Database{RedisCompression: "none"}}
	t.Cleanup(func() {
		rdb, internal.Config = oldRDB, oldConfig
		redisShuttingDown.Store(oldShuttingDown)
	})

	// Записи идут и до, и после закрытия.
	stop := time.Now().Add(150 * time.Millisecond)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for time.Now().Before(stop) {
				_ = redisSetBytes("k", []byte("v"), time.Minute)
				_, _, _ = redisGetBytes("k")
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	closeRedis()
	wg.Wait()

	// Закрытый клиент: запись и чтение — тихий промах, а не ошибка.
	redisShuttingDown.Store(false)
	if err := redisSetBytes("k", []byte("v"), time.Minute); err != nil {
		t.Fatalf("set on closed client: %v", err)
	}
	if _, ok, err := redisGetBytes("k"); ok || err != nil {
		t.Fatalf("get on closed client: ok=%v err=%v", ok, err)
	}
}
