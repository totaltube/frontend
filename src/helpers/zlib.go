package helpers

import (
	"bytes"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/flate"
	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zlib"
	"github.com/klauspost/compress/zstd"
	"sersh.com/totaltube/frontend/internal"
)

var (
	zstdEncoder, _ = zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest))
	zstdDecoder, _ = zstd.NewReader(nil)
)

func Base64(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}
func FromBase64(data string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(data)
}
func Base64Url(data []byte) string {
	return base64.URLEncoding.EncodeToString(data)
}

func Base64RawUrl(data []byte) string {
	return base64.RawURLEncoding.EncodeToString(data)
}

func FromBase64RawUrl(data string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(data)
}
func FromBase64Url(data string) ([]byte, error) {
	return base64.URLEncoding.DecodeString(data)
}

func CloudflareHmac(fullURL, secret string) (string, error) {
	u, err := url.Parse(fullURL)
	if err != nil {
		return "", err
	}

	// timestamp в секундах
	ts := strconv.FormatInt(time.Now().Unix(), 10)

	// Cloudflare ожидает подпись от: path + timestamp
	message := string(u.Path) + ts

	mac := hmac.New(sha256.New, []byte(secret))
	_, err = mac.Write([]byte(message))
	if err != nil {
		return "", err
	}

	// Для флага "s" нужен URL-safe Base64 без padding
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))

	// verify должен быть последним параметром
	q := u.Query()
	q.Set("verify", ts+"-"+sig)
	u.RawQuery = q.Encode()

	return u.String(), nil
}

func Flate(data []byte) []byte {
	var b bytes.Buffer
	zw, _ := flate.NewWriter(&b, flate.DefaultCompression)
	_, err := zw.Write(data)
	if err != nil {
		log.Println(err)
		return nil
	}
	_ = zw.Close()
	return b.Bytes()
}

func Bytes(data any) []byte {
	return fmt.Appendf(nil, "%v", data)
}

func Deflate(data []byte) []byte {
	var b = bytes.NewReader(data)
	zr := flate.NewReader(b)
	s, _ := io.ReadAll(zr)
	return s
}

func Gzip(data []byte) []byte {
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	_, err := zw.Write(data)
	if err != nil {
		log.Println(err)
		return nil
	}
	_ = zw.Close()
	return b.Bytes()
}

func Ungzip(data []byte) []byte {
	var b = bytes.NewReader(data)
	zr, _ := gzip.NewReader(b)
	s, _ := io.ReadAll(zr)
	return s
}

func Zip(data []byte) []byte {
	var b bytes.Buffer
	zw := zlib.NewWriter(&b)
	_, err := zw.Write(data)
	if err != nil {
		log.Println(err)
		return nil
	}
	_ = zw.Close()
	return b.Bytes()
}

func Unzip(data []byte) []byte {
	var b = bytes.NewReader(data)
	zr, _ := zlib.NewReader(b)
	s, _ := io.ReadAll(zr)
	return s
}

// HtmlEntitiesAll converts every character in the string to numeric HTML entities (&#code;)
func HtmlEntitiesAll(s string) string {
	var b strings.Builder
	for _, r := range s {
		b.WriteString("&#")
		b.WriteString(strconv.Itoa(int(r)))
		b.WriteString(";")
	}
	return b.String()
}

func PackJson(data any) string {
	jsonData, err := json.Marshal(data)
	if err != nil {
		log.Println("Error packing JSON:", err)
		return ""
	}
	compressed := zstdEncoder.EncodeAll(jsonData, nil)
	return base64.RawURLEncoding.EncodeToString(compressed)
}

func UnpackJson(jsonStr string) (data any) {
	compressed, err := base64.RawURLEncoding.DecodeString(jsonStr)
	if err != nil {
		log.Println("Error decoding base64 JSON:", err)
		return nil
	}
	jsonData, err := zstdDecoder.DecodeAll(compressed, nil)
	if err != nil {
		log.Println("Error decompressing JSON:", err)
		return nil
	}
	err = json.Unmarshal(jsonData, &data)
	if err != nil {
		log.Println("Error unpacking JSON:", err)
		return nil
	}
	return data
}

func HmacMd5(message string, domain string) string {
	key := internal.Config.Frontend.SecretKey
	mac := hmac.New(md5.New, []byte(key))
	message += domain
	_, _ = mac.Write([]byte(message))
	return hex.EncodeToString(mac.Sum(nil))
}

func HmacSha1(message string, domain string) string {
	key := internal.Config.Frontend.SecretKey
	mac := hmac.New(sha1.New, []byte(key))
	message += domain
	_, _ = mac.Write([]byte(message))
	return hex.EncodeToString(mac.Sum(nil))
}

func HmacSha256(message string, domain string) string {
	key := internal.Config.Frontend.SecretKey
	mac := hmac.New(sha256.New, []byte(key))
	message += domain
	_, _ = mac.Write([]byte(message))
	return hex.EncodeToString(mac.Sum(nil))
}