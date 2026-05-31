package db

import (
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dgraph-io/badger/v4"
)

const (
	// cacheStoreBatchSize — максимальный размер одного flush в Badger.
	// При достижении этого размера батч пишется немедленно.
	cacheStoreBatchSize = 150

	// cacheStoreFlushInterval — максимальное время ожидания до flush,
	// даже если батч ещё не достиг cacheStoreBatchSize.
	cacheStoreFlushInterval = time.Second

	// l0MaxTTL — аварийный TTL L0-записей.
	// В штатном режиме записи удаляются сразу после завершения batch flush.
	l0MaxTTL = 60 * time.Second
)

// cacheStoreQueue — очередь асинхронных операций записи в Badger.
var cacheStoreQueue chan cacheStoreJob

// l0Cache — короткоживущий in-memory слой перед flush в Badger.
// Используется для мгновенной выдачи данных ожидающим горутинам.
var l0Cache sync.Map

// cacheStoreDrops — счётчик дропов при переполнении очереди записи.
var cacheStoreDrops uint64

// l0Entry хранит значение и защитный срок жизни (fallback cleanup).
type l0Entry struct {
	data      []byte
	expiresAt time.Time
}

// cacheStoreJob описывает одну запись, которую нужно отправить в Badger.
type cacheStoreJob struct {
	cacheKey        string
	key             []byte
	expireKey       []byte
	data            []byte
	timeout         time.Duration
	extendedTimeout time.Duration
	ttlOverride     time.Duration
	expiresAt       time.Time
	writeBadger     bool
	writeRedis      bool
}

// cloneBytes создаёт копию среза, чтобы избежать aliasing
// между request-path и фоновым writer'ом.
func cloneBytes(data []byte) []byte {
	if data == nil {
		return nil
	}
	cloned := make([]byte, len(data))
	copy(cloned, data)
	return cloned
}

// setL0 публикует результат recreate в L0 до фоновой записи в Badger.
func setL0(cacheKey string, data []byte) {
	l0Cache.Store(cacheKey, l0Entry{
		data:      cloneBytes(data),
		expiresAt: time.Now().Add(l0MaxTTL),
	})
}

// getL0 читает значение из L0 и выполняет lazy cleanup протухших записей.
func getL0(cacheKey string) ([]byte, bool) {
	v, ok := l0Cache.Load(cacheKey)
	if !ok {
		return nil, false
	}

	entry, ok := v.(l0Entry)
	if !ok {
		l0Cache.Delete(cacheKey)
		return nil, false
	}

	if time.Now().After(entry.expiresAt) {
		l0Cache.Delete(cacheKey)
		return nil, false
	}

	return cloneBytes(entry.data), true
}

// deleteL0 удаляет запись из L0 по ключу.
func deleteL0(cacheKey string) {
	l0Cache.Delete(cacheKey)
}

// initAsyncCacheStoreWorkers инициализирует очередь и запускает batch workers.
func initAsyncCacheStoreWorkers(recreateWorkers int) {
	storeQueueSize := max(recreateWorkers*200, 5000)
	cacheStoreQueue = make(chan cacheStoreJob, storeQueueSize)
	storeWorkers := min(max(recreateWorkers/4, 2), 4)
	for range storeWorkers {
		go cacheStoreBatchWorker()
	}
}

// enqueueCacheStore добавляет запись в очередь без блокировки request-path.
// При переполнении дропает запись (данные останутся в L0 до истечения l0MaxTTL).
func enqueueCacheStore(job cacheStoreJob) {
	select {
	case cacheStoreQueue <- job:
	default:
		dropped := atomic.AddUint64(&cacheStoreDrops, 1)
		if dropped%100 == 1 {
			log.Printf("cache store queue full, dropped writes: %d", dropped)
		}
	}
}

// cacheStoreBatchWorker собирает задания в батчи и пишет их в Badger.
// Flush выполняется при достижении размера батча или по таймеру.
func cacheStoreBatchWorker() {
	ticker := time.NewTicker(cacheStoreFlushInterval)
	defer ticker.Stop()

	batch := make([]cacheStoreJob, 0, cacheStoreBatchSize)

	flush := func() {
		if len(batch) == 0 {
			return
		}

		// Если один cacheKey встретился в батче несколько раз,
		// записываем только последнюю версию.
		dedup := make(map[string]cacheStoreJob, len(batch))
		for _, job := range batch {
			dedup[job.cacheKey] = job
		}

		hasBadgerWrites := false
		for _, job := range dedup {
			if job.writeBadger {
				hasBadgerWrites = true
				break
			}
		}

		if hasBadgerWrites {
			badgerWrites := 0
			totalPayloadBytes := 0
			for _, job := range dedup {
				if !job.writeBadger {
					continue
				}
				badgerWrites++
				totalPayloadBytes += len(job.data)
			}

			err := bdb.Update(func(txn *badger.Txn) error {
				now := time.Now()
				for _, job := range dedup {
					if !job.writeBadger {
						continue
					}
					ttl := job.timeout + job.extendedTimeout

					entry := badger.NewEntry(job.key, job.data).WithTTL(ttl)
					if err := txn.SetEntry(entry); err != nil {
						return err
					}

					expireEntry := badger.NewEntry(job.expireKey, []byte(now.Add(job.timeout).Format(time.RFC3339))).
						WithTTL(ttl)
					if err := txn.SetEntry(expireEntry); err != nil {
						return err
					}
				}
				return nil
			})

			if err != nil {
				log.Printf(
					"error storing cache batch: err=%v dedup=%d badger_writes=%d payload_bytes=%d",
					err,
					len(dedup),
					badgerWrites,
					totalPayloadBytes,
				)
			}
		}

		for _, job := range dedup {
			if job.writeRedis {
				if job.ttlOverride > 0 {
					redisSetPageCacheWithTTLAndExpires(job.cacheKey, job.data, job.ttlOverride, job.expiresAt)
				} else {
					redisSetPageCache(job.cacheKey, job.data, job.timeout, job.extendedTimeout)
				}
			}
		}

		// Основной cleanup L0: удаляем записи после завершения flush
		// независимо от результата записи.
		for cacheKey := range dedup {
			deleteL0(cacheKey)
		}

		batch = batch[:0]
	}

	for {
		select {
		case job := <-cacheStoreQueue:
			batch = append(batch, job)
			if len(batch) >= cacheStoreBatchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}
