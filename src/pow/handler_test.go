package pow

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/middlewares"
	"sersh.com/totaltube/frontend/types"
)

// spyHandler records invocations and can optionally block until released.
type spyHandler struct {
	mu      sync.Mutex
	called  int
	lastReq *http.Request
	block   chan struct{}
}

func (s *spyHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.called++
	s.lastReq = r
	s.mu.Unlock()
	if s.block != nil {
		<-s.block
	}
}

func (s *spyHandler) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.called
}

// throttleSpy records whether the wrapped handler was wrapped by a throttle.
type throttleSpy struct {
	mu     sync.Mutex
	called bool
}

func (s *throttleSpy) Wrap(next http.Handler) http.Handler {
	s.mu.Lock()
	s.called = true
	s.mu.Unlock()
	return next
}

func (s *throttleSpy) isCalled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.called
}

// TestGateFallsBackToRouterThrottle is the regression test for the startup
// ordering bug: gates created during the initial host rebuild (before the
// router's global throttle existed) used to capture a nil limiter and only
// started throttling after a hot reload. The gate must resolve the throttle
// registered by InitRouter (pow.SetRouterThrottle) without any reload.
func TestGateFallsBackToRouterThrottle(t *testing.T) {
	setupEnforce(t, nil)
	SetRouterThrottle(nil) // reset
	defer SetRouterThrottle(nil)

	inner := &spyHandler{}
	// Simulates a gate built during InitRouter startup: no throttle of its own.
	gate := gateFor(nil, nil)
	// InitRouter registers the real limiter after the initial rebuild.
	spy := &throttleSpy{}
	SetRouterThrottle(func(h http.Handler) http.Handler { return spy.Wrap(h) })

	cfg := Resolve(nil)
	ch := createChallenge(cfg, 8, "example.com", "/search/test", "q=1", "sess", time.Now())
	proof := createProof(cfg, ch.Payload, time.Now())
	req := testRequest("GET", "http://example.com/search/test?q=1&_sp="+proof, "8.8.8.8")
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: "sess"})
	rec := httptest.NewRecorder()
	gate.Wrap(inner).ServeHTTP(rec, req)

	if inner.count() != 1 {
		t.Fatalf("proof request must reach the handler, called=%d", inner.count())
	}
	if !spy.isCalled() {
		t.Fatal("startup gate must use the router-registered global limiter without a hot reload")
	}
}

// TestRouterThrottleRegistrationRoundTrip covers the registration API itself
// (including clearing to nil).
func TestRouterThrottleRegistrationRoundTrip(t *testing.T) {
	defer SetRouterThrottle(nil)
	SetRouterThrottle(func(http.Handler) http.Handler { return nil })
	if routerThrottleLoad() == nil {
		t.Fatal("registered throttle must be resolvable")
	}
	SetRouterThrottle(nil)
	if routerThrottleLoad() != nil {
		t.Fatal("cleared throttle must resolve to nil")
	}
}

// testRequest builds a request; with an https URL httptest sets a non-nil TLS
// state, which exercises the Secure-cookie path.
func testRequest(method, target, ip string) *http.Request {
	r := httptest.NewRequest(method, target, nil)
	r = r.WithContext(context.WithValue(r.Context(), types.ContextKeyIp, ip))
	return r
}

// gateFor builds a Gate over the given site config and global throttle. The
// config getter is always injected so tests never touch the disk config store.
func gateFor(siteCfg *types.Config, global func(http.Handler) http.Handler) *Gate {
	g := NewGate("", global)
	g.getConfig = func(string) *types.Config {
		if siteCfg != nil {
			return siteCfg
		}
		return types.NewConfig()
	}
	return g
}

// setupEnforce configures global config with the given site config and returns
// it. Technical limits are pinned to small values so tests can saturate pools.
func setupEnforce(t *testing.T, rules []types.SearchPowCompiledRule) *types.Config {
	t.Helper()
	internal.Config.General.SearchPowMode = ModeEnforce
	internal.Config.General.SearchPowDifficulty = 8
	internal.Config.General.SearchPowSecret = "test-secret"
	internal.Config.General.SearchPowChallengeInflight = 2
	internal.Config.General.SearchPowVerifyInflight = 1
	internal.Config.General.SearchPowSearchInflight = 1
	internal.Config.General.SearchCachedMaxInflight = 1
	internal.Config.General.SearchPowChallengeTTL = types.Duration(2 * time.Minute)
	internal.Config.General.SearchPowProofTTL = types.Duration(5 * time.Minute)
	internal.Config.General.SearchPowCompiledRules = rules
	Init()
	site := types.NewConfig()
	return site
}

func TestGateModeOffExactLegacyFlow(t *testing.T) {
	setupEnforce(t, nil)
	internal.Config.General.SearchPowMode = ModeOff
	Init()

	inner := &spyHandler{}
	gate := gateFor(nil, nil)
	rec := httptest.NewRecorder()
	req := testRequest("GET", "http://example.com/search/test?_sp=stale&q=1", "8.8.8.8")
	gate.Wrap(inner).ServeHTTP(rec, req)

	if inner.count() != 1 {
		t.Fatalf("mode=off must invoke the handler directly, called=%d", inner.count())
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("unexpected status %d", rec.Code)
	}
	inner.mu.Lock()
	rawQuery := inner.lastReq.URL.RawQuery
	inner.mu.Unlock()
	if strings.Contains(rawQuery, "_sp") {
		t.Fatalf("proof param must be stripped in legacy flow, got %q", rawQuery)
	}
}

func TestGateNoProofNeverInvokesHandler(t *testing.T) {
	setupEnforce(t, nil)
	inner := &spyHandler{}
	gate := gateFor(nil, nil)
	rec := httptest.NewRecorder()
	gate.Wrap(inner).ServeHTTP(rec, testRequest("GET", "http://example.com/search/test?q=1", "8.8.8.8"))

	if inner.count() != 0 {
		t.Fatal("without a proof the expensive handler must never run")
	}
	if rec.Code != http.StatusForbidden {
		t.Fatalf("challenge page must be served with 403, got %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Verifying your browser") {
		t.Fatal("challenge page must contain the PoW script")
	}
	if ct := rec.Header().Get("Cache-Control"); ct != "private,no-store" {
		t.Fatalf("challenge page must be no-store, got %q", ct)
	}
	if rt := rec.Header().Get("X-Robots-Tag"); rt != "noindex,nofollow" {
		t.Fatalf("challenge page must be noindex, got %q", rt)
	}
	cookies := rec.Result().Cookies()
	found := false
	for _, c := range cookies {
		if c.Name == SessionCookieName && c.Value != "" {
			found = true
		}
	}
	if !found {
		t.Fatal("challenge must set the session nonce cookie")
	}
}

func TestGateValidProofServes(t *testing.T) {
	setupEnforce(t, nil)
	inner := &spyHandler{}
	gate := gateFor(nil, nil)

	// Full client flow: challenge -> solve -> verify -> proof -> reload.
	chReq := testRequest("GET", "http://example.com/search/test?q=1", "8.8.8.8")
	rec := httptest.NewRecorder()
	gate.Wrap(inner).ServeHTTP(rec, chReq)
	session := ""
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionCookieName {
			session = c.Value
		}
	}
	config := challengePageConfig{}
	_ = json.Unmarshal(extractConfigJSON(t, rec.Body.String()), &config)
	cfg := Resolve(nil)
	ch, err := verifyChallengeToken(cfg, config.Challenge, "example.com", session, time.Now())
	if err != nil {
		t.Fatalf("challenge from page must verify: %v", err)
	}
	proof := createProof(cfg, *ch, time.Now())

	// Reload with the proof.
	proofReq := testRequest("GET", "http://example.com/search/test?q=1&_sp="+proof, "8.8.8.8")
	proofReq.AddCookie(&http.Cookie{Name: SessionCookieName, Value: session})
	rec2 := httptest.NewRecorder()
	gate.Wrap(inner).ServeHTTP(rec2, proofReq)

	if inner.count() != 1 {
		t.Fatalf("valid proof must reach the handler, called=%d", inner.count())
	}
	if rec2.Code != http.StatusOK {
		t.Fatalf("unexpected status %d", rec2.Code)
	}
	inner.mu.Lock()
	rawQuery := inner.lastReq.URL.RawQuery
	inner.mu.Unlock()
	if strings.Contains(rawQuery, "_sp") {
		t.Fatalf("proof param must be stripped before the handler, got %q", rawQuery)
	}
}

func TestGateExpiredOrInvalidProofReissuesChallenge(t *testing.T) {
	setupEnforce(t, nil)
	inner := &spyHandler{}
	gate := gateFor(nil, nil)

	rec := httptest.NewRecorder()
	req := testRequest("GET", "http://example.com/search/test?q=1&_sp=garbage", "8.8.8.8")
	gate.Wrap(inner).ServeHTTP(rec, req)
	if inner.count() != 0 {
		t.Fatal("invalid proof must not reach the handler")
	}
	if !strings.Contains(rec.Body.String(), "Verifying your browser") {
		t.Fatal("invalid proof must re-issue a challenge")
	}
}

func TestGateSeBotExempt(t *testing.T) {
	setupEnforce(t, nil)
	oldLookup := SeBotLookup
	SeBotLookup = func(ip string) (bool, error) { return ip == "66.249.66.1", nil }
	defer func() { SeBotLookup = oldLookup }()

	inner := &spyHandler{}
	gate := gateFor(nil, nil)
	rec := httptest.NewRecorder()
	gate.Wrap(inner).ServeHTTP(rec, testRequest("GET", "http://example.com/search/test?q=1", "66.249.66.1"))
	if inner.count() != 1 || rec.Code != http.StatusOK {
		t.Fatalf("verified SE bot must be exempt and reach the handler, called=%d code=%d", inner.count(), rec.Code)
	}
	if strings.Contains(rec.Body.String(), "Verifying your browser") {
		t.Fatal("SE bot must not get a challenge page")
	}

	// Exempt traffic still consumes the search work slot: saturate it.
	blocker := &spyHandler{block: make(chan struct{})}
	gate2 := gateFor(nil, nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		gate2.Wrap(blocker).ServeHTTP(httptest.NewRecorder(), testRequest("GET", "http://example.com/search/a?q=1", "66.249.66.1"))
	}()
	waitFor(func() bool { return limiterSetLoad().search.Active() == 1 })
	rec2 := httptest.NewRecorder()
	gate2.Wrap(inner).ServeHTTP(rec2, testRequest("GET", "http://example.com/search/b?q=1", "66.249.66.1"))
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("exempt traffic must be limited by the search slot, got %d", rec2.Code)
	}
	if ra := rec2.Header().Get("Retry-After"); ra == "" {
		t.Fatal("429 must carry Retry-After")
	}
	close(blocker.block)
	<-done

	// Exempt traffic must also consume the GLOBAL limiter: a gate with a
	// throttle must wrap the handler for verified SE bot requests.
	spy := &throttleSpy{}
	gate3 := gateFor(nil, func(h http.Handler) http.Handler { return spy.Wrap(h) })
	rec3 := httptest.NewRecorder()
	gate3.Wrap(inner).ServeHTTP(rec3, testRequest("GET", "http://example.com/search/c?q=1", "66.249.66.1"))
	if inner.count() != 2 {
		t.Fatalf("SE bot exempt traffic must reach the handler, called=%d", inner.count())
	}
	if !spy.isCalled() {
		t.Fatal("SE bot exempt traffic must consume the global limiter")
	}
}

func TestGateSpoofedUANotExempt(t *testing.T) {
	setupEnforce(t, nil)
	oldLookup := SeBotLookup
	SeBotLookup = func(string) (bool, error) { return false, nil }
	defer func() { SeBotLookup = oldLookup }()

	inner := &spyHandler{}
	gate := gateFor(nil, nil)
	rec := httptest.NewRecorder()
	req := testRequest("GET", "http://example.com/search/test?q=1", "8.8.8.8")
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)")
	gate.Wrap(inner).ServeHTTP(rec, req)
	if inner.count() != 0 {
		t.Fatal("spoofed UA must not exempt from PoW (only verified IPs are)")
	}
	if !strings.Contains(rec.Body.String(), "Verifying your browser") {
		t.Fatal("spoofed UA must get a challenge")
	}
}

func TestGateRuleExempt(t *testing.T) {
	setupEnforce(t, []types.SearchPowCompiledRule{{
		SearchPowRule: types.SearchPowRule{Action: ActionExempt, Countries: []string{"CN"}},
	}})
	oldPolicy := policyLookups
	policyLookups = func() Lookups {
		return Lookups{Country: func(ip net.IP) (string, error) { return "CN", nil }}
	}
	defer func() { policyLookups = oldPolicy }()

	inner := &spyHandler{}
	gate := gateFor(nil, nil)
	rec := httptest.NewRecorder()
	gate.Wrap(inner).ServeHTTP(rec, testRequest("GET", "http://example.com/search/test?q=1", "1.1.1.1"))
	if inner.count() != 1 {
		t.Fatalf("rule-exempt traffic must reach the handler, called=%d", inner.count())
	}
}

func TestGateChallengeBypassesGlobalSlots(t *testing.T) {
	setupEnforce(t, nil)
	// Hold the only global slot with a slow request.
	global := middlewares.ThrottleWithPriority(1, 0, 0, time.Second, time.Second, 5, 5, 5,
		func(*http.Request) middlewares.Priority { return middlewares.PriorityNormal })
	blocker := &spyHandler{block: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		global(blocker).ServeHTTP(httptest.NewRecorder(), testRequest("GET", "http://example.com/", "8.8.8.8"))
	}()
	defer func() {
		close(blocker.block)
		<-done
	}()
	waitFor(func() bool { return middlewares.ThrottleStatsSnapshot().Active == 1 })

	// Challenge issuance must NOT consume the global slot: served immediately.
	inner := &spyHandler{}
	gate := gateFor(nil, global)
	start := time.Now()
	rec := httptest.NewRecorder()
	gate.Wrap(inner).ServeHTTP(rec, testRequest("GET", "http://example.com/search/test?q=1", "8.8.8.8"))
	if time.Since(start) > 500*time.Millisecond {
		t.Fatal("challenge issuance must not wait on the global throttle")
	}
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "Verifying your browser") {
		t.Fatalf("challenge must be served while global slots are busy, got %d", rec.Code)
	}
}

func TestGateProofConsumesSearchAndGlobal(t *testing.T) {
	setupEnforce(t, nil)
	inner := &spyHandler{}

	// Produce a valid proof for /search/test.
	cfg := Resolve(nil)
	ch := createChallenge(cfg, 8, "example.com", "/search/test", "q=1", "sess", time.Now())
	proof := createProof(cfg, ch.Payload, time.Now())

	// Global slot held: a normal-priority proof request must wait for capacity
	// even with a zero configured backlog, proving the proof path goes through
	// the global limiter without rejecting an ordinary user.
	global := middlewares.ThrottleWithPriority(1, 0, 0, time.Second, time.Second, 5, 5, 5,
		func(*http.Request) middlewares.Priority { return middlewares.PriorityNormal })
	blocker := &spyHandler{block: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		global(blocker).ServeHTTP(httptest.NewRecorder(), testRequest("GET", "http://example.com/", "8.8.8.8"))
	}()
	waitFor(func() bool { return middlewares.ThrottleStatsSnapshot().Active == 1 })

	gate := gateFor(nil, global)
	req := testRequest("GET", "http://example.com/search/test?q=1&_sp="+proof, "8.8.8.8")
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: "sess"})
	rec := httptest.NewRecorder()
	proofDone := make(chan struct{})
	go func() {
		defer close(proofDone)
		gate.Wrap(inner).ServeHTTP(rec, req)
	}()
	waitFor(func() bool { return middlewares.ThrottleStatsSnapshot().PendingNormal == 1 })
	select {
	case <-proofDone:
		close(blocker.block)
		<-done
		t.Fatalf("normal proof request completed before global capacity was released, got %d", rec.Code)
	default:
	}
	close(blocker.block)
	<-done
	select {
	case <-proofDone:
	case <-time.After(time.Second):
		t.Fatal("normal proof request did not continue after global capacity was released")
	}
	if inner.count() != 1 {
		t.Fatalf("normal proof request must reach the handler after waiting, called=%d", inner.count())
	}

	// Now hold the SEARCH slot: the next proof request must be rejected by the
	// search pool before even reaching the global limiter (fixed order
	// search -> global).
	chB := createChallenge(cfg, 8, "example.com", "/search/b", "q=1", "sess", time.Now())
	proofB := createProof(cfg, chB.Payload, time.Now())
	chA := createChallenge(cfg, 8, "example.com", "/search/a", "q=1", "sess", time.Now())
	proofA := createProof(cfg, chA.Payload, time.Now())
	blocker2 := &spyHandler{block: make(chan struct{})}
	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		blockerReq := testRequest("GET", "http://example.com/search/a?q=1&_sp="+proofA, "8.8.8.8")
		blockerReq.AddCookie(&http.Cookie{Name: SessionCookieName, Value: "sess"})
		gate.Wrap(blocker2).ServeHTTP(httptest.NewRecorder(), blockerReq)
	}()
	defer func() {
		close(blocker2.block)
		<-done2
	}()
	waitFor(func() bool { return limiterSetLoad().search.Active() == 1 })

	rec2 := httptest.NewRecorder()
	req2 := testRequest("GET", "http://example.com/search/b?q=1&_sp="+proofB, "8.8.8.8")
	req2.AddCookie(&http.Cookie{Name: SessionCookieName, Value: "sess"})
	gate.Wrap(inner).ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("search slot saturation must reject proof requests, got %d", rec2.Code)
	}
}

func TestChallengeSessionCookieSecureOnTLS(t *testing.T) {
	setupEnforce(t, nil)
	inner := &spyHandler{}
	gate := gateFor(nil, nil)

	// TLS request: the session cookie must be Secure.
	rec := httptest.NewRecorder()
	gate.Wrap(inner).ServeHTTP(rec, testRequest("GET", "https://example.com/search/test?q=1", "8.8.8.8"))
	secure := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionCookieName {
			secure = c.Secure
		}
	}
	if !secure {
		t.Fatal("session cookie must be Secure on a TLS connection")
	}

	// Plain HTTP request: the session cookie must NOT be Secure.
	rec2 := httptest.NewRecorder()
	gate.Wrap(inner).ServeHTTP(rec2, testRequest("GET", "http://example.com/search/test?q=1", "8.8.8.8"))
	for _, c := range rec2.Result().Cookies() {
		if c.Name == SessionCookieName && c.Secure {
			t.Fatal("session cookie must not be Secure on plain HTTP")
		}
	}
}

// TestChallengeSessionCookieSecureBehindProxy covers plain HTTP in front of a
// TLS-terminating reverse proxy: the forwarded scheme must mark the session
// cookie Secure. The flag is cosmetic (no auth decision), so header spoofing
// is accepted without special handling.
func TestChallengeSessionCookieSecureBehindProxy(t *testing.T) {
	setupEnforce(t, nil)
	inner := &spyHandler{}
	gate := gateFor(nil, nil)

	for _, tc := range []struct {
		name       string
		header     string
		wantSecure bool
	}{
		{"x-forwarded-proto https", "X-Forwarded-Proto: https", true},
		{"x-forwarded-proto uppercase, comma list", "X-Forwarded-Proto: HTTPS, http", true},
		{"x-forwarded-proto http", "X-Forwarded-Proto: http", false},
		{"forwarded proto https", "Forwarded: for=1.2.3.4;proto=https;host=example.com", true},
		{"no forwarding headers", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := testRequest("GET", "http://example.com/search/test?q=1", "8.8.8.8")
			if tc.header != "" {
				k, v, _ := strings.Cut(tc.header, ": ")
				req.Header.Set(k, v)
			}
			gate.Wrap(inner).ServeHTTP(rec, req)
			secure := false
			for _, c := range rec.Result().Cookies() {
				if c.Name == SessionCookieName {
					secure = c.Secure
				}
			}
			if secure != tc.wantSecure {
				t.Fatalf("Secure = %v, want %v", secure, tc.wantSecure)
			}
		})
	}
}

func TestVerifyHandlerFlow(t *testing.T) {
	setupEnforce(t, nil)
	setupEnforce(t, nil)
	cfg := Resolve(nil)
	ch := createChallenge(cfg, 8, "example.com", "/search/test", "q=1", "sess", time.Now())
	nonce := solveNonce(ch.Payload.Salt, ch.Payload.D)

	body, _ := json.Marshal(map[string]string{"challenge": ch.Token, "nonce": nonce})
	req := testRequest("POST", "http://example.com/_sp_verify", "8.8.8.8")
	req.Body = io.NopCloser(strings.NewReader(string(body)))
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyConfig, types.NewConfig()))
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: "sess"})

	rec := httptest.NewRecorder()
	VerifyHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("verify must return 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Proof string `json:"proof"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Proof == "" {
		t.Fatalf("verify must return a proof, got %q", rec.Body.String())
	}
	if err := verifyProofToken(cfg, resp.Proof, "example.com", "/search/test", "q=1", "sess", time.Now()); err != nil {
		t.Fatalf("proof from verify endpoint must be spendable: %v", err)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private,no-store" {
		t.Fatalf("verify response must be no-store, got %q", cc)
	}
	if rt := rec.Header().Get("X-Robots-Tag"); rt != "noindex,nofollow" {
		t.Fatalf("verify response must be noindex, got %q", rt)
	}
}

func TestVerifyHandlerRequiresPost(t *testing.T) {
	setupEnforce(t, nil)
	req := testRequest("GET", "http://example.com/_sp_verify", "8.8.8.8")
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyConfig, types.NewConfig()))
	rec := httptest.NewRecorder()
	VerifyHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("non-POST verify request must be 405, got %d", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); allow != http.MethodPost {
		t.Fatalf("405 must advertise Allow: POST, got %q", allow)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private,no-store" {
		t.Fatalf("405 response must be no-store, got %q", cc)
	}
	if rt := rec.Header().Get("X-Robots-Tag"); rt != "noindex,nofollow" {
		t.Fatalf("405 response must be noindex, got %q", rt)
	}
}

func TestVerifyHandlerInvalidNonce(t *testing.T) {
	setupEnforce(t, nil)
	ch := createChallenge(Resolve(nil), 8, "example.com", "/search/test", "q=1", "sess", time.Now())
	body, _ := json.Marshal(map[string]string{"challenge": ch.Token, "nonce": "0000"})
	req := testRequest("POST", "http://example.com/_sp_verify", "8.8.8.8")
	req.Body = io.NopCloser(strings.NewReader(string(body)))
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyConfig, types.NewConfig()))
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: "sess"})
	rec := httptest.NewRecorder()
	VerifyHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid nonce must be 400, got %d", rec.Code)
	}
}

func TestVerifyHandlerExpiredChallenge(t *testing.T) {
	setupEnforce(t, nil)
	cfg := Resolve(nil)
	ch := createChallenge(cfg, 8, "example.com", "/search/test", "q=1", "sess", time.Now().Add(-3*time.Minute))
	nonce := solveNonce(ch.Payload.Salt, ch.Payload.D)
	body, _ := json.Marshal(map[string]string{"challenge": ch.Token, "nonce": nonce})
	req := testRequest("POST", "http://example.com/_sp_verify", "8.8.8.8")
	req.Body = io.NopCloser(strings.NewReader(string(body)))
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyConfig, types.NewConfig()))
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: "sess"})
	rec := httptest.NewRecorder()
	VerifyHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "expired") {
		t.Fatalf("expired challenge must be 400 expired, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestVerifyHandlerModeOff(t *testing.T) {
	setupEnforce(t, nil)
	internal.Config.General.SearchPowMode = ModeOff
	Init()
	req := testRequest("POST", "http://example.com/_sp_verify", "8.8.8.8")
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyConfig, types.NewConfig()))
	rec := httptest.NewRecorder()
	VerifyHandler().ServeHTTP(rec, req)
	// The endpoint stays available for route-level gates even when the search
	// gate is off; a garbage body is rejected as invalid instead.
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("verify endpoint must reject invalid bodies regardless of mode, got %d", rec.Code)
	}
}

// blockingReader blocks Read until released, keeping a verify slot held.
type blockingReader struct {
	ch chan struct{}
}

func (b *blockingReader) Read(p []byte) (int, error) {
	<-b.ch
	return 0, io.EOF
}

func (b *blockingReader) Close() error { return nil }

func TestVerifyHandlerRejected(t *testing.T) {
	setupEnforce(t, nil)
	br := &blockingReader{ch: make(chan struct{})}
	req := testRequest("POST", "http://example.com/_sp_verify", "8.8.8.8")
	req.Body = br
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyConfig, types.NewConfig()))
	done := make(chan struct{})
	go func() {
		defer close(done)
		VerifyHandler().ServeHTTP(httptest.NewRecorder(), req)
	}()
	defer func() {
		close(br.ch)
		<-done
	}()
	waitFor(func() bool { return limiterSetLoad().verify.Active() == 1 })

	req2 := testRequest("POST", "http://example.com/_sp_verify", "8.8.8.8")
	req2 = req2.WithContext(context.WithValue(req2.Context(), types.ContextKeyConfig, types.NewConfig()))
	rec := httptest.NewRecorder()
	VerifyHandler().ServeHTTP(rec, req2)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("verify pool saturation must 429, got %d", rec.Code)
	}
	if ra := rec.Header().Get("Retry-After"); ra == "" {
		t.Fatal("verify 429 must carry Retry-After")
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private,no-store" {
		t.Fatalf("verify 429 must be no-store, got %q", cc)
	}
	if rt := rec.Header().Get("X-Robots-Tag"); rt != "noindex,nofollow" {
		t.Fatalf("verify 429 must be noindex, got %q", rt)
	}
}

func TestGateSearchSaturation(t *testing.T) {
	setupEnforce(t, nil)
	cfg := Resolve(nil)
	chA := createChallenge(cfg, 8, "example.com", "/search/a", "q=1", "sess", time.Now())
	proofA := createProof(cfg, chA.Payload, time.Now())
	blocker := &spyHandler{block: make(chan struct{})}
	gate := gateFor(nil, nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		blockerReq := testRequest("GET", "http://example.com/search/a?q=1&_sp="+proofA, "8.8.8.8")
		blockerReq.AddCookie(&http.Cookie{Name: SessionCookieName, Value: "sess"})
		gate.Wrap(blocker).ServeHTTP(httptest.NewRecorder(), blockerReq)
	}()
	defer func() {
		close(blocker.block)
		<-done
	}()
	waitFor(func() bool { return limiterSetLoad().search.Active() == 1 })

	// Second search request (with a valid proof): immediate 429 from the
	// saturated search pool, no backlog. Home/content routes are unaffected —
	// they never go through the gate or the search pool (see router dispatch
	// tests).
	chB := createChallenge(cfg, 8, "example.com", "/search/b", "q=1", "sess", time.Now())
	proofB := createProof(cfg, chB.Payload, time.Now())
	inner := &spyHandler{}
	rec := httptest.NewRecorder()
	start := time.Now()
	req2 := testRequest("GET", "http://example.com/search/b?q=1&_sp="+proofB, "8.8.8.8")
	req2.AddCookie(&http.Cookie{Name: SessionCookieName, Value: "sess"})
	gate.Wrap(inner).ServeHTTP(rec, req2)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("search saturation must reject with 429, got %d", rec.Code)
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Fatal("rejection must be immediate, no queueing")
	}
	if inner.count() != 0 {
		t.Fatal("rejected request must not run the handler")
	}
}

func TestGateNonGetPassesThrough(t *testing.T) {
	setupEnforce(t, nil)
	inner := &spyHandler{}
	gate := gateFor(nil, nil)
	rec := httptest.NewRecorder()
	gate.Wrap(inner).ServeHTTP(rec, testRequest("POST", "http://example.com/search/test", "8.8.8.8"))
	if inner.count() != 1 {
		t.Fatalf("non-GET requests must pass through the gate, called=%d", inner.count())
	}
}

func waitFor(cond func() bool) {
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			panic("condition not met in time")
		}
		time.Sleep(time.Millisecond)
	}
}

// extractConfigJSON pulls the CONFIG = {...}; object out of the challenge page
// for tests that need to drive the client side.
func extractConfigJSON(t *testing.T, page string) []byte {
	t.Helper()
	start := strings.Index(page, "CONFIG = ")
	if start < 0 {
		t.Fatal("challenge page has no CONFIG")
	}
	start += len("CONFIG = ")
	depth := 0
	for i := start; i < len(page); i++ {
		switch page[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return []byte(page[start : i+1])
			}
		}
	}
	t.Fatal("unterminated CONFIG object")
	return nil
}
