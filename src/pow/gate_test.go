package pow

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"sersh.com/totaltube/frontend/types"
)

// extractChallenge pulls the embedded challenge config out of a solver page.
func extractChallenge(t *testing.T, page []byte) (token, salt string, difficulty int) {
	t.Helper()
	marker := "var CONFIG = "
	start := strings.Index(string(page), marker)
	if start < 0 {
		t.Fatal("challenge page has no CONFIG")
	}
	start += len(marker)
	end := strings.Index(string(page)[start:], ";\n")
	if end < 0 {
		t.Fatal("challenge page CONFIG is not terminated")
	}
	var cfg struct {
		Challenge  string `json:"challenge"`
		Salt       string `json:"salt"`
		Difficulty int    `json:"difficulty"`
	}
	if err := json.Unmarshal([]byte(string(page)[start:start+end]), &cfg); err != nil {
		t.Fatalf("bad CONFIG json: %v", err)
	}
	return cfg.Challenge, cfg.Salt, cfg.Difficulty
}

// storeSessionCookies copies challenge-response cookies onto a request,
// simulating a browser that stored them before redirecting back.
func storeSessionCookies(req *http.Request, rec *httptest.ResponseRecorder) {
	for _, c := range rec.Result().Cookies() {
		req.AddCookie(c)
	}
}

func TestGateConfigTTLFloor(t *testing.T) {
	setupEnforce(t, nil)
	if got := GateConfig(0).ProofTTL; got != GateProofTTLFloor {
		t.Fatalf("ttl=0 must clamp to the floor window, got %v", got)
	}
	if got := GateConfig(time.Hour).ProofTTL; got != time.Hour {
		t.Fatalf("explicit ttl must be honored, got %v", got)
	}
}

func TestGateChallengeCheckRoundTrip(t *testing.T) {
	setupEnforce(t, nil)
	cfg := GateConfig(0)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "http://example.com/out/porn/slug1.html?cid=5&id=7", nil)

	page := GateChallenge(rec, req, 10, cfg)
	token, salt, difficulty := extractChallenge(t, page)
	if difficulty != 10 {
		t.Fatalf("challenge difficulty = %d, want 10", difficulty)
	}
	if req.URL.RawQuery != "cid=5&id=7" {
		t.Fatalf("gate challenge must not touch the URL, got %q", req.URL.RawQuery)
	}
	if rec.Header().Get("Cache-Control") != "private,no-store" {
		t.Fatal("challenge response must be no-store")
	}

	// Solve and verify through the shared endpoint.
	nonce := solveNonce(salt, difficulty)
	body := `{"challenge":` + strconv.Quote(token) + `,"nonce":` + strconv.Quote(nonce) + `}`
	verifyReq := httptest.NewRequest("POST", "http://example.com/_sp_verify", strings.NewReader(body))
	storeSessionCookies(verifyReq, rec)
	verifyReq = verifyReq.WithContext(context.WithValue(verifyReq.Context(), types.ContextKeyConfig, types.NewConfig()))
	verifyRec := httptest.NewRecorder()
	VerifyHandler().ServeHTTP(verifyRec, verifyReq)
	if verifyRec.Code != 200 {
		t.Fatalf("verify failed: %d %s", verifyRec.Code, verifyRec.Body.String())
	}
	var resp struct{ Proof string }
	if err := json.Unmarshal(verifyRec.Body.Bytes(), &resp); err != nil || resp.Proof == "" {
		t.Fatalf("no proof in verify response: %s", verifyRec.Body.String())
	}

	// Redirect back with the proof: the gate passes at its own difficulty...
	gateReq := httptest.NewRequest("GET", "http://example.com/out/porn/slug1.html?cid=5&id=7&_sp="+resp.Proof, nil)
	storeSessionCookies(gateReq, rec)
	gateRec := httptest.NewRecorder()
	if !GateCheck(gateRec, gateReq, cfg, difficulty) {
		t.Fatal("valid proof must pass the gate at its own difficulty")
	}
	if strings.Contains(gateReq.URL.RawQuery, "_sp=") {
		t.Fatal("_sp must be stripped after the check")
	}

	// ...a harder demand rejects the same easy proof...
	hardReq := httptest.NewRequest("GET", "http://example.com/out/porn/slug1.html?cid=5&id=7&_sp="+resp.Proof, nil)
	storeSessionCookies(hardReq, rec)
	if GateCheck(httptest.NewRecorder(), hardReq, GateConfig(0), difficulty+1) {
		t.Fatal("proof solved at lower difficulty must not satisfy a harder gate")
	}

	// ...and another URL never accepts it.
	otherReq := httptest.NewRequest("GET", "http://example.com/out/porn/slug2.html?cid=5&id=8&_sp="+resp.Proof, nil)
	storeSessionCookies(otherReq, rec)
	if GateCheck(httptest.NewRecorder(), otherReq, GateConfig(0), difficulty) {
		t.Fatal("proof must stay bound to its exact URL")
	}
}

// TestGateCheckAfterOuterRouterStrip reproduces the require_pow reload loop:
// the outer router strips the proof parameter from non-search routes before
// the route JS runs, so the gate must pick the proof up from the request
// context instead of the query string.
func TestGateCheckAfterOuterRouterStrip(t *testing.T) {
	setupEnforce(t, nil)
	cfg := GateConfig(0)
	rec := httptest.NewRecorder()
	// Unsorted query in the original link order, like real out-links.
	req := httptest.NewRequest("GET", "http://example.com/ru/s/out/slug.html?t=&cid=&id=9745013&tid=4", nil)

	page := GateChallenge(rec, req, 18, cfg)
	token, salt, difficulty := extractChallenge(t, page)
	nonce := solveNonce(salt, difficulty)
	body := `{"challenge":` + strconv.Quote(token) + `,"nonce":` + strconv.Quote(nonce) + `}`
	verifyReq := httptest.NewRequest("POST", "http://example.com/_sp_verify", strings.NewReader(body))
	storeSessionCookies(verifyReq, rec)
	verifyReq = verifyReq.WithContext(context.WithValue(verifyReq.Context(), types.ContextKeyConfig, types.NewConfig()))
	verifyRec := httptest.NewRecorder()
	VerifyHandler().ServeHTTP(verifyRec, verifyReq)
	if verifyRec.Code != 200 {
		t.Fatalf("verify failed: %d %s", verifyRec.Code, verifyRec.Body.String())
	}
	var resp struct{ Proof string }
	if err := json.Unmarshal(verifyRec.Body.Bytes(), &resp); err != nil || resp.Proof == "" {
		t.Fatalf("no proof in verify response: %s", verifyRec.Body.String())
	}

	// Browser comes back with the original param order plus the appended proof.
	gateReq := httptest.NewRequest("GET",
		"http://example.com/ru/s/out/slug.html?t=&cid=&id=9745013&tid=4&_sp="+resp.Proof, nil)
	storeSessionCookies(gateReq, rec)
	// Outer router strips the parameter before the route handler runs.
	StripProofParam(gateReq)

	gateRec := httptest.NewRecorder()
	if !GateCheck(gateRec, gateReq, cfg, difficulty) {
		t.Fatal("gate must accept a proof that the outer router stripped into context")
	}
}
