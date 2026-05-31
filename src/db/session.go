package db

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/dgraph-io/badger/v4"
	"github.com/redis/go-redis/v9"

	"sersh.com/totaltube/frontend/helpers"
)

const (
	sessionPrefix      = "s_"
	redisSessionPrefix = "sess:"
	sessionTTL         = time.Hour * 4
)

// Session is a session
type Session struct {
	Ip            string
	LastViewType  string
	LastViewId    int64
	LastClickType string
	LastClickId   int64
	LastSave      time.Time
	LastDmca      time.Time
	DmcaAmount    int64
}

// GetSession gets a session
func GetSession(ip string) (session *Session) {
	// Redis-only mode
	if bdb == nil {
		if rdb == nil {
			session = new(Session)
			session.Ip = ip
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		key := redisKey(redisSessionPrefix, ip)
		val, err := rdb.Get(ctx, key).Bytes()
		if err == redis.Nil || err != nil {
			session = new(Session)
			session.Ip = ip
			return
		}
		session = new(Session)
		if err = json.Unmarshal(val, session); err != nil {
			session = new(Session)
			session.Ip = ip
		}
		return
	}

	// Badger mode
	helpers.KeyMutex.Lock(ip)
	key := []byte(sessionPrefix + ip)
	_ = bdb.View(func(txn *badger.Txn) error {
		item, err := txn.Get(key)
		if err != nil {
			return err
		}
		err = item.Value(func(val []byte) error {
			session = new(Session)
			err := json.Unmarshal(val, session)
			return err
		})
		return err
	})
	if session == nil {
		session = new(Session)
		session.Ip = ip
	}
	return
}

func SaveSession(ip string, session *Session) {
	if session == nil {
		return
	}
	session.LastSave = time.Now()
	val, err := json.Marshal(session)
	if err != nil {
		log.Println(err)
		return
	}

	// Redis-only mode
	if bdb == nil {
		if rdb == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		key := redisKey(redisSessionPrefix, ip)
		if err = rdb.Set(ctx, key, val, sessionTTL).Err(); err != nil {
			log.Println("redis session write error:", err)
		}
		return
	}

	// Badger mode
	defer helpers.KeyMutex.Unlock(ip)
	key := []byte(sessionPrefix + ip)
	_ = bdb.Update(func(txn *badger.Txn) error {
		entry := badger.NewEntry(key, val).WithTTL(sessionTTL)
		return txn.SetEntry(entry)
	})
}
