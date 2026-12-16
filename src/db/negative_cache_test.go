package db

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"sersh.com/totaltube/frontend/internal"
)

func TestAPINegativeCacheSafeWithoutRedis(t *testing.T) {
	oldRDB := rdb
	defer func() { rdb = oldRDB }()
	rdb = nil

	if GetAPINegativeCache("missing") != 0 {
		t.Fatal("negative cache hit with nil redis")
	}
	SetAPINegativeCache("missing", http.StatusNotFound, time.Minute)
	SetAPINegativeCache("missing", http.StatusGone, time.Minute)
	SetAPINegativeCache("", http.StatusNotFound, time.Minute)
	SetAPINegativeCache("missing", http.StatusNotFound, 0)
}

func TestAPINegativeCacheStatus(t *testing.T) {
	for _, test := range []struct {
		value string
		want  int
	}{
		{value: "1", want: http.StatusNotFound},
		{value: "404", want: http.StatusNotFound},
		{value: "410", want: http.StatusGone},
	} {
		if got := apiNegativeCacheStatus([]byte(test.value)); got != test.want {
			t.Errorf("cache value %q: got %d, want %d", test.value, got, test.want)
		}
	}
}

type negativeCacheTestHook struct {
	values map[string]string
}

func (h *negativeCacheTestHook) DialHook(next redis.DialHook) redis.DialHook {
	return func(context.Context, string, string) (net.Conn, error) {
		return nil, fmt.Errorf("negative cache test must not connect to Redis")
	}
}

func (h *negativeCacheTestHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(_ context.Context, cmd redis.Cmder) error {
		switch cmd.Name() {
		case "set":
			args := cmd.Args()
			h.values[args[1].(string)] = string(args[2].([]byte))
			cmd.(*redis.StatusCmd).SetVal("OK")
			return nil
		case "get":
			value, ok := h.values[cmd.Args()[1].(string)]
			if !ok {
				cmd.SetErr(redis.Nil)
				return redis.Nil
			}
			cmd.(*redis.StringCmd).SetVal(value)
			return nil
		default:
			return fmt.Errorf("unexpected Redis command %s", cmd.Name())
		}
	}
}

func (h *negativeCacheTestHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(context.Context, []redis.Cmder) error {
		return fmt.Errorf("unexpected Redis pipeline")
	}
}

func TestAPINegativeCacheGoneRoundTrip(t *testing.T) {
	oldRDB, oldConfig := rdb, internal.Config
	oldShuttingDown := redisShuttingDown.Load()
	client := redis.NewClient(&redis.Options{})
	hook := &negativeCacheTestHook{values: make(map[string]string)}
	client.AddHook(hook)
	rdb = client
	redisShuttingDown.Store(false)
	internal.Config = &internal.ConfigT{Database: internal.Database{RedisCompression: "none"}}
	t.Cleanup(func() {
		_ = client.Close()
		rdb, internal.Config = oldRDB, oldConfig
		redisShuttingDown.Store(oldShuttingDown)
	})
	SetAPINegativeCache("gone", http.StatusGone, time.Minute)
	for range 2 {
		if got := GetAPINegativeCache("gone"); got != http.StatusGone {
			t.Fatalf("cached gone status = %d, want 410", got)
		}
	}
	hook.values[redisKey(redisKeyPrefixAPINegative, "legacy")] = "1"
	if got := GetAPINegativeCache("legacy"); got != http.StatusNotFound {
		t.Fatalf("legacy status = %d, want 404", got)
	}
	SetAPINegativeCache("unknown", http.StatusNotFound, time.Minute)
	if got := GetAPINegativeCache("unknown"); got != http.StatusNotFound {
		t.Fatalf("unknown status = %d, want 404", got)
	}
}
