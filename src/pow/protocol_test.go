package pow

import (
	"crypto/sha256"
	"encoding/hex"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

func testProtocolConfig() Config {
	return Config{
		Mode:         ModeEnforce,
		Difficulty:   8,
		Secret:       "test-secret",
		ChallengeTTL: 2 * time.Minute,
		ProofTTL:     5 * time.Minute,
	}
}

// solveNonce brute-forces a nonce meeting the difficulty for a salt, the same
// way the browser worker does (hex counter; Go side uses uint64, JS caps at
// Number.MAX_SAFE_INTEGER — both far above any practical search space).
func solveNonce(salt string, difficulty int) string {
	for nonce := uint64(0); ; nonce++ {
		digest := sha256.Sum256([]byte(salt + ":" + strconv.FormatUint(nonce, 16)))
		if leadingZeroBits(digest) >= difficulty {
			return strconv.FormatUint(nonce, 16)
		}
	}
}

func TestChallengeProofRoundTrip(t *testing.T) {
	cfg := testProtocolConfig()
	now := time.Now()
	ch := createChallenge(cfg, 8, "example.com", "/search/test", "q=hello&page=2", "sess123", now)

	// Challenge validates at the verify endpoint.
	p, err := verifyChallengeToken(cfg, ch.Token, "example.com", "sess123", now.Add(time.Second))
	if err != nil {
		t.Fatalf("challenge rejected: %v", err)
	}
	if p.Salt != ch.Payload.Salt || p.D != 8 || p.Id != ch.Payload.Id {
		t.Fatalf("challenge payload mismatch: %+v vs %+v", p, ch.Payload)
	}

	// Browser solves the PoW.
	nonce := solveNonce(p.Salt, p.D)
	if !checkNonce(p.Salt, nonce, p.D) {
		t.Fatal("solved nonce must verify")
	}

	// Verify endpoint issues the proof.
	proof := createProof(cfg, *p, now.Add(time.Second))
	if proof == "" {
		t.Fatal("empty proof")
	}

	// Gate accepts the proof for the exact same URL/session (IP is not bound).
	if err := verifyProofToken(cfg, proof, "example.com", "/search/test", "q=hello&page=2", "sess123", now.Add(2*time.Second)); err != nil {
		t.Fatalf("valid proof rejected: %v", err)
	}
	// Same URL with query params in different order is canonical-equal.
	if err := verifyProofToken(cfg, proof, "example.com", "/search/test", "page=2&q=hello", "sess123", now.Add(2*time.Second)); err != nil {
		t.Fatalf("canonical query reorder rejected: %v", err)
	}
}

// TestIPChangeAccepted documents that the IP is intentionally not part of the
// binding: a challenge solved from one IP is valid from another.
func TestIPChangeAccepted(t *testing.T) {
	cfg := testProtocolConfig()
	now := time.Now()
	ch := createChallenge(cfg, 8, "example.com", "/search/test", "q=1", "sess", now)
	p, err := verifyChallengeToken(cfg, ch.Token, "example.com", "sess", now)
	if err != nil {
		t.Fatal(err)
	}
	proof := createProof(cfg, *p, now)
	// No IP anywhere in the protocol; the proof must verify regardless of the
	// client address the caller "changed" to.
	if err := verifyProofToken(cfg, proof, "example.com", "/search/test", "q=1", "sess", now); err != nil {
		t.Fatalf("proof must not depend on client IP: %v", err)
	}
}

func TestProofParamExcludedFromBinding(t *testing.T) {
	cfg := testProtocolConfig()
	now := time.Now()
	// The challenge is issued on a URL that already carries _sp (e.g. after a
	// failed proof); the binding query must exclude it.
	ch := createChallenge(cfg, 8, "example.com", "/search/test", "_sp=old&q=hello", "sess", now)
	if ch.Payload.Q != "q=hello" {
		t.Fatalf("proof param must be excluded from canonical query, got %q", ch.Payload.Q)
	}
	proof := createProof(cfg, ch.Payload, now)
	// The reloaded URL carries a fresh _sp — must still verify.
	if err := verifyProofToken(cfg, proof, "example.com", "/search/test", "_sp=new&q=hello", "sess", now.Add(time.Second)); err != nil {
		t.Fatalf("proof must bind to the query without _sp: %v", err)
	}
}

func TestTamperedProofRejected(t *testing.T) {
	cfg := testProtocolConfig()
	now := time.Now()
	ch := createChallenge(cfg, 8, "example.com", "/search/test", "q=1", "sess", now)
	proof := createProof(cfg, ch.Payload, now)

	// Flip a character inside the payload. Mutating an arbitrary base64
	// character can hit unused trailing bits and decode to the same bytes.
	parts := strings.SplitN(proof, ".", 2)
	replacement := byte('A')
	if parts[0][0] == replacement {
		replacement = 'B'
	}
	tampered := string(replacement) + parts[0][1:] + "." + parts[1]
	if err := verifyProofToken(cfg, tampered, "example.com", "/search/test", "q=1", "sess", now); err == nil {
		t.Fatal("tampered proof accepted")
	}
	// Signature with a different secret.
	other := testProtocolConfig()
	other.Secret = "other-secret"
	if err := verifyProofToken(other, proof, "example.com", "/search/test", "q=1", "sess", now); err == nil {
		t.Fatal("proof signed with another secret accepted")
	}
	// Garbage token.
	if err := verifyProofToken(cfg, "garbage", "example.com", "/search/test", "q=1", "sess", now); err == nil {
		t.Fatal("garbage token accepted")
	}
	// Oversized token.
	if err := verifyProofToken(cfg, strings.Repeat("A", 4096), "example.com", "/search/test", "q=1", "sess", now); err == nil {
		t.Fatal("oversized token accepted")
	}
}

func TestChallengeExpiry(t *testing.T) {
	cfg := testProtocolConfig()
	now := time.Now()
	ch := createChallenge(cfg, 8, "example.com", "/search/test", "q=1", "sess", now.Add(-3*time.Minute))
	if _, err := verifyChallengeToken(cfg, ch.Token, "example.com", "sess", now); err != errExpiredToken {
		t.Fatalf("expired challenge must be rejected as expired, got %v", err)
	}
}

func TestProofExpiry(t *testing.T) {
	cfg := testProtocolConfig()
	now := time.Now()
	ch := createChallenge(cfg, 8, "example.com", "/search/test", "q=1", "sess", now)
	proof := createProof(cfg, ch.Payload, now)
	if err := verifyProofToken(cfg, proof, "example.com", "/search/test", "q=1", "sess", now.Add(cfg.ProofTTL+time.Second)); err != errExpiredToken {
		t.Fatalf("expired proof must be rejected as expired, got %v", err)
	}
}

// TestProofNotCappedByChallengeExpiry pins the proof TTL contract: a
// challenge verified shortly before its own deadline still yields the full
// now+ProofTTL replay window (the old behavior capped the proof at the
// challenge expiry, making a configured 5m proof effectively <=2m).
func TestProofNotCappedByChallengeExpiry(t *testing.T) {
	cfg := testProtocolConfig()
	issuedAt := time.Now()
	// Challenge expires after ChallengeTTL (2m); verify it 90s in.
	ch := createChallenge(cfg, 8, "example.com", "/search/test", "q=1", "sess", issuedAt)
	verifyAt := issuedAt.Add(90 * time.Second)
	p, err := verifyChallengeToken(cfg, ch.Token, "example.com", "sess", verifyAt)
	if err != nil {
		t.Fatalf("challenge must verify before its expiry: %v", err)
	}
	proof := createProof(cfg, *p, verifyAt)
	// The proof must still be spendable AFTER the challenge expired (3m past
	// issuance, challenge died at 2m) — its own TTL runs from verification.
	if err := verifyProofToken(cfg, proof, "example.com", "/search/test", "q=1", "sess", issuedAt.Add(3*time.Minute)); err != nil {
		t.Fatalf("proof must outlive the challenge expiry and expire at verifyAt+ProofTTL: %v", err)
	}
	if err := verifyProofToken(cfg, proof, "example.com", "/search/test", "q=1", "sess", verifyAt.Add(cfg.ProofTTL+time.Second)); err != errExpiredToken {
		t.Fatalf("proof must expire at verifyAt+ProofTTL, got %v", err)
	}
}

func TestHostBinding(t *testing.T) {
	cfg := testProtocolConfig()
	now := time.Now()
	ch := createChallenge(cfg, 8, "example.com", "/search/test", "q=1", "sess", now)
	proof := createProof(cfg, ch.Payload, now)
	if err := verifyProofToken(cfg, proof, "other.com", "/search/test", "q=1", "sess", now); err == nil {
		t.Fatal("proof must be rejected on a different host")
	}
	// Case-insensitive host normalization.
	if err := verifyProofToken(cfg, proof, "EXAMPLE.COM", "/search/test", "q=1", "sess", now); err != nil {
		t.Fatalf("host comparison must be case-insensitive: %v", err)
	}
}

func TestPathBinding(t *testing.T) {
	cfg := testProtocolConfig()
	now := time.Now()
	ch := createChallenge(cfg, 8, "example.com", "/search/test", "q=1", "sess", now)
	proof := createProof(cfg, ch.Payload, now)
	if err := verifyProofToken(cfg, proof, "example.com", "/search/other", "q=1", "sess", now); err == nil {
		t.Fatal("proof must be rejected on a different path")
	}
}

func TestQueryBinding(t *testing.T) {
	cfg := testProtocolConfig()
	now := time.Now()
	ch := createChallenge(cfg, 8, "example.com", "/search/test", "q=hello", "sess", now)
	proof := createProof(cfg, ch.Payload, now)
	if err := verifyProofToken(cfg, proof, "example.com", "/search/test", "q=world", "sess", now); err == nil {
		t.Fatal("proof must be rejected when the query differs")
	}
	if err := verifyProofToken(cfg, proof, "example.com", "/search/test", "q=hello&extra=1", "sess", now); err == nil {
		t.Fatal("proof must be rejected when a param is added")
	}
}

// TestMalformedQueryFailsClosed pins the fail-closed binding for malformed
// query strings: they must never collapse onto the empty canonical binding,
// so a proof obtained with one malformed query cannot be replayed with a
// different (or empty) query string.
func TestMalformedQueryFailsClosed(t *testing.T) {
	cfg := testProtocolConfig()
	now := time.Now()
	ch := createChallenge(cfg, 8, "example.com", "/search/test", "q=1%zz", "sess", now)
	proof := createProof(cfg, ch.Payload, now)
	// The malformed query binds byte-exactly (with _sp stripped).
	if err := verifyProofToken(cfg, proof, "example.com", "/search/test", "q=1%zz", "sess", now); err != nil {
		t.Fatalf("proof must bind to the exact malformed query: %v", err)
	}
	// Any other query string — including the empty one — must be rejected.
	for _, other := range []string{"", "q=1", "q=1%zz&x=1"} {
		if err := verifyProofToken(cfg, proof, "example.com", "/search/test", other, "sess", now); err == nil {
			t.Fatalf("proof with malformed query must not replay against %q", other)
		}
	}
	// A challenge issued on a malformed query with _sp must bind the same way
	// as the reloaded URL (gate strips _sp before verification).
	ch2 := createChallenge(cfg, 8, "example.com", "/search/test", "_sp=old&q=1%zz", "sess", now)
	if ch2.Payload.Q != "q=1%zz" {
		t.Fatalf("malformed query must bind raw with _sp stripped, got %q", ch2.Payload.Q)
	}
	proof2 := createProof(cfg, ch2.Payload, now)
	if err := verifyProofToken(cfg, proof2, "example.com", "/search/test", "_sp=new&q=1%zz", "sess", now); err != nil {
		t.Fatalf("reloaded malformed URL must verify against the challenge binding: %v", err)
	}
}

// TestSha256Vectors pins the exact vectors embedded in the worker self-test
// (worker.js SELF_TESTS) and worker_test.js: they were computed independently
// with crypto/sha256 and must stay in sync with the pure-JS implementation.
func TestSha256Vectors(t *testing.T) {
	vectors := []struct {
		salt, nonce string
		hex         string
		bits        int
	}{
		{"test", "123", "76734be06e3eaa967fa82746bac47e9621f291a5a18222d32016b7febacd4548", 1},
		{"test", "4e", "002d29c68e11a945d45c39cc2824b4450230a9e682ae53767a542a288cc3b18e", 10},
	}
	for _, v := range vectors {
		digest := sha256.Sum256([]byte(v.salt + ":" + v.nonce))
		if got := hex.EncodeToString(digest[:]); got != v.hex {
			t.Fatalf("vector %q:%q digest changed: %s != %s", v.salt, v.nonce, got, v.hex)
		}
		if got := leadingZeroBits(digest); got != v.bits {
			t.Fatalf("vector %q:%q leading zero bits = %d, want %d", v.salt, v.nonce, got, v.bits)
		}
		if !checkNonce(v.salt, v.nonce, v.bits) {
			t.Fatalf("checkNonce must accept %q:%q at difficulty %d", v.salt, v.nonce, v.bits)
		}
		if checkNonce(v.salt, v.nonce, v.bits+1) {
			t.Fatalf("checkNonce must reject %q:%q above its leading zero bits", v.salt, v.nonce)
		}
	}
}

// TestWorkerJsVectors runs the exact worker.js the browser executes under
// Node against the shared vectors. Skips when node is not installed.
func TestWorkerJsVectors(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available; skipping JS worker vector test")
	}
	out, err := exec.Command(node, "worker_test.js").CombinedOutput()
	if err != nil {
		t.Fatalf("worker_test.js failed: %v\n%s", err, out)
	}
}

func TestSessionBinding(t *testing.T) {
	cfg := testProtocolConfig()
	now := time.Now()
	ch := createChallenge(cfg, 8, "example.com", "/search/test", "q=1", "sessA", now)
	proof := createProof(cfg, ch.Payload, now)
	if err := verifyProofToken(cfg, proof, "example.com", "/search/test", "q=1", "sessB", now); err == nil {
		t.Fatal("proof must be rejected for a different session")
	}
	if err := verifyProofToken(cfg, proof, "example.com", "/search/test", "q=1", "", now); err == nil {
		t.Fatal("proof must be rejected without a session")
	}
}

func TestChallengeDifficultyBounds(t *testing.T) {
	cfg := testProtocolConfig()
	now := time.Now()
	for _, d := range []int{0, 3, 100} {
		ch := createChallenge(cfg, d, "example.com", "/search/test", "q=1", "sess", now)
		if _, err := verifyChallengeToken(cfg, ch.Token, "example.com", "sess", now); err != errInvalidToken {
			t.Fatalf("challenge with difficulty %d must be rejected, got %v", d, err)
		}
	}
}

func TestNonceBounds(t *testing.T) {
	salt := "aa"
	if checkNonce("", "1", 1) {
		t.Fatal("empty salt rejected")
	}
	if checkNonce(salt, "", 1) {
		t.Fatal("empty nonce rejected")
	}
	if checkNonce(salt, strings.Repeat("f", 17), 1) {
		t.Fatal("over-long nonce rejected")
	}
	if checkNonce(salt, "DEADBEEF", 1) {
		t.Fatal("uppercase hex nonce rejected")
	}
	if checkNonce(salt, "zz", 1) {
		t.Fatal("non-hex nonce rejected")
	}
	// Odd-length hex is fine (worker uses BigInt.toString(16)).
	nonce := solveNonce(salt, 8)
	if !checkNonce(salt, nonce, 8) {
		t.Fatal("solved nonce must verify")
	}
	if checkNonce(salt, nonce, 100) {
		t.Fatal("impossible difficulty must not verify")
	}
}

func TestLeadingZeroBits(t *testing.T) {
	var d [32]byte
	if leadingZeroBits(d) != 256 {
		t.Fatal("zero digest must have 256 leading zero bits")
	}
	d[0] = 0x80
	if leadingZeroBits(d) != 0 {
		t.Fatal("0x80 must have 0 leading zero bits")
	}
	d[0] = 0x01
	if leadingZeroBits(d) != 7 {
		t.Fatal("0x01 must have 7 leading zero bits")
	}
	d[0] = 0x00
	d[1] = 0x40
	if leadingZeroBits(d) != 9 {
		t.Fatal("0x00 0x40 must have 9 leading zero bits")
	}
}

func TestTokensAreDistinctAndRandom(t *testing.T) {
	cfg := testProtocolConfig()
	now := time.Now()
	a := createChallenge(cfg, 8, "example.com", "/search/test", "q=1", "sess", now)
	b := createChallenge(cfg, 8, "example.com", "/search/test", "q=1", "sess", now)
	if a.Token == b.Token || a.Payload.Id == b.Payload.Id || a.Payload.Salt == b.Payload.Salt {
		t.Fatal("challenges must carry unique random ids and salts")
	}
	if a.Payload.V != protocolVersion {
		t.Fatal("challenge must carry the protocol version")
	}
}
