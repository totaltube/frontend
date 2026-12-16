package db

import (
	"context"
	"fmt"
	"log"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dgraph-io/badger/v4"
	"github.com/redis/go-redis/v9"

	"sersh.com/totaltube/frontend/internal"
)

const (
	cachePrefix = "c_"
)

type recreateInfo struct {
	recreateFunction func() ([]byte, error)
	cacheKey         string
	timeout          time.Duration
	extendedTimeout  time.Duration
	doneChannel      chan error
}

var recreatingNow sync.Map
var recreateQueue chan recreateInfo
var innerRecreateQueue chan recreateInfo // extra queue for requests inside recreate functions to avoid deadlock
var badgerReadSem chan struct{}          // semaphore limiting concurrent Badger read transactions
var cacheActiveRecreateWorkers atomic.Int64
var cacheRecreateJobsStarted atomic.Uint64
var cacheAsyncQueueFull atomic.Uint64
var cacheSyncQueueFull atomic.Uint64
var cacheWorkerTimeouts atomic.Uint64
var cacheBadgerReadTimeouts atomic.Uint64

type CacheStats struct {
	RecreateQueueLen   int
	RecreateQueueCap   int
	InnerQueueLen      int
	InnerQueueCap      int
	StoreQueueLen      int
	StoreQueueCap      int
	StoreQueueDrops    uint64
	ActiveWorkers      int64
	JobsStarted        uint64
	AsyncQueueFull     uint64
	SyncQueueFull      uint64
	WorkerTimeouts     uint64
	BadgerReadInUse    int
	BadgerReadCap      int
	BadgerReadTimeouts uint64
}

func CacheStatsSnapshot() CacheStats {
	return CacheStats{
		RecreateQueueLen:   len(recreateQueue),
		RecreateQueueCap:   cap(recreateQueue),
		InnerQueueLen:      len(innerRecreateQueue),
		InnerQueueCap:      cap(innerRecreateQueue),
		StoreQueueLen:      len(cacheStoreQueue),
		StoreQueueCap:      cap(cacheStoreQueue),
		StoreQueueDrops:    atomic.LoadUint64(&cacheStoreDrops),
		ActiveWorkers:      cacheActiveRecreateWorkers.Load(),
		JobsStarted:        cacheRecreateJobsStarted.Load(),
		AsyncQueueFull:     cacheAsyncQueueFull.Load(),
		SyncQueueFull:      cacheSyncQueueFull.Load(),
		WorkerTimeouts:     cacheWorkerTimeouts.Load(),
		BadgerReadInUse:    len(badgerReadSem),
		BadgerReadCap:      cap(badgerReadSem),
		BadgerReadTimeouts: cacheBadgerReadTimeouts.Load(),
	}
}

func isInnerRecreateKey(cacheKey string) bool {
	return strings.HasPrefix(cacheKey, "in:")
}

func getRecreateQueue(cacheKey string) chan recreateInfo {
	if isInnerRecreateKey(cacheKey) {
		return innerRecreateQueue
	}
	return recreateQueue
}

func triggerAsyncRecreate(
	cacheKey string,
	timeout, extendedTimeout time.Duration,
	recreate func() ([]byte, error),
) {
	if _, loaded := recreatingNow.LoadOrStore(cacheKey, struct{}{}); loaded {
		return
	}

	job := recreateInfo{
		recreateFunction: recreate,
		cacheKey:         cacheKey,
		timeout:          timeout,
		extendedTimeout:  extendedTimeout,
	}

	select {
	case getRecreateQueue(cacheKey) <- job:
	default:
		cacheAsyncQueueFull.Add(1)
		recreatingNow.Delete(cacheKey)
		log.Printf("async cache recreate queue full for %s", cacheKey)
	}
}

func recreateJob(job recreateInfo) {
	var err error
	var doneChannelClosed int32 // атомарный флаг для защиты от двойного закрытия канала
	cacheRecreateJobsStarted.Add(1)
	cacheActiveRecreateWorkers.Add(1)
	defer func() {
		cacheActiveRecreateWorkers.Add(-1)
		defer recreatingNow.Delete(job.cacheKey)
		if r := recover(); r != nil {
			log.Println("recover in cache recreate worker: ", r)
			debug.PrintStack()
			err = fmt.Errorf("panic in recreate: %v", r)
		}
		if job.doneChannel != nil && atomic.CompareAndSwapInt32(&doneChannelClosed, 0, 1) {
			// Отправляем ошибку (или nil) и закрываем канал
			select {
			case job.doneChannel <- err:
			default:
				// Канал может быть уже закрыт или заполнен
			}
			close(job.doneChannel)
		}
	}()

	_, err = recreateAndStore(job.cacheKey, job.timeout, job.extendedTimeout, job.recreateFunction)
	if err != nil && !strings.Contains(err.Error(), "not found") && err.Error() != "custom response" {
		log.Println(err)
	}
}

func recreateWorker() {
	for job := range recreateQueue {
		recreateJob(job)
	}
}
func innerRecreateWorker() {
	for job := range innerRecreateQueue {
		recreateJob(job)
	}
}

func launchCacheWorkers() {
	recreateQueue = make(chan recreateInfo, internal.Config.General.RecreateWorkers*10)
	innerRecreateQueue = make(chan recreateInfo, internal.Config.General.InnerRecreateWorkers+10) // extra queue for requests inside recreate functions to avoid deadlock
	badgerConcurrency := int(internal.Config.General.BadgerReadConcurrency)
	if badgerConcurrency <= 0 {
		badgerConcurrency = 64
	}
	badgerReadSem = make(chan struct{}, badgerConcurrency)
	initAsyncCacheStoreWorkers(int(internal.Config.General.RecreateWorkers))
	for i := 0; i < int(internal.Config.General.RecreateWorkers); i++ {
		go recreateWorker()
	}
	for i := 0; i < int(internal.Config.General.InnerRecreateWorkers); i++ {
		go innerRecreateWorker()
	}
}

type cacheUpdate struct {
	done chan struct{}
}

var cacheUpdates sync.Map

func readFromBadgerCache(key, expireKey []byte) (data []byte, ttlLeft time.Duration, expiresAt time.Time, found bool, expired bool, err error) {
	if bdb == nil {
		return nil, 0, time.Time{}, false, false, nil
	}
	var expire time.Time

	// Limit concurrent Badger read transactions to reduce contention.
	// Timeout prevents goroutine accumulation when Badger I/O is saturated (e.g. during compaction).
	select {
	case badgerReadSem <- struct{}{}:
	case <-time.After(5 * time.Second):
		cacheBadgerReadTimeouts.Add(1)
		return nil, 0, time.Time{}, false, false, fmt.Errorf("badger read semaphore timeout")
	}
	defer func() { <-badgerReadSem }()

	err = bdb.View(func(txn *badger.Txn) error {
		item, e := txn.Get(key)
		if e == badger.ErrKeyNotFound {
			return e // ключ не найден
		}
		if e != nil {
			return e // любая другая ошибка Badger
		}
		val, e2 := item.ValueCopy(nil)
		if e2 != nil {
			return e2
		}
		data = val
		if expiresAt := item.ExpiresAt(); expiresAt > 0 {
			ttlLeft = time.Until(time.Unix(int64(expiresAt), 0))
		}

		// Читаем expireKey, если он есть
		itemExp, e3 := txn.Get(expireKey)
		if e3 == badger.ErrKeyNotFound {
			// значит, TTL не ставили
			return nil
		}
		if e3 != nil {
			return e3
		}
		expBytes, e4 := itemExp.ValueCopy(nil)
		if e4 != nil {
			return e4
		}
		t, e5 := time.Parse(time.RFC3339, string(expBytes))
		if e5 == nil {
			expire = t
		}
		return nil
	})
	if err == badger.ErrKeyNotFound {
		// Ключа (или expireKey) нет в базе
		return nil, 0, time.Time{}, false, false, nil
	}
	if err != nil {
		// Любая другая ошибка
		return nil, 0, time.Time{}, false, false, err
	}

	// Если дошли сюда, значит данные найдены
	found = true
	// Проверяем, не просрочены ли
	if !expire.IsZero() && time.Now().After(expire) {
		expired = true
	}
	return data, ttlLeft, expire, found, expired, nil
}

// GetCachedTimeout gets cached data with timeout
func GetCachedTimeout(
	cacheKey string,
	timeout, extendedTimeout time.Duration,
	recreate func() ([]byte, error),
	bypassCache bool,
) (result []byte, err error) {

	key := []byte(cachePrefix + cacheKey)
	expireKey := []byte(cachePrefix + "_exp_" + cacheKey)

	for {
		// 1. Проверяем, не занята ли уже кем-то реконструкция кэша
		updatePtr, loaded := cacheUpdates.LoadOrStore(cacheKey, &cacheUpdate{done: make(chan struct{})})
		update := updatePtr.(*cacheUpdate)

		if loaded {
			// Другая горутина занимается обновлением этого ключа
			// Ждём с таймаутом, чтобы не блокироваться навсегда при panic/deadlock
			select {
			case <-update.done:
				// Обновление завершено, продолжаем
			case <-time.After(time.Second * 30):
				cacheUpdates.Delete(cacheKey)
				continue
			}

			// После ожидания повторно читаем кэш и, если все еще промах,
			// пробуем еще раз зайти в critical section через LoadOrStore.
			// Это предотвращает лавину параллельных recreate после одного wait.
			if !bypassCache {
				if data, ok := getL0(cacheKey); ok {
					return data, nil
				}

				if data, found, expired := redisGetPageCache(cacheKey); found {
					if expired {
						triggerAsyncRecreate(cacheKey, timeout, extendedTimeout, recreate)
					}
					return data, nil
				}

				data, _, _, found, expired, err := readFromBadgerCache(key, expireKey)
				if err != nil {
					return nil, err
				}
				if found && !expired {
					return data, nil
				}
			}
			continue
		}

		// Мы "первые" — берём на себя обновление
		defer func() {
			// Восстанавливаемся от паники, чтобы всегда закрыть канал
			if r := recover(); r != nil {
				log.Printf("panic in cache recreate for %s: %v\n%s", cacheKey, r, debug.Stack())
				err = fmt.Errorf("panic in cache recreate: %v", r)
			}
			// В любом случае по выходу разблокируем других
			close(update.done)
			cacheUpdates.Delete(cacheKey)
		}()

		// 2. Сразу читаем из кэша, если bypassCache = false
		if !bypassCache {
			// L0 first: it holds the latest local render that may not be flushed
			// to Redis yet (e.g. right after ?nocache=1), so it is never older.
			if data, ok := getL0(cacheKey); ok {
				return data, nil
			}

			if data, found, expired := redisGetPageCache(cacheKey); found {
				if expired {
					triggerAsyncRecreate(cacheKey, timeout, extendedTimeout, recreate)
				}
				return data, nil
			}

			data, ttlLeft, expiresAt, found, expired, _ := readFromBadgerCache(key, expireKey)
			if found {
				// Backfill Redis без продления hard TTL из Badger.
				if ttlLeft > 0 {
					enqueueCacheStore(cacheStoreJob{
						cacheKey:    cacheKey,
						data:        cloneBytes(data),
						ttlOverride: ttlLeft,
						expiresAt:   expiresAt,
						writeRedis:  true,
					})
				}
				if expired {
					triggerAsyncRecreate(cacheKey, timeout, extendedTimeout, recreate)
				}
				return data, nil
			}
			// Иначе надо пересоздавать (либо не найден, либо просрочен)
		}

		// 3. Пересоздаём через очередь воркеров. Для in:* используем
		// отдельную очередь, чтобы вложенные recreate не заблокировали сами себя.
		done := make(chan error, 1)
		job := recreateInfo{
			recreateFunction: recreate,
			cacheKey:         cacheKey,
			timeout:          timeout,
			extendedTimeout:  extendedTimeout,
			doneChannel:      done,
		}

		startTime := time.Now()

		// Отправляем job в очередь с таймаутом, чтобы не блокироваться навсегда при зависших воркерах
		select {
		case getRecreateQueue(cacheKey) <- job:
			// Job отправлен, ждём результата с таймаутом
			select {
			case err = <-done:
				// Результат получен
			case <-time.After(time.Second * 30):
				// Таймаут ожидания результата от воркера
				cacheWorkerTimeouts.Add(1)
				log.Printf("cache recreate worker timeout for %s", cacheKey)
				err = fmt.Errorf("cache recreate worker timeout")
			}
		case <-time.After(time.Second * 5):
			cacheSyncQueueFull.Add(1)
			// Очередь полна - проверяем L0 (вдруг другая горутина уже пересоздала этот ключ)
			if data, ok := getL0(cacheKey); ok {
				return data, nil
			}
			log.Printf("cache recreate queue full for %s", cacheKey)
			err = fmt.Errorf("cache recreate queue full")
		}

		if elapsed := time.Since(startTime); elapsed > time.Second*5 {
			log.Println(cacheKey, "too long time to recreate: ", elapsed, err)
		}
		if err != nil {
			return nil, err
		}

		if data, ok := getL0(cacheKey); ok {
			return data, nil
		}

		data, _, _, found, expired, readErr := readFromBadgerCache(key, expireKey)
		if readErr != nil {
			return nil, readErr
		}
		if found && !expired {
			return data, nil
		}

		// Последний шанс — проверить Redis (актуально для Redis-only режима)
		if data, found, expired := redisGetPageCache(cacheKey); found && !expired {
			return data, nil
		}

		return nil, fmt.Errorf("cache recreate finished without readable value for %s", cacheKey)
	}
}

// GetCachedOnly returns cached data without triggering recreate or storing anything new.
func GetCachedOnly(cacheKey string) (result []byte, found bool, expired bool, err error) {
	key := []byte(cachePrefix + cacheKey)
	expireKey := []byte(cachePrefix + "_exp_" + cacheKey)

	if data, ok := getL0(cacheKey); ok {
		return data, true, false, nil
	}

	if data, found, expired := redisGetPageCache(cacheKey); found {
		return data, true, expired, nil
	}

	result, _, _, found, expired, err = readFromBadgerCache(key, expireKey)
	if err != nil {
		return nil, false, false, err
	}
	if !found {
		return nil, false, false, nil
	}

	return result, true, expired, nil
}

func recreateAndStore(
	cacheKey string,
	timeout, extendedTimeout time.Duration,
	recreate func() ([]byte, error),
) ([]byte, error) {
	result, err := recreate()
	if err != nil {
		return nil, err
	}

	// Публикуем короткоживущий L0 сразу после recreate,
	// чтобы ожидающие горутины получили данные без ожидания Badger.
	setL0(cacheKey, result)

	key := []byte(cachePrefix + cacheKey)
	expireKey := []byte(cachePrefix + "_exp_" + cacheKey)

	enqueueCacheStore(cacheStoreJob{
		cacheKey:        cacheKey,
		key:             cloneBytes(key),
		expireKey:       cloneBytes(expireKey),
		data:            cloneBytes(result),
		timeout:         timeout,
		extendedTimeout: extendedTimeout,
		writeBadger:     bdb != nil, // write to Badger only when it is available
		writeRedis:      true,
	})

	// Возвращаем ответ сразу, запись в Badger происходит асинхронно в batch worker.
	return result, nil
}

var clearCacheMutex sync.Mutex

// ClearCacheByPrefix clears cache by prefix
// clearRedisPageCache deletes all rendered-page cache entries under the
// given prefix from Redis (SCAN + DEL batches).
func clearRedisPageCache(prefix string) (err error) {
	if rdb == nil {
		return nil
	}
	pattern := redisKey(redisKeyPrefixPage, prefix) + "*"
	ctx := context.Background()
	var cursor uint64
	for {
		var keys []string
		keys, cursor, err = rdb.Scan(ctx, cursor, pattern, 1000).Result()
		if err != nil {
			if err == redis.Nil {
				err = nil
			}
			return err
		}
		if len(keys) > 0 {
			if delErr := rdb.Del(ctx, keys...).Err(); delErr != nil && delErr != redis.Nil {
				return delErr
			}
		}
		if cursor == 0 {
			break
		}
	}
	return nil
}

func ClearCacheByPrefix(prefix string) (err error) {
	clearCacheMutex.Lock()
	defer clearCacheMutex.Unlock()

	// Redis-only mode: use SCAN + DEL
	if bdb == nil {
		return clearRedisPageCache(prefix)
	}

	var (
		Prefix      = []byte(cachePrefix + prefix)
		collectSize = 10000
	)

	opts := badger.DefaultIteratorOptions
	opts.AllVersions = false
	opts.PrefetchValues = false

	startKey := Prefix
	for {
		var keysToDelete [][]byte

		// Read up to 10,000 keys in a View transaction
		err = bdb.View(func(txn *badger.Txn) error {
			it := txn.NewIterator(opts)
			defer it.Close()

			it.Seek(startKey)
			count := 0
			for it.ValidForPrefix(Prefix) && count < collectSize {
				key := it.Item().KeyCopy(nil)
				keysToDelete = append(keysToDelete, key)
				count++
				it.Next()
			}
			return nil
		})
		if err != nil {
			return err
		}

		// If there are no keys, exit
		if len(keysToDelete) == 0 {
			break
		}

		// Delete collected keys
		err = bdb.Update(func(txn *badger.Txn) error {
			for _, key := range keysToDelete {
				if err := txn.Delete(key); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}

		// If we did not collect a full "batch" of 10,000 keys,
		// it means the keys are finished — exit.
		if len(keysToDelete) < collectSize {
			break
		}

		// Otherwise, form a new startKey for the next iteration.
		// Since all keys are sorted, we can take the last deleted key
		// and add a 0x00 byte to it to guarantee moving forward.
		lastKey := keysToDelete[len(keysToDelete)-1]
		startKey = append(lastKey, 0x00)
	}

	return nil
}
