package types

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
)

// IsEmpty — true, если исключать нечего (nil-safe).
func (e *ContentExclude) IsEmpty() bool {
	return e == nil || (len(e.Categories) == 0 && len(e.Tags) == 0 && len(e.Custom) == 0)
}

// Param — значение GET-параметра exclude для миньона; пустая строка, если исключать нечего.
func (e *ContentExclude) Param() string {
	if e.IsEmpty() {
		return ""
	}
	bt, _ := json.Marshal(e)
	return string(bt)
}

// CacheKey — короткий хэш для ключей кэша; пустая строка, если исключать нечего.
func (e *ContentExclude) CacheKey() string {
	p := e.Param()
	if p == "" {
		return ""
	}
	sum := sha1.Sum([]byte(p))
	return hex.EncodeToString(sum[:6])
}
