package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"sersh.com/totaltube/frontend/helpers"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/middlewares"
	"sersh.com/totaltube/frontend/pow"
	"sersh.com/totaltube/frontend/types"
)

func testSiteConfig() *types.Config {
	cfg := types.NewConfig()
	cfg.Routes.Search = "/search/{query}"
	cfg.Routes.SearchPagination = "/search/page-{page}"
	return cfg
}

func initTestEnv(t *testing.T) {
	t.Helper()
	internal.Config = &internal.ConfigT{}
	internal.Config.General.SearchPowMode = pow.ModeEnforce
	internal.Config.General.SearchPowDifficulty = 8
	internal.Config.General.SearchPowSecret = "test-secret"
	internal.Config.General.SearchPowChallengeInflight = 2
	internal.Config.General.SearchPowVerifyInflight = 1
	internal.Config.General.SearchPowSearchInflight = 10
	internal.Config.General.SearchPowChallengeTTL = types.Duration(2 * time.Minute)
	internal.Config.General.SearchPowProofTTL = types.Duration(5 * time.Minute)
	pow.Init()
	pow.SeBotLookup = func(string) (bool, error) { return false, nil }
}

func waitForWith(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestBuildSearchMatchersSimple(t *testing.T) {
	cfg := testSiteConfig()
	matchers := buildSearchMatchers(cfg, "")
	if len(matchers) != 2 {
		t.Fatalf("matchers = %d, want 2 (search + pagination)", len(matchers))
	}
	cases := map[string]bool{
		"/search/hello":              true,
		"/search/hello/":             true, // trailing slash (chi StripSlashes)
		"/search/page-2":             true,
		"/search/page-2/":            true,
		"/search/":                   false,
		"/search":                    false,
		"/search/hello/extra":        false,
		"/category/hello":            false,
		"/en/search/hello":           false, // no multi-language configured
		"/search/page-abc":           true,  // a {query} route, not {page}
		"/search/page-2/extra":       false,
		"/search/a/b":                false, // encoded slash decodes to a path separator
		"/search/a%20b":              true,
		"/search/%D0%BF%D1%80%D0%BE": true,
	}
	for path, want := range cases {
		if got := matchesSearchRoute(path, matchers); got != want {
			t.Errorf("matchesSearchRoute(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestBuildSearchMatchersNoRoutes(t *testing.T) {
	cfg := testSiteConfig()
	cfg.Routes.Search = ""
	cfg.Routes.SearchPagination = "-"
	if m := buildSearchMatchers(cfg, ""); m != nil {
		t.Fatalf("no configured search routes must yield nil matchers, got %v", m)
	}
}

func TestBuildSearchMatchersMultilang(t *testing.T) {
	cfg := testSiteConfig()
	cfg.General.MultiLanguage = true
	cfg.Routes.LanguageTemplate = "/{lang}{route}"
	internal.InitLanguages([]types.Language{{Id: "en", Locale: "en_US"}, {Id: "ru", Locale: "ru_RU"}, {Id: "de", Locale: "de_DE"}})
	matchers := buildSearchMatchers(cfg, "")
	cases := map[string]bool{
		"/search/hello":     true, // base route (language detect)
		"/en/search/hello":  true,
		"/ru/search/hello":  true,
		"/de/search/page-2": true,
		"/fr/search/hello":  false, // only registered languages expand
		"/es/search/hello":  false,
		"/xx/search/hello":  false, // unknown lang segment is not a registered route
		"/search/page-2":    true,
		"/category/hello":   false,
	}
	for path, want := range cases {
		if got := matchesSearchRoute(path, matchers); got != want {
			t.Errorf("multilang matchesSearchRoute(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestBuildSearchMatchersCustomMultilangTemplate(t *testing.T) {
	cfg := testSiteConfig()
	cfg.General.MultiLanguage = true
	cfg.Routes.LanguageTemplate = "/{lang}{route}"
	cfg.Routes.Custom = map[string]string{
		"search":           "/search/{query}",
		"search_multilang": "/go/{lang}/{query}",
	}
	internal.InitLanguages([]types.Language{{Id: "en", Locale: "en_US"}})
	matchers := buildSearchMatchers(cfg, "")
	cases := map[string]bool{
		"/search/hello":    true, // base still registered (route has no {lang})
		"/go/en/hello":     true, // custom multilang template expansion
		"/en/search/hello": false,
	}
	for path, want := range cases {
		if got := matchesSearchRoute(path, matchers); got != want {
			t.Errorf("custom multilang matchesSearchRoute(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestBuildSearchMatchersLangInRoute(t *testing.T) {
	cfg := testSiteConfig()
	cfg.General.MultiLanguage = true
	cfg.Routes.Search = "/{lang}/search/{query}"
	cfg.Routes.SearchPagination = "-"
	internal.InitLanguages([]types.Language{{Id: "en", Locale: "en_US"}, {Id: "ru", Locale: "ru_RU"}})
	// Multi-language mode: base route NOT registered for {lang}-containing routes.
	matchers := buildSearchMatchers(cfg, "")
	if matchesSearchRoute("/search/hello", matchers) {
		t.Fatal("base route must not be registered for {lang}-containing search routes")
	}
	if !matchesSearchRoute("/en/search/hello", matchers) || !matchesSearchRoute("/ru/search/hello", matchers) {
		t.Fatal("language-prefixed search routes must match")
	}
	// Dedicated domain: {lang} is stripped from the path.
	dedicated := buildSearchMatchers(cfg, "en")
	if !matchesSearchRoute("/search/hello", dedicated) {
		t.Fatal("dedicated domain must match the clean path")
	}
	if matchesSearchRoute("/en/search/hello", dedicated) {
		t.Fatal("dedicated domain must not match the language-prefixed path")
	}
}

// spyMiddleware records whether it wrapped the inner handler.
type spyMiddleware struct {
	mu      sync.Mutex
	called  bool
	wrapped http.Handler
}

func (s *spyMiddleware) Wrap(next http.Handler) http.Handler {
	s.mu.Lock()
	s.called = true
	s.wrapped = next
	s.mu.Unlock()
	return next
}

type recHandler struct {
	mu     sync.Mutex
	called int
}

func (h *recHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	h.called++
	h.mu.Unlock()
}

func (h *recHandler) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.called
}

func TestDispatchHostSearchClassification(t *testing.T) {
	initTestEnv(t)
	cfg := testSiteConfig()
	inner := &recHandler{}
	throttle := &spyMiddleware{}
	spec := &hostPowSpec{
		searchMatchers: buildSearchMatchers(cfg, ""),
		verifyPath:     pow.VerifyPath,
	}
	hosts := map[string]http.Handler{"example.com": inner}
	specs := map[string]*hostPowSpec{"example.com": spec}
	outRoutes := map[string]string{"example.com": cfg.Routes.Out}

	// Search is a normal page now: it goes through the outer global throttle.
	// PoW (if any) is applied later by a prehook / require_pow.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "http://example.com/search/test?q=1", nil)
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyIp, "8.8.8.8"))
	dispatchHostRequest(rec, req, "example.com", hosts, outRoutes, specs, throttle.Wrap)
	if !throttle.called {
		t.Fatal("search request must go through the outer global throttle wrapper")
	}
	if inner.count() != 1 {
		t.Fatal("search route must reach the site router handler")
	}

	// Verify endpoint: served directly, no gate, no global throttle.
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest("POST", "http://example.com"+pow.VerifyPath, nil)
	req2 = req2.WithContext(context.WithValue(req2.Context(), types.ContextKeyIp, "8.8.8.8"))
	req2 = req2.WithContext(context.WithValue(req2.Context(), types.ContextKeyConfig, types.NewConfig()))
	dispatchHostRequest(rec2, req2, "example.com", hosts, outRoutes, specs, throttle.Wrap)
	if inner.count() != 2 {
		t.Fatal("verify endpoint must be served by the host handler directly")
	}

	// Home route: legacy global throttle path, _sp stripped.
	rec3 := httptest.NewRecorder()
	req3 := httptest.NewRequest("GET", "http://example.com/?_sp=stale", nil)
	req3 = req3.WithContext(context.WithValue(req3.Context(), types.ContextKeyIp, "8.8.8.8"))
	dispatchHostRequest(rec3, req3, "example.com", hosts, outRoutes, specs, throttle.Wrap)
	if inner.count() != 3 {
		t.Fatal("home route must reach the handler")
	}
	if !throttle.called {
		t.Fatal("home route must go through the outer global throttle wrapper")
	}
	if req3.URL.RawQuery != "" {
		t.Fatalf("stale proof param must be stripped on non-search routes, got %q", req3.URL.RawQuery)
	}

	// Out route: bypasses everything.
	rec4 := httptest.NewRecorder()
	req4 := httptest.NewRequest("GET", "http://example.com/c/xyz", nil)
	req4 = req4.WithContext(context.WithValue(req4.Context(), types.ContextKeyIp, "8.8.8.8"))
	outRoutes["example.com"] = "/c/{id}"
	dispatchHostRequest(rec4, req4, "example.com", hosts, outRoutes, specs, throttle.Wrap)
	if inner.count() != 4 {
		t.Fatal("out route must reach the handler directly")
	}

	// Unknown host: 404.
	rec5 := httptest.NewRecorder()
	req5 := httptest.NewRequest("GET", "http://unknown.example.com/", nil)
	req5 = req5.WithContext(context.WithValue(req5.Context(), types.ContextKeyIp, "8.8.8.8"))
	dispatchHostRequest(rec5, req5, "unknown.example.com", hosts, outRoutes, specs, throttle.Wrap)
	if rec5.Code != http.StatusNotFound {
		t.Fatalf("unknown host must 404, got %d", rec5.Code)
	}
}

func TestDispatchSearchVariantsBypassOuterThrottle(t *testing.T) {
	initTestEnv(t)
	cfg := testSiteConfig()
	cfg.General.MultiLanguage = true
	cfg.Routes.LanguageTemplate = "/{lang}{route}"

	inner := &recHandler{}
	spec := &hostPowSpec{
		searchMatchers: buildSearchMatchers(cfg, ""),
		verifyPath:     pow.VerifyPath,
	}
	hosts := map[string]http.Handler{"example.com": inner}
	specs := map[string]*hostPowSpec{"example.com": spec}

	// Every search route variant (base, pagination, per-language) bypasses the
	// outer global throttle and reaches the site router; the PoW gate applies
	// inside the registered routes.
	for i, path := range []string{"/search/test", "/search/page-2", "/en/search/test", "/en/search/page-2"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "http://example.com"+path+"?q=1", nil)
		req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyIp, "8.8.8.8"))
		dispatchHostRequest(rec, req, "example.com", hosts, map[string]string{}, specs, nil)
		if inner.count() != i+1 {
			t.Fatalf("route %s must reach the site router handler", path)
		}
	}
}

// TestInitRouterStartupGateUsesGlobalLimiter is a regression test for the
// search PoW gate wiring: gates built during the FIRST host rebuild (before
// any hot reload) must use the real global throttle. It runs InitRouter with
// a real site, holds a throttle slot with a proof-bearing search request and
// asserts a second one is immediately rejected by the GLOBAL limiter (429 +
// Retry-After).
//
// NOTE: this test must stay LAST in the package (source order = run order).
// InitRouter leaves background goroutines (watchers, debounced rebuilds)
// reading internal.Config with no synchronization, so any later test writing
// internal.Config would be flagged by -race as a data race.
func TestInitRouterStartupGateUsesGlobalLimiter(t *testing.T) {
	oldSeBot := pow.SeBotLookup
	pow.SeBotLookup = func(string) (bool, error) { return false, nil }
	defer func() {
		// NOTE: internal.Config is intentionally NOT restored here — InitRouter
		// leaves background goroutines (sites sync, comments sync) that read it,
		// and a deferred restore would race with them. The next test re-assigns
		// a fresh config via initTestEnv.
		pow.SeBotLookup = oldSeBot
	}()

	// A real (minimal) site on disk: config + search template.
	// NOTE: the site dir is removed INSIDE this test (not via t.TempDir's
	// post-test cleanup) and we wait afterwards: InitRouter leaves file
	// watchers running, and their final rebuild reads internal.Config, which
	// the next test re-assigns. Removing the dir here lets that last rebuild
	// happen while this test still owns internal.Config.
	root, err := os.MkdirTemp("", "ttt-searchpow-router-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = os.RemoveAll(root)
		// InitRouter leaves several watcher-driven chains that read
		// internal.Config after the site dir is removed: the sites-sync
		// debounce (500ms), the debounced rebuild (250ms) and the per-site
		// config watcher (1.5s sleep before reload + rebuild). Give them all
		// time to finish while this test still owns internal.Config.
		time.Sleep(5 * time.Second)
	}()
	siteDir := filepath.Join(root, "sites", "testsite")
	if err := os.MkdirAll(filepath.Join(siteDir, "templates"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "config.toml"), []byte("hostname = \"test.example.com\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "templates", "search.twig"), []byte("search results"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Let the site "stabilize" (mod times older than the 3s hot-add lag): the
	// initial sites-sync then hot-adds it instead of scheduling a 4s retry,
	// which would otherwise fire a rebuild long after this test exits.
	time.Sleep(3100 * time.Millisecond)

	// The API endpoint for the search data fetch: the FIRST /v1/content call
	// (request A's) blocks until released so the request stays inside the
	// global throttle deterministically; any later calls answer immediately.
	blockContent := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(blockContent) }) }
	var contentCalls atomic.Int32
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/content" {
			if contentCalls.Add(1) == 1 {
				select {
				case <-blockContent:
				case <-time.After(20 * time.Second):
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success": true, "value": {"items": [], "total": 0, "from": 0, "to": 0, "page": 1, "pages": 0}}`))
	}))
	// LIFO defer order matters: release must run before apiServer.Close
	// (Close waits for the blocked request A), and both before the teardown
	// below so the watcher-triggered rebuilds happen inside its sleep.
	defer apiServer.Close()
	defer release()

	internal.Config = &internal.ConfigT{}
	internal.Config.General.MaxInflightRequests = 1
	internal.Config.General.MaxInflightBacklog = 0
	internal.Config.General.ThrottleLowPriorityBacklog = 0
	internal.Config.General.MaxInflightBacklogTimeout = types.Duration(time.Second)
	internal.Config.General.ThrottleLowPriorityTimeout = types.Duration(time.Second)
	internal.Config.General.FrequentUserThreshold = 100000
	internal.Config.General.FrequentUserWindow = types.Duration(time.Hour)
	internal.Config.General.SearchPowMode = pow.ModeEnforce
	internal.Config.General.SearchPowDifficulty = 8
	internal.Config.General.SearchPowSecret = "test-secret"
	internal.Config.General.SearchPowChallengeInflight = 10
	internal.Config.General.SearchPowVerifyInflight = 5
	internal.Config.General.SearchPowSearchInflight = 2
	internal.Config.General.SearchPowChallengeTTL = types.Duration(2 * time.Minute)
	internal.Config.General.SearchPowProofTTL = types.Duration(5 * time.Minute)
	internal.Config.General.ApiUrl = apiServer.URL + "/"
	internal.Config.General.ApiTimeout = types.Duration(10 * time.Second)
	internal.Config.Frontend.SitesPath = filepath.Join(root, "sites")

	// Same as normal server startup (server_unix.go calls helpers.InitMinifier
	// before InitRouter): the site templates minify HTML on render.
	helpers.InitMinifier()
	handler := InitRouter()

	// Valid proofs for two distinct URLs (proofs bind to the exact query).
	cfg := pow.Resolve(nil)
	proofFor := func(query string) string {
		p, err := pow.SolveAndProveForTest(cfg, "testsite", "/search/test", query, "sess", time.Now())
		if err != nil {
			t.Fatalf("proof generation failed: %v", err)
		}
		return p
	}
	botUA := "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"
	newSearchReq := func(url string) *http.Request {
		req := httptest.NewRequest("GET", url, nil)
		req.Header.Set("User-Agent", botUA)
		req.AddCookie(&http.Cookie{Name: pow.SessionCookieName, Value: "sess"})
		return req
	}

	// Request A: valid proof, bot UA + nocache (the search handler then calls
	// the API directly and blocks on our server, holding the throttle slot).
	proofA := proofFor("q=1&nocache=1")
	doneA := make(chan struct{})
	var recA *httptest.ResponseRecorder
	go func() {
		defer close(doneA)
		recA = httptest.NewRecorder()
		handler.ServeHTTP(recA, newSearchReq("http://testsite/search/test?q=1&nocache=1&_sp="+proofA))
	}()

	// The request must pass the gate and hold the ONE global throttle slot.
	deadline := time.Now().Add(5 * time.Second)
	for middlewares.ThrottleStatsSnapshot().Active != 1 {
		if time.Now().After(deadline) {
			t.Fatal("request A never entered the global throttle")
		}
		time.Sleep(time.Millisecond)
	}

	// Request B: also valid proof — must be throttled by the global limiter
	// (backlog 0) while A is in flight. With the old nil-throttle gate B would
	// have been served instead of rejected.
	proofB := proofFor("q=2")
	recB := httptest.NewRecorder()
	handler.ServeHTTP(recB, newSearchReq("http://testsite/search/test?q=2&_sp="+proofB))
	if recB.Code != http.StatusTooManyRequests {
		t.Fatalf("second search request must be throttled by the global limiter, got %d body=%q", recB.Code, recB.Body.String())
	}
	if ra := recB.Header().Get("Retry-After"); ra == "" {
		t.Fatal("throttle 429 must carry Retry-After")
	}

	// Release the API: request A completes and the slot frees.
	release()
	select {
	case <-doneA:
	case <-time.After(15 * time.Second):
		t.Fatal("request A did not complete after the API was released")
	}
	if recA.Code != http.StatusOK {
		t.Fatalf("request A must complete successfully, got %d", recA.Code)
	}
	waitForWith(t, 5*time.Second, func() bool { return middlewares.ThrottleStatsSnapshot().Active == 0 })
}
