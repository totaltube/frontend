package db

import (
	"bytes"
	"testing"

	"sersh.com/totaltube/frontend/internal"
)

func TestRedisCodecRawFallbackWithoutHeader(t *testing.T) {
	input := []byte("plain old redis payload")
	out, err := decodeRedisPayload(input)
	if err != nil {
		t.Fatalf("decodeRedisPayload() error = %v", err)
	}
	if !bytes.Equal(out, input) {
		t.Fatalf("decodeRedisPayload() mismatch")
	}
}

func TestRedisCodecRoundtripSnappy(t *testing.T) {
	internal.Config = &internal.ConfigT{}
	internal.Config.Database.RedisCompression = "snappy"
	internal.Config.Database.RedisCompressionMinSize = 1

	initRedisCodec()
	defer closeRedisCodec()

	input := bytes.Repeat([]byte("snappy-data-"), 128)
	encoded, err := encodeRedisPayload(input)
	if err != nil {
		t.Fatalf("encodeRedisPayload() error = %v", err)
	}
	if bytes.Equal(encoded, input) {
		t.Fatalf("expected compressed payload with header")
	}

	decoded, err := decodeRedisPayload(encoded)
	if err != nil {
		t.Fatalf("decodeRedisPayload() error = %v", err)
	}
	if !bytes.Equal(decoded, input) {
		t.Fatalf("decoded payload mismatch")
	}
}

func TestRedisCodecRoundtripZstd(t *testing.T) {
	internal.Config = &internal.ConfigT{}
	internal.Config.Database.RedisCompression = "zstd"
	internal.Config.Database.RedisCompressionMinSize = 1

	initRedisCodec()
	defer closeRedisCodec()

	input := bytes.Repeat([]byte("zstd-data-"), 128)
	encoded, err := encodeRedisPayload(input)
	if err != nil {
		t.Fatalf("encodeRedisPayload() error = %v", err)
	}

	decoded, err := decodeRedisPayload(encoded)
	if err != nil {
		t.Fatalf("decodeRedisPayload() error = %v", err)
	}
	if !bytes.Equal(decoded, input) {
		t.Fatalf("decoded payload mismatch")
	}
}

