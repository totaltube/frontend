package site

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/flosch/pongo2/v6"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/pow"
	"sersh.com/totaltube/frontend/types"
)

// setupPowGateEnv installs a minimal global config with the PoW secret and
// restores the previous one on cleanup.
func setupPowGateEnv(t *testing.T) {
	t.Helper()
	previous := internal.Config
	internal.Config = &internal.ConfigT{}
	internal.Config.General.SearchPowSecret = "test-pow-secret"
	t.Cleanup(func() { internal.Config = previous })
}

// extractGateChallenge pulls the signed challenge config out of an
// interstitial page returned by require_pow.
func extractGateChallenge(t *testing.T, page string) (token, salt string, difficulty int) {
	t.Helper()
	marker := "var CONFIG = "
	start := strings.Index(page, marker)
	if start < 0 {
		t.Fatal("interstitial has no CONFIG")
	}
	start += len(marker)
	end := strings.Index(page[start:], ";\n")
	if end < 0 {
		t.Fatal("interstitial CONFIG is not terminated")
	}
	var cfg struct {
		Challenge  string `json:"challenge"`
		Salt       string `json:"salt"`
		Difficulty int    `json:"difficulty"`
	}
	if err := json.Unmarshal([]byte(page[start:start+end]), &cfg); err != nil {
		t.Fatalf("bad CONFIG json: %v", err)
	}
	return cfg.Challenge, cfg.Salt, cfg.Difficulty
}

// solveNonce brute-forces a nonce meeting the difficulty for a salt, the
// same way the browser worker does (test-only).
func solveNonce(salt string, difficulty int) string {
	for nonce := uint64(0); ; nonce++ {
		candidate := strconv.FormatUint(nonce, 16)
		digest := sha256.Sum256([]byte(salt + ":" + candidate))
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
		if bits >= difficulty {
			return candidate
		}
	}
}

func TestRequirePowChallengesThenPasses(t *testing.T) {
	setupPowGateEnv(t)
	target := "http://test.com/iwjcxvideo/porn/slug1.html?count_type=out&content_id=55"

	// First request: no proof — require_pow returns the interstitial.
	rec1 := httptest.NewRecorder()
	req1 := httptest.NewRequest("GET", target, nil)
	ctx := pongo2.Context{}
	addPowGateFunction(ctx, rec1, req1, "203.0.113.10")
	requirePow := ctx["require_pow"].(func(map[string]any) any)

	pending := requirePow(map[string]any{"bits": 12, "ttl": 0})
	ret, ok := pending.(customSendRet)
	page := string(ret.data)
	if !ok || !strings.Contains(page, "Verifying your browser") {
		t.Fatalf("first call must return the interstitial, got %T", pending)
	}
	if ret.code != 403 {
		t.Fatalf("challenge status = %d, want 403", ret.code)
	}
	if ret.headers.Get("Cache-Control") != "private,no-store" {
		t.Fatal("interstitial must be no-store")
	}
	if len(rec1.Result().Cookies()) == 0 {
		t.Fatal("interstitial must set the session cookie")
	}
	token, salt, difficulty := extractGateChallenge(t, page)
	if difficulty != 12 {
		t.Fatalf("difficulty = %d, want 12", difficulty)
	}

	// Solve at the requested difficulty and verify via the shared endpoint.
	nonce := solveNonce(salt, difficulty)
	body := `{"challenge":` + strconv.Quote(token) + `,"nonce":` + strconv.Quote(nonce) + `}`
	verifyReq := httptest.NewRequest("POST", "http://test.com/_sp_verify", strings.NewReader(body))
	for _, c := range rec1.Result().Cookies() {
		verifyReq.AddCookie(c)
	}
	verifyReq = verifyReq.WithContext(context.WithValue(verifyReq.Context(), types.ContextKeyConfig, types.NewConfig()))
	verifyRec := httptest.NewRecorder()
	pow.VerifyHandler().ServeHTTP(verifyRec, verifyReq)
	if verifyRec.Code != 200 {
		t.Fatalf("verify failed: %d %s", verifyRec.Code, verifyRec.Body.String())
	}
	var resp struct{ Proof string }
	if err := json.Unmarshal(verifyRec.Body.Bytes(), &resp); err != nil || resp.Proof == "" {
		t.Fatalf("no proof in verify response: %s", verifyRec.Body.String())
	}

	// Redirect back with the proof: the gate passes and strips _sp...
	req2 := httptest.NewRequest("GET", target+"&_sp="+resp.Proof, nil)
	for _, c := range rec1.Result().Cookies() {
		req2.AddCookie(c)
	}
	rec2 := httptest.NewRecorder()
	ctx2 := pongo2.Context{}
	addPowGateFunction(ctx2, rec2, req2, "203.0.113.10")
	requirePow2 := ctx2["require_pow"].(func(map[string]any) any)
	if got := requirePow2(map[string]any{"bits": 12}); got != nil {
		t.Fatalf("valid proof must pass, got %T", got)
	}
	if strings.Contains(req2.URL.RawQuery, "_sp=") {
		t.Fatal("_sp must be stripped after the check")
	}

	// ...while a higher difficulty re-challenges on the same proof.
	req3 := httptest.NewRequest("GET", target+"&_sp="+resp.Proof, nil)
	for _, c := range rec1.Result().Cookies() {
		req3.AddCookie(c)
	}
	rec3 := httptest.NewRecorder()
	ctx3 := pongo2.Context{}
	addPowGateFunction(ctx3, rec3, req3, "203.0.113.10")
	requirePow3 := ctx3["require_pow"].(func(map[string]any) any)
	if got := requirePow3(map[string]any{"bits": 13}); got == nil {
		t.Fatal("easier proof must not satisfy a harder gate")
	}
}

func TestRequirePowFailsOpenWithoutSecret(t *testing.T) {
	setupPowGateEnv(t)
	internal.Config.General.SearchPowSecret = "" // misconfiguration

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "http://test.com/out/slug.html", nil)
	ctx := pongo2.Context{}
	addPowGateFunction(ctx, rec, req, "203.0.113.10")
	requirePow := ctx["require_pow"].(func(map[string]any) any)
	if got := requirePow(map[string]any{"bits": 20}); got != nil {
		t.Fatalf("empty secret must fail open, got %T", got)
	}
}
