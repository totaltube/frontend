package db

import (
	"os"
	"testing"
	"time"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

// TT_TEST_REDIS=127.0.0.1:56379 go test ./db -run TestNocacheRedis -v
func TestNocacheRedisRefreshesStoredValue(t *testing.T) {
	addr := os.Getenv("TT_TEST_REDIS")
	if addr == "" {
		t.Skip("TT_TEST_REDIS not set")
	}
	internal.Config = &internal.ConfigT{
		General: internal.General{RecreateWorkers: 8, InnerRecreateWorkers: 4, BadgerReadConcurrency: 4},
		Database: internal.Database{
			RedisEnabled: true, RedisAddr: addr, RedisPrefix: "ttftest:",
			RedisDialTimeout: types.Duration(time.Second), RedisReadTimeout: types.Duration(time.Second),
			RedisWriteTimeout: types.Duration(time.Second), RedisPoolSize: 10,
			RedisCompression: "snappy", RedisCompressionMinSize: 1024,
		},
	}
	InitDB()
	if rdb == nil {
		t.Fatal("redis not connected")
	}
	key := "content-item:test:" + time.Now().Format("150405.000")
	get := func(val string, nocache bool) string {
		t.Helper()
		res, err := GetCachedTimeout(key, time.Hour, time.Hour, func() ([]byte, error) { return []byte(val), nil }, nocache)
		if err != nil {
			t.Fatal(err)
		}
		return string(res)
	}
	if v := get("old", false); v != "old" {
		t.Fatalf("warm: %s", v)
	}
	time.Sleep(1500 * time.Millisecond)
	if v := get("new", false); v != "old" {
		t.Fatalf("cached: %s", v)
	}
	if v := get("new", true); v != "new" {
		t.Fatalf("nocache: %s", v)
	}
	if v := get("x", false); v != "new" {
		t.Fatalf("immediately after nocache: %s", v)
	}
	time.Sleep(1500 * time.Millisecond)
	if v := get("x", false); v != "new" {
		t.Fatalf("after flush: %s", v)
	}
}
