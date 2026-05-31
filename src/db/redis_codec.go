package db

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"log"
	"sync"

	"github.com/klauspost/compress/snappy"
	"github.com/klauspost/compress/zstd"

	"sersh.com/totaltube/frontend/internal"
)

const (
	redisCodecHeaderMagic0 byte = 'T'
	redisCodecHeaderMagic1 byte = 'T'
	redisCodecHeaderMagic2 byte = 'R'
	redisCodecHeaderMagic3 byte = 'C'

	redisCodecHeaderVersion byte = 1

	redisCodecNone   byte = 0
	redisCodecSnappy byte = 1
	redisCodecZstd   byte = 2

	redisCodecHeaderSize = 10 // magic(4) + version(1) + codec(1) + rawLen(4)
)

var redisZstdEncoder *zstd.Encoder
var redisZstdDecoder *zstd.Decoder
var redisCodecMu sync.RWMutex

func initRedisCodec() {
	redisCodecMu.Lock()
	defer redisCodecMu.Unlock()

	if redisZstdEncoder != nil && redisZstdDecoder != nil {
		return
	}

	enc, err := zstd.NewWriter(nil)
	if err != nil {
		log.Println("redis zstd encoder init error:", err)
		return
	}
	dec, err := zstd.NewReader(nil)
	if err != nil {
		log.Println("redis zstd decoder init error:", err)
		_ = enc.Close()
		return
	}
	redisZstdEncoder = enc
	redisZstdDecoder = dec
}

func closeRedisCodec() {
	redisCodecMu.Lock()
	defer redisCodecMu.Unlock()

	if redisZstdEncoder != nil {
		redisZstdEncoder.Close()
		redisZstdEncoder = nil
	}
	if redisZstdDecoder != nil {
		redisZstdDecoder.Close()
		redisZstdDecoder = nil
	}
}

func ensureRedisZstdEncoder() (*zstd.Encoder, error) {
	redisCodecMu.RLock()
	enc := redisZstdEncoder
	redisCodecMu.RUnlock()
	if enc != nil {
		return enc, nil
	}

	initRedisCodec()

	redisCodecMu.RLock()
	enc = redisZstdEncoder
	redisCodecMu.RUnlock()
	if enc == nil {
		return nil, fmt.Errorf("zstd encoder is not initialized")
	}
	return enc, nil
}

func ensureRedisZstdDecoder() (*zstd.Decoder, error) {
	redisCodecMu.RLock()
	dec := redisZstdDecoder
	redisCodecMu.RUnlock()
	if dec != nil {
		return dec, nil
	}

	initRedisCodec()

	redisCodecMu.RLock()
	dec = redisZstdDecoder
	redisCodecMu.RUnlock()
	if dec == nil {
		return nil, fmt.Errorf("zstd decoder is not initialized")
	}
	return dec, nil
}

func encodeRedisPayload(data []byte) ([]byte, error) {
	cfg := internal.Config.Database
	if cfg.RedisCompression == "none" || len(data) < cfg.RedisCompressionMinSize {
		return data, nil
	}

	var (
		codec   byte
		encoded []byte
	)

	switch cfg.RedisCompression {
	case "snappy":
		codec = redisCodecSnappy
		encoded = snappy.Encode(nil, data)
	case "zstd":
		codec = redisCodecZstd
		enc, encErr := ensureRedisZstdEncoder()
		if encErr != nil {
			log.Println("redis zstd encoder unavailable, fallback to none:", encErr)
			return data, nil
		}
		encoded = enc.EncodeAll(data, nil)
	default:
		return nil, fmt.Errorf("unsupported redis compression codec: %s", cfg.RedisCompression)
	}

	header := make([]byte, redisCodecHeaderSize)
	header[0] = redisCodecHeaderMagic0
	header[1] = redisCodecHeaderMagic1
	header[2] = redisCodecHeaderMagic2
	header[3] = redisCodecHeaderMagic3
	header[4] = redisCodecHeaderVersion
	header[5] = codec
	binary.BigEndian.PutUint32(header[6:], uint32(len(data)))

	out := make([]byte, 0, len(header)+len(encoded))
	out = append(out, header...)
	out = append(out, encoded...)
	return out, nil
}

func decodeRedisPayload(data []byte) ([]byte, error) {
	if len(data) < redisCodecHeaderSize {
		// Backward compatibility: old raw payload without codec header.
		return data, nil
	}

	if data[0] != redisCodecHeaderMagic0 ||
		data[1] != redisCodecHeaderMagic1 ||
		data[2] != redisCodecHeaderMagic2 ||
		data[3] != redisCodecHeaderMagic3 {
		// Backward compatibility: old raw payload without codec header.
		return data, nil
	}

	version := data[4]
	if version != redisCodecHeaderVersion {
		return nil, fmt.Errorf("unsupported redis codec version: %d", version)
	}

	codec := data[5]
	rawLen := int(binary.BigEndian.Uint32(data[6:10]))
	payload := data[redisCodecHeaderSize:]

	var decoded []byte
	var err error

	switch codec {
	case redisCodecNone:
		decoded = payload
	case redisCodecSnappy:
		decoded, err = snappy.Decode(nil, payload)
	case redisCodecZstd:
		dec, decErr := ensureRedisZstdDecoder()
		if decErr != nil {
			return nil, decErr
		}
		decoded, err = dec.DecodeAll(payload, nil)
	default:
		return nil, fmt.Errorf("unsupported redis codec id: %d", codec)
	}
	if err != nil {
		return nil, err
	}

	if rawLen >= 0 && len(decoded) != rawLen {
		return nil, fmt.Errorf("redis codec decoded size mismatch: got=%d expected=%d", len(decoded), rawLen)
	}

	if codec == redisCodecNone {
		return bytes.Clone(decoded), nil
	}

	return decoded, nil
}
