package pow

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

const (
	protocolVersion = 1
	maxTokenLength  = 2048
	// maxNonceLength is the hex length of a uint64 counter (16 hex chars).
	maxNonceLength = 16
)

var (
	errInvalidToken = errors.New("invalid token")
	errExpiredToken = errors.New("token expired")
)

// challengePayload is the stateless, signed challenge bound to the exact
// normalized host, path and canonical query (proof parameter excluded) and to
// the browser-session nonce cookie. The client IP is intentionally absent.
// Pt carries the proof TTL (seconds) the issuing flow wants: search uses the
// configured default, route-level gates may request shorter-lived proofs.
type challengePayload struct {
	V    int    `json:"v"`
	Id   string `json:"id"`
	Salt string `json:"salt"`
	D    int    `json:"d"`
	Exp  int64  `json:"exp"`
	H    string `json:"h"`
	P    string `json:"p"`
	Q    string `json:"q"`
	S    string `json:"s"`
	Pt   int64  `json:"pt,omitempty"`
}

// proofPayload is the stateless, signed proof derived from a validated
// challenge. It is replayable for the exact URL/session until the short TTL.
// D records the difficulty the nonce was solved at, so a gate demanding more
// work can reject proofs issued for easier challenges.
type proofPayload struct {
	V   int    `json:"v"`
	Id  string `json:"id"`
	D   int    `json:"d,omitempty"`
	Exp int64  `json:"exp"`
	H   string `json:"h"`
	P   string `json:"p"`
	Q   string `json:"q"`
	S   string `json:"s"`
}

type signedChallenge struct {
	Token   string
	Payload challengePayload
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand failing is practically unreachable; degrade to zeroes
		// rather than blocking the request.
		return strings.Repeat("0", n*2)
	}
	return hex.EncodeToString(b)
}

// signPayload returns base64url(payload) + "." + base64url(HMAC-SHA256(payload)).
func signPayload(secret string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// verifyToken checks the HMAC signature in constant time and returns the
// payload bytes. It does not parse the JSON; callers do that after validation.
func verifyToken(secret, token string) ([]byte, bool) {
	if token == "" || len(token) > maxTokenLength {
		return nil, false
	}
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || len(payload) == 0 || len(payload) > maxTokenLength {
		return nil, false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(sig) != sha256.Size {
		return nil, false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return nil, false
	}
	return payload, true
}

// requestHost returns the normalized request host used for URL binding.
func requestHost(r *http.Request) string {
	return internal.NormalizeHost(r.Host)
}

// canonicalQuery returns the canonical (sorted, re-encoded) query string with
// the proof parameter excluded, so a proof never binds to itself. The second
// result reports whether the query parsed: callers must fail closed instead of
// collapsing malformed query strings onto the empty binding.
func canonicalQuery(rawQuery string) (string, bool) {
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return "", false
	}
	values.Del(ProofParamName)
	return values.Encode(), true
}

// bindQuery returns the query binding for a challenge/proof: the canonical
// form when the query parses, otherwise the exact raw query with the proof
// parameter stripped. A malformed query therefore binds byte-exactly and can
// never be replayed against a different (or empty) query string.
func bindQuery(rawQuery string) string {
	if q, ok := canonicalQuery(rawQuery); ok {
		return q
	}
	return stripRawParam(rawQuery, ProofParamName)
}

// stripRawParam removes every occurrence of a query parameter from a raw query
// string without parsing it (used when the query is malformed).
func stripRawParam(rawQuery, name string) string {
	if rawQuery == "" {
		return ""
	}
	parts := strings.Split(rawQuery, "&")
	kept := parts[:0]
	for _, part := range parts {
		key := part
		if i := strings.IndexByte(key, '='); i >= 0 {
			key = key[:i]
		}
		if key == name {
			continue
		}
		kept = append(kept, part)
	}
	return strings.Join(kept, "&")
}

// extractRawParam is the byte-wise counterpart of a successful ParseQuery
// strip: it returns the first value of the named parameter plus the raw query
// without it. ok is false when the parameter is absent or empty.
func extractRawParam(rawQuery, name string) (value string, stripped string, ok bool) {
	parts := strings.Split(rawQuery, "&")
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		key := part
		if i := strings.IndexByte(key, '='); i >= 0 {
			key = key[:i]
		}
		if key == name {
			if value == "" {
				value = strings.TrimPrefix(part, name+"=")
			}
			continue
		}
		kept = append(kept, part)
	}
	return value, strings.Join(kept, "&"), value != ""
}

// proofContextKey carries the proof parameter stashed by stripProofParam for
// in-route gates that run after the outer router already removed it.
type proofContextKey struct{}

func stashProof(r *http.Request, proof string) {
	*r = *r.WithContext(context.WithValue(r.Context(), proofContextKey{}, proof))
}

// ProofFromContext returns the proof parameter previously stashed by
// stripProofParam on this request, if any.
func ProofFromContext(r *http.Request) string {
	proof, _ := r.Context().Value(proofContextKey{}).(string)
	return proof
}

// checkNonce validates the proof-of-work nonce with a single SHA-256 digest:
// the number of leading zero bits of SHA-256(salt + ":" + nonce) must be >=
// difficulty. The nonce must be lowercase hex (as produced by the worker).
func checkNonce(salt, nonce string, difficulty int) bool {
	if salt == "" || nonce == "" || len(nonce) > maxNonceLength {
		return false
	}
	for i := 0; i < len(nonce); i++ {
		c := nonce[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	digest := sha256.Sum256([]byte(salt + ":" + nonce))
	return leadingZeroBits(digest) >= difficulty
}

func leadingZeroBits(digest [32]byte) int {
	bits := 0
	for _, b := range digest {
		if b == 0 {
			bits += 8
			continue
		}
		for v := b; v&0x80 == 0; v <<= 1 {
			bits++
		}
		break
	}
	return bits
}

// createChallenge builds a fresh signed challenge bound to the request URL.
// The configured ProofTTL is embedded so the verify endpoint issues proofs
// with exactly the lifetime the issuing flow intended.
func createChallenge(cfg Config, difficulty int, host, path, rawQuery, session string, now time.Time) signedChallenge {
	payload := challengePayload{
		V:    protocolVersion,
		Id:   randomHex(16),
		Salt: randomHex(16),
		D:    difficulty,
		Exp:  now.Add(cfg.ChallengeTTL).Unix(),
		H:    host,
		P:    path,
		Q:    bindQuery(rawQuery),
		S:    session,
		Pt:   int64(cfg.ProofTTL / time.Second),
	}
	raw, _ := json.Marshal(payload)
	return signedChallenge{Token: signPayload(cfg.Secret, raw), Payload: payload}
}

// verifyChallengeToken validates the challenge signature, version, expiry and
// difficulty bounds and binds it to the current host and browser session.
// The path/query of the challenge are bound later, when the proof is spent.
func verifyChallengeToken(cfg Config, token, host, session string, now time.Time) (*challengePayload, error) {
	raw, ok := verifyToken(cfg.Secret, token)
	if !ok {
		return nil, errInvalidToken
	}
	var p challengePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, errInvalidToken
	}
	if p.V != protocolVersion || p.Id == "" || p.Salt == "" || p.S == "" {
		return nil, errInvalidToken
	}
	if p.D < types.SearchPowMinDifficulty || p.D > types.SearchPowMaxDifficulty {
		return nil, errInvalidToken
	}
	if p.Exp <= now.Unix() {
		return nil, errExpiredToken
	}
	if !strings.EqualFold(p.H, host) {
		return nil, errInvalidToken
	}
	if p.S != session {
		return nil, errInvalidToken
	}
	return &p, nil
}

// createProof issues a signed proof for a validated challenge. The proof
// expires at now+ProofTTL and is NOT capped by the challenge expiry: a
// challenge verified just before its own deadline still yields the full proof
// replay window.
func createProof(cfg Config, ch challengePayload, now time.Time) string {
	payload := proofPayload{
		V: protocolVersion, Id: ch.Id, D: ch.D, Exp: now.Add(cfg.ProofTTL).Unix(),
		H: ch.H, P: ch.P, Q: ch.Q, S: ch.S,
	}
	raw, _ := json.Marshal(payload)
	return signPayload(cfg.Secret, raw)
}

// parseProofToken validates signature, version, expiry and URL/session binding
// and returns the decoded proof payload.
func parseProofToken(cfg Config, token, host, path, rawQuery, session string, now time.Time) (proofPayload, error) {
	raw, ok := verifyToken(cfg.Secret, token)
	if !ok {
		return proofPayload{}, errInvalidToken
	}
	var p proofPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return proofPayload{}, errInvalidToken
	}
	if p.V != protocolVersion || p.Id == "" || p.S == "" {
		return proofPayload{}, errInvalidToken
	}
	if p.Exp <= now.Unix() {
		return proofPayload{}, errExpiredToken
	}
	if !strings.EqualFold(p.H, host) {
		return proofPayload{}, errInvalidToken
	}
	if p.P != path {
		return proofPayload{}, errInvalidToken
	}
	if p.Q != bindQuery(rawQuery) {
		return proofPayload{}, errInvalidToken
	}
	if p.S != session {
		return proofPayload{}, errInvalidToken
	}
	return p, nil
}

// verifyProofToken validates a proof token and binds it to the exact request
// URL: normalized host, exact path and canonical query (without the proof
// parameter) plus the browser session cookie. IP changes are accepted.
func verifyProofToken(cfg Config, token, host, path, rawQuery, session string, now time.Time) error {
	_, err := parseProofToken(cfg, token, host, path, rawQuery, session, now)
	return err
}

// VerifyGateProof validates a proof like verifyProofToken and additionally
// requires it to have been solved at >= minDifficulty, so a gate demanding
// more work rejects proofs issued for easier challenges on the same URL.
func VerifyGateProof(cfg Config, token, host, path, rawQuery, session string, now time.Time, minDifficulty int) error {
	p, err := parseProofToken(cfg, token, host, path, rawQuery, session, now)
	if err != nil {
		return err
	}
	if p.D < minDifficulty {
		return errInvalidToken
	}
	return nil
}
