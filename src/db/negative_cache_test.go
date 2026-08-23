package db

import (
	"testing"
	"time"
)

func TestAPINegativeCacheSafeWithoutRedis(t *testing.T) {
	oldRDB := rdb
	defer func() { rdb = oldRDB }()
	rdb = nil

	if GetAPINegativeCache("missing") {
		t.Fatal("negative cache hit with nil redis")
	}
	SetAPINegativeCache("missing", time.Minute)
	SetAPINegativeCache("", time.Minute)
	SetAPINegativeCache("missing", 0)
}
