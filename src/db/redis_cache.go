package db

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"

	"sersh.com/totaltube/frontend/internal"
)

const (
	redisKeyPrefixPage        = "cache:"
	redisKeyPrefixAPINegative = "neg:api:"
)

var rdb *redis.Client
var redisShuttingDown atomic.Bool

func initRedis() {
	redisShuttingDown.Store(false)
	initRedisCodec()

	if !internal.Config.Database.RedisEnabled {
		return
	}

	rdb = redis.NewClient(&redis.Options{
		Addr:         internal.Config.Database.RedisAddr,
		Username:     internal.Config.Database.RedisUsername,
		Password:     internal.Config.Database.RedisPassword,
		DB:           internal.Config.Database.RedisDB,
		DialTimeout:  time.Duration(internal.Config.Database.RedisDialTimeout),
		ReadTimeout:  time.Duration(internal.Config.Database.RedisReadTimeout),
		WriteTimeout: time.Duration(internal.Config.Database.RedisWriteTimeout),
		PoolSize:     internal.Config.Database.RedisPoolSize,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		log.Println("redis disabled due to ping error:", err)
		rdb = nil
		return
	}
}

func closeRedis() {
	redisShuttingDown.Store(true)

	// rdb не обнуляем: фоновые записи кэша (cacheStoreBatchWorker), сессии и
	// очистка читают rdb без блокировки, и nil посреди их вызова ронял процесс
	// при выходе (PoolStats на nil). Закрытый клиент безопасно отвечает
	// redis.ErrClosed.
	if rdb != nil {
		if err := rdb.Close(); err != nil {
			log.Println(err)
		}
	}

	closeRedisCodec()
}

func redisKey(prefix, key string) string {
	if internal.Config == nil {
		return prefix + key
	}
	return internal.Config.Database.RedisPrefix + prefix + key
}

func redisGetBytes(key string) ([]byte, bool, error) {
	if redisShuttingDown.Load() {
		return nil, false, nil
	}
	if rdb == nil {
		return nil, false, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	started := time.Now()
	val, err := rdb.Get(ctx, key).Bytes()
	if err == redis.Nil || err == redis.ErrClosed {
		return nil, false, nil
	}
	if err != nil {
		stats := rdb.PoolStats()
		log.Printf(
			"redis get error: key=%s kind=%s addr=%s dur=%s pool(total=%d idle=%d stale=%d timeout=%d) err=%v",
			key,
			redisKeyKind(key),
			internal.Config.Database.RedisAddr,
			time.Since(started),
			stats.TotalConns,
			stats.IdleConns,
			stats.StaleConns,
			stats.Timeouts,
			err,
		)
		return nil, false, err
	}
	decoded, err := decodeRedisPayload(val)
	if err != nil {
		return nil, false, err
	}
	return decoded, true, nil
}

func redisSetBytes(key string, data []byte, ttl time.Duration) error {
	if redisShuttingDown.Load() {
		return nil
	}
	if rdb == nil {
		return nil
	}
	encoded, err := encodeRedisPayload(data)
	if err != nil {
		return err
	}
	if ttl <= 0 {
		ttl = time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	started := time.Now()
	err = rdb.Set(ctx, key, encoded, ttl).Err()
	if err == redis.ErrClosed {
		// Процесс завершается: запись в кэш просто пропускаем.
		return nil
	}
	if err != nil {
		stats := rdb.PoolStats()
		log.Printf(
			"redis set error: key=%s kind=%s addr=%s dur=%s payload=%d ttl=%s pool(total=%d idle=%d stale=%d timeout=%d) err=%v",
			key,
			redisKeyKind(key),
			internal.Config.Database.RedisAddr,
			time.Since(started),
			len(encoded),
			ttl,
			stats.TotalConns,
			stats.IdleConns,
			stats.StaleConns,
			stats.Timeouts,
			err,
		)
	}
	return err
}

func redisKeyKind(key string) string {
	if strings.Contains(key, redisKeyPrefixPage) {
		return "page-cache"
	}
	if strings.Contains(key, redisKeyPrefixAPINegative) {
		return "api-negative-cache"
	}
	return "unknown"
}

// GetAPINegativeCache returns the cached HTTP status, or zero on a miss.
func GetAPINegativeCache(key string) int {
	if key == "" {
		return 0
	}
	data, found, err := redisGetBytes(redisKey(redisKeyPrefixAPINegative, key))
	if err != nil || !found {
		return 0
	}
	return apiNegativeCacheStatus(data)
}

func apiNegativeCacheStatus(data []byte) int {
	if string(data) == "410" {
		return http.StatusGone
	}
	// Legacy entries contain "1" and represent ordinary missing content.
	return http.StatusNotFound
}

func SetAPINegativeCache(key string, status int, ttl time.Duration) {
	if key == "" || ttl <= 0 {
		return
	}
	data := []byte("1")
	if status == http.StatusGone {
		data = []byte("410")
	}
	_ = redisSetBytes(redisKey(redisKeyPrefixAPINegative, key), data, ttl)
}

type cacheEnvelope struct {
	Data      []byte    `json:"d"`
	ExpiresAt time.Time `json:"e"`
}

func redisGetPageCache(cacheKey string) ([]byte, bool, bool) {
	data, found, err := redisGetBytes(redisKey(redisKeyPrefixPage, cacheKey))
	if err != nil {
		log.Println("redis page-cache read error:", err)
		return nil, false, false
	}
	if !found {
		return nil, false, false
	}

	var env cacheEnvelope
	if err = json.Unmarshal(data, &env); err != nil {
		log.Println("redis page-cache decode error:", err)
		return nil, false, false
	}
	if time.Now().After(env.ExpiresAt) {
		return env.Data, true, true
	}
	return env.Data, true, false
}

func redisSetPageCache(cacheKey string, data []byte, timeout, extendedTimeout time.Duration) {
	if rdb == nil {
		// No redis client: the write is a no-op (redisSetBytes would skip it
		// anyway). Returning here also avoids the internal.Config
		// dereference in redisKey() from the background batch store workers,
		// which run for the process lifetime.
		return
	}
	redisSetPageCacheWithTTLAndExpires(cacheKey, data, timeout+extendedTimeout, time.Now().Add(timeout))
}

func redisSetPageCacheWithTTL(cacheKey string, data []byte, ttl time.Duration) {
	redisSetPageCacheWithTTLAndExpires(cacheKey, data, ttl, time.Now().Add(ttl))
}

func redisSetPageCacheWithTTLAndExpires(cacheKey string, data []byte, ttl time.Duration, expiresAt time.Time) {
	if rdb == nil {
		// Same as redisSetPageCache: nothing to write, no config dereference
		// needed (this is also reachable from the batch store workers).
		return
	}
	if ttl <= 0 {
		return
	}
	if expiresAt.IsZero() {
		expiresAt = time.Now().Add(ttl)
	}

	env := cacheEnvelope{
		Data:      cloneBytes(data),
		ExpiresAt: expiresAt,
	}
	payload, err := json.Marshal(env)
	if err != nil {
		log.Println("redis page-cache encode error:", err)
		return
	}
	if err = redisSetBytes(redisKey(redisKeyPrefixPage, cacheKey), payload, ttl); err != nil {
		log.Println("redis page-cache write error:", err)
	}
}
