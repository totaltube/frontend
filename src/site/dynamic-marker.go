package site

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"

	"sersh.com/totaltube/frontend/internal"
)

// Dynamic block markers (`<data class="_dynamic" ...>`) embedded into cached
// HTML are re-evaluated as template code on every served request
// (see InsertDynamic). Because cached HTML also contains untrusted,
// non-escaped content imported from feeds (titles, descriptions), every
// marker payload must be authenticated before evaluation: otherwise injected
// content could carry a marker and get its expression executed server-side.
//
// Markers are therefore written as `<sig>:<payload>` where sig is a truncated
// HMAC-SHA256 of the exact base64 payload under the frontend secret. Unsigned
// (legacy) or forged markers are dropped by InsertDynamic.

const dynamicSignatureSeparator = ":"
const dynamicSignatureBytes = 12

func dynamicSecret() []byte {
	passPhrase := ""
	if internal.Config != nil {
		passPhrase = internal.Config.Frontend.SecretKey
		if passPhrase == "" {
			passPhrase = internal.Config.General.ApiSecret
		}
	}
	return []byte(passPhrase)
}

func dynamicSignature(payload string) string {
	mac := hmac.New(sha256.New, dynamicSecret())
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:dynamicSignatureBytes])
}

func dynamicPayloadVerify(payload, sig string) bool {
	if sig == "" {
		return false
	}
	return hmac.Equal([]byte(sig), []byte(dynamicSignature(payload)))
}

// SignDynamicPayload returns the signed marker body ("sig:payload") for an
// already base64-encoded dynamic expression. It is what the {% dynamic %} tag
// writes into cached HTML; exported for tests and external tooling that build
// markers outside the tag.
func SignDynamicPayload(base64Payload string) string {
	return dynamicSignature(base64Payload) + dynamicSignatureSeparator + base64Payload
}
