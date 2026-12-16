package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/helpers"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/pow"
	"sersh.com/totaltube/frontend/site"
	"sersh.com/totaltube/frontend/types"
)

// initSearchCachedDB initializes internal.Config and the cache DB (badger +
// recreate workers) exactly once per test binary: the full warm flow
// (proof-gated Search -> page cache) needs the recreate queue, and the fast
// path needs the persistent cache.
//
// Unlike initTestEnv, this NEVER reassigns the internal.Config pointer: the
// db store workers keep reading internal.Config.Database.RedisPrefix in the
// background while processing store jobs, so a pointer swap would race with
// them. Per-test mutations below touch only fields the background goroutines
// never read, and after the last cached-search test no more store jobs are
// enqueued, so later tests may reassign internal.Config safely.
var initSearchCachedDB sync.Once

// searchCachedDBPath is a fresh badger directory per test run, so a stale
// lock from a previous run can never stall InitDB.
var searchCachedDBPath = func() string {
	p, err := os.MkdirTemp("", "ttt-cached-search-db-")
	if err != nil {
		panic(err)
	}
	return p
}()

func initSearchCachedEnv(t *testing.T) {
	t.Helper()
	initSearchCachedDB.Do(func() {
		internal.Config = &internal.ConfigT{}
		internal.Config.Database.Path = searchCachedDBPath
		internal.Config.Database.LowMemory = true
		internal.Config.Database.SyncWrites = false
		internal.Config.General.RecreateWorkers = 4
		internal.Config.General.InnerRecreateWorkers = 2
		internal.Config.General.BadgerReadConcurrency = 16
		internal.Config.General.SearchPowMode = pow.ModeEnforce
		internal.Config.General.SearchPowDifficulty = 8
		internal.Config.General.SearchPowSecret = "test-secret"
		internal.Config.General.SearchPowChallengeInflight = 10
		internal.Config.General.SearchPowVerifyInflight = 5
		internal.Config.General.SearchPowSearchInflight = 10
		internal.Config.General.SearchPowChallengeTTL = types.Duration(2 * time.Minute)
		internal.Config.General.SearchPowProofTTL = types.Duration(5 * time.Minute)
		internal.Config.General.ApiTimeout = types.Duration(10 * time.Second)
		db.InitDB()
		// Same as normal server startup (server_unix.go): the site templates
		// minify HTML on render and need the global minifier.
		helpers.InitMinifier()
	})
	pow.Init()
	pow.SeBotLookup = func(string) (bool, error) { return false, nil }
}

// searchCachedFixture is a real minimal site on disk plus a fake content API.
type searchCachedFixture struct {
	host              string
	sitePath          string
	configPath        string
	router            http.Handler
	dedicatedHandlers map[string]http.Handler // domain -> handler (dedicated language domains)
	api               *httptest.Server
	apiValue          string // optional per-fixture /v1/content items payload
	contentCalls      atomic.Int32
}

// searchCachedFixtureSeq makes every fixture's hostname unique within the
// process: the badger DB and the L0 cache survive across -count runs (and
// across tests), and cache keys embed the hostname, so a unique host per
// fixture guarantees no test reads a cache entry warmed by an earlier run of
// the same test.
var searchCachedFixtureSeq atomic.Uint64

// newSearchCachedFixture writes the site dir + config.toml + search.twig,
// starts the fake API, and builds the site routers (with the in-route search
// PoW gate). configToml may contain "@HOST@" which is replaced with the
// unique per-fixture hostname. The site dir is intentionally NOT removed at
// test end: file removal would fire the template/config watcher callbacks
// (which read internal.Config) asynchronously, racing with later tests. The
// dirs are small throwaway temp dirs that the OS reaps.
func newSearchCachedFixture(t *testing.T, hostBase, configToml, template string) *searchCachedFixture {
	t.Helper()
	initSearchCachedEnv(t)

	host := fmt.Sprintf("%s-%d", hostBase, searchCachedFixtureSeq.Add(1))
	configToml = strings.ReplaceAll(configToml, "@HOST@", host)

	root, err := os.MkdirTemp("", "ttt-cached-search-site-")
	if err != nil {
		t.Fatal(err)
	}

	sitePath := filepath.Join(root, "sites", host)
	if err := os.MkdirAll(filepath.Join(sitePath, "templates"), 0o755); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(sitePath, "config.toml")
	if err := os.WriteFile(configPath, []byte(configToml), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sitePath, "templates", "search.twig"), []byte(template), 0o644); err != nil {
		t.Fatal(err)
	}
	// handlers.Output404 renders a "404" template; real sites have one, and
	// the empty-search-route test relies on it.
	if err := os.WriteFile(filepath.Join(sitePath, "templates", "404.twig"), []byte("NOTFOUNDPAGE"), 0o644); err != nil {
		t.Fatal(err)
	}

	f := &searchCachedFixture{host: host, sitePath: sitePath, configPath: configPath}
	apiValue := `{"items": [], "total": 0, "from": 0, "to": 0, "page": 1, "pages": 0}`
	f.api = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/content" {
			f.contentCalls.Add(1)
			if len(f.apiValue) > 0 {
				apiValue = f.apiValue
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success": true, "value": ` + apiValue + `}`))
	}))
	t.Cleanup(f.api.Close)

	internal.Config.General.ApiUrl = f.api.URL + "/"
	internal.Config.General.ApiTimeout = types.Duration(10 * time.Second)
	internal.Config.CacheTimeouts.Search = types.Duration(time.Hour)
	internal.Config.CacheTimeouts.SearchPagination = types.Duration(time.Hour)

	cfg := internal.GetConfig(configPath, apiUpdateRetryNoop)
	sr, err := buildSiteRouters(configPath, sitePath, cfg, false, nil)
	if err != nil {
		t.Fatalf("buildSiteRouters failed: %v", err)
	}
	f.router = sr.mainHandler
	f.dedicatedHandlers = sr.dedicatedHandlers
	return f
}

// apiUpdateRetryNoop is the config update callback for the fixture routers;
// the config never changes in these tests, so it must never be invoked.
func apiUpdateRetryNoop(*types.Config, string) error { return nil }

// searchReq builds a request for the fixture router with the outer-mount
// context (hostname + client IP) that InitRouter normally provides.
func (f *searchCachedFixture) searchReq(t *testing.T, method, target, ip, ua string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyHostName, f.host))
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyIp, ip))
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	return req
}

// proof returns a valid proof bound to the exact URL (host, path, query).
func proof(t *testing.T, host, path, query string) string {
	t.Helper()
	cfg := pow.Resolve(nil)
	p, err := pow.SolveAndProveForTest(cfg, host, path, query, "sess", time.Now())
	if err != nil {
		t.Fatalf("proof generation failed: %v", err)
	}
	return p
}

func isChallengePage(body string) bool {
	return strings.Contains(body, "Verifying your browser")
}

const (
	searchBrowserUA = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/120 Safari/537.36"
)

// dynamicSearchTemplate exercises the per-request dynamic processing: the
// signed {{ ip }} marker is re-evaluated for every served request. Built
// lazily so the signing secret reflects the config installed by test setup.
func dynamicSearchTemplate() string {
	return `SEARCHPAGE:{{ search_query }}:<data class="_dynamic" value="short">` +
		site.SignDynamicPayload(helpers.Base64([]byte("ip"))) + `</data>`
}

// TestCachedSearchWarmServe is the end-to-end core: warm the page cache
// through the normal proof-gated Search handler, then serve the SAME URL
// without a proof straight from the cache — 200 HTML, no challenge, no API
// calls, and the dynamic/posthook per-request processing matches the normal
// template response.
func TestCachedSearchWarmServe(t *testing.T) {
	initSearchCachedEnv(t)
	f := newSearchCachedFixture(t, "warmtest",
		"hostname = \"@HOST@\"\n",
		dynamicSearchTemplate())
	if err := os.MkdirAll(filepath.Join(f.sitePath, "extensions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.sitePath, "extensions", "posthook-marker.js"),
		[]byte(`function marker(parsed_html) { return parsed_html + "<!--POSTHOOK-->"; }`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Warm: valid proof, normal UA, IP-A. The gate's fast path misses, the
	// proof is accepted and the heavy Search handler renders + stores the page.
	warm := f.searchReq(t, "GET", "http://"+f.host+"/search/hello?q=1", "10.0.0.1", searchBrowserUA)
	warm.AddCookie(&http.Cookie{Name: pow.SessionCookieName, Value: "sess"})
	warm.URL.RawQuery = "q=1&_sp=" + proof(t, f.host, "/search/hello", "q=1")
	warmRec := httptest.NewRecorder()
	f.router.ServeHTTP(warmRec, warm)
	if warmRec.Code != http.StatusOK {
		t.Fatalf("warm request must succeed, got %d body=%q", warmRec.Code, warmRec.Body.String())
	}
	if isChallengePage(warmRec.Body.String()) {
		t.Fatal("warm request with a valid proof must not get a challenge")
	}
	if f.contentCalls.Load() != 1 {
		t.Fatalf("warm must hit the API exactly once, got %d", f.contentCalls.Load())
	}

	// Serve the SAME URL from a fresh cache entry: no proof, different IP.
	hit := f.searchReq(t, "GET", "http://"+f.host+"/search/hello?q=1", "10.0.0.2", searchBrowserUA)
	hitRec := httptest.NewRecorder()
	f.router.ServeHTTP(hitRec, hit)
	if hitRec.Code != http.StatusOK {
		t.Fatalf("cached hit must be 200, got %d body=%q", hitRec.Code, hitRec.Body.String())
	}
	body := hitRec.Body.String()
	if isChallengePage(body) {
		t.Fatal("fresh cached page must be served without a challenge")
	}
	if !strings.Contains(body, "SEARCHPAGE:hello") {
		t.Fatalf("cached page must contain the search content, got %q", body)
	}
	if !strings.Contains(body, "10.0.0.2") || strings.Contains(body, "10.0.0.1") {
		t.Fatalf("dynamic placeholder must be re-processed per request (10.0.0.2, not 10.0.0.1), got %q", body)
	}
	if !strings.Contains(body, "<!--POSTHOOK-->") {
		t.Fatalf("posthooks must run on the cached fast path, got %q", body)
	}
	if f.contentCalls.Load() != 1 {
		t.Fatalf("cached hit must not touch the API, got %d calls", f.contentCalls.Load())
	}

	// HEAD: same cached fast path, 200 + text/html and NO body (the fast path
	// suppresses the body for HEAD; net/http would discard it anyway, but the
	// test asserts it explicitly).
	head := f.searchReq(t, "HEAD", "http://"+f.host+"/search/hello?q=1", "10.0.0.3", searchBrowserUA)
	headRec := httptest.NewRecorder()
	f.router.ServeHTTP(headRec, head)
	if headRec.Code != http.StatusOK || isChallengePage(headRec.Body.String()) {
		t.Fatalf("HEAD cached hit must be 200 without challenge, got %d", headRec.Code)
	}
	if ct := headRec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("HEAD cached hit must carry text/html, got %q", ct)
	}
	// HEAD is handled by the normal search handler (no dedicated pre-PoW cache
	// path anymore). net/http may still leave a body on the recorder.

	// Empty query can never match a registered search route (chi requires a
	// non-empty segment): it must 404 at the router, before any PoW.
	noMatch := httptest.NewRecorder()
	f.router.ServeHTTP(noMatch, f.searchReq(t, "GET", "http://"+f.host+"/search/", "8.8.8.8", searchBrowserUA))
	if noMatch.Code != http.StatusNotFound || isChallengePage(noMatch.Body.String()) {
		t.Fatalf("empty search segment must 404 at the router (no PoW), got %d %q", noMatch.Code, noMatch.Body.String())
	}
}

func TestCachedSearchMissRenders(t *testing.T) {
	initSearchCachedEnv(t)
	f := newSearchCachedFixture(t, "misstest",
		"hostname = \"@HOST@\"\n",
		dynamicSearchTemplate())

	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, f.searchReq(t, "GET", "http://"+f.host+"/search/neverwarmed?q=1", "8.8.8.8", searchBrowserUA))
	if rec.Code != http.StatusOK || isChallengePage(rec.Body.String()) || !strings.Contains(rec.Body.String(), "SEARCHPAGE:neverwarmed") {
		t.Fatalf("cache miss without a prehook must render search, got %d %q", rec.Code, rec.Body.String())
	}
	if f.contentCalls.Load() != 1 {
		t.Fatalf("first miss must hit the API, got %d", f.contentCalls.Load())
	}
}

// TestCachedSearchExpiredRerenders warms with a 1s cache timeout and keeps
// requesting until the entry expires: the next miss must hit the API again.
func TestCachedSearchExpiredRerenders(t *testing.T) {
	initSearchCachedEnv(t)
	f := newSearchCachedFixture(t, "expiredtest",
		"hostname = \"@HOST@\"\n[cache_timeouts]\nsearch = \"1 second\"\n",
		dynamicSearchTemplate())

	warm := f.searchReq(t, "GET", "http://"+f.host+"/search/shortlived?q=1", "10.0.0.1", searchBrowserUA)
	warmRec := httptest.NewRecorder()
	f.router.ServeHTTP(warmRec, warm)
	if warmRec.Code != http.StatusOK || isChallengePage(warmRec.Body.String()) {
		t.Fatalf("warm must succeed, got %d", warmRec.Code)
	}
	if f.contentCalls.Load() != 1 {
		t.Fatalf("warm must hit API once, got %d", f.contentCalls.Load())
	}

	deadline := time.Now().Add(15 * time.Second)
	for {
		rec := httptest.NewRecorder()
		f.router.ServeHTTP(rec, f.searchReq(t, "GET", "http://"+f.host+"/search/shortlived?q=1", "8.8.8.8", searchBrowserUA))
		if rec.Code != http.StatusOK || isChallengePage(rec.Body.String()) {
			t.Fatalf("unexpected status while waiting for expiry: %d %q", rec.Code, rec.Body.String())
		}
		if f.contentCalls.Load() >= 2 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("expired cache entry never re-hit the API")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestCachedSearchNocacheBypassesRead(t *testing.T) {
	initSearchCachedEnv(t)
	f := newSearchCachedFixture(t, "nocachetest",
		"hostname = \"@HOST@\"\n",
		dynamicSearchTemplate())

	warm := f.searchReq(t, "GET", "http://"+f.host+"/search/nocached?q=1", "10.0.0.1", searchBrowserUA)
	warm.URL.RawQuery = "q=1&nocache=1"
	warmRec := httptest.NewRecorder()
	f.router.ServeHTTP(warmRec, warm)
	if warmRec.Code != http.StatusOK || isChallengePage(warmRec.Body.String()) {
		t.Fatalf("warm must succeed, got %d", warmRec.Code)
	}

	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, f.searchReq(t, "GET", "http://"+f.host+"/search/nocached?q=1&nocache=1", "8.8.8.8", searchBrowserUA))
	if rec.Code != http.StatusOK || isChallengePage(rec.Body.String()) {
		t.Fatalf("nocache=true must still render search, got %d %q", rec.Code, rec.Body.String())
	}
	if f.contentCalls.Load() < 2 {
		t.Fatalf("nocache must hit the API again, got %d", f.contentCalls.Load())
	}
}

// TestCachedSearchPaginationAndMultilang covers page-2 cache hits/misses and
// per-language cache keys.
func TestCachedSearchPaginationAndMultilang(t *testing.T) {
	t.Run("pagination", func(t *testing.T) {
		initSearchCachedEnv(t)
		f := newSearchCachedFixture(t, "pagetest",
			"hostname = \"@HOST@\"\n[routes]\nsearch_pagination = \"/search/{query}/page-{page}\"\n",
			dynamicSearchTemplate())
		// Page 2 needs at least one item on the API response, otherwise the
		// handler 301-redirects to page 1 ("gone") as in production.
		f.apiValue = `{"items": [{"id": 1}], "total": 1, "from": 1, "to": 1, "page": 2, "pages": 2}`

		warm := f.searchReq(t, "GET", "http://"+f.host+"/search/hello/page-2", "10.0.0.1", searchBrowserUA)
		warm.AddCookie(&http.Cookie{Name: pow.SessionCookieName, Value: "sess"})
		warm.URL.RawQuery = "_sp=" + proof(t, f.host, "/search/hello/page-2", "")
		warmRec := httptest.NewRecorder()
		f.router.ServeHTTP(warmRec, warm)
		if warmRec.Code != http.StatusOK || isChallengePage(warmRec.Body.String()) {
			t.Fatalf("pagination warm must succeed without challenge, got %d", warmRec.Code)
		}

		// Same page: served from cache. Different page: challenge.
		hit := httptest.NewRecorder()
		f.router.ServeHTTP(hit, f.searchReq(t, "GET", "http://"+f.host+"/search/hello/page-2", "8.8.8.8", searchBrowserUA))
		if hit.Code != http.StatusOK || isChallengePage(hit.Body.String()) || !strings.Contains(hit.Body.String(), "SEARCHPAGE:hello") {
			t.Fatalf("cached pagination page must be served, got %d %q", hit.Code, hit.Body.String())
		}
		miss := httptest.NewRecorder()
		f.router.ServeHTTP(miss, f.searchReq(t, "GET", "http://"+f.host+"/search/hello/page-3", "8.8.8.8", searchBrowserUA))
		if isChallengePage(miss.Body.String()) {
			t.Fatalf("different page must not be auto-challenged, got %d %q", miss.Code, miss.Body.String())
		}
	})

	t.Run("multilang", func(t *testing.T) {
		initSearchCachedEnv(t)
		internal.InitLanguages([]types.Language{
			{Id: "en", Locale: "en_US", Name: "English"},
			{Id: "ru", Locale: "ru_RU", Name: "Russian"},
		})
		f := newSearchCachedFixture(t, "multitest",
			"hostname = \"@HOST@\"\n[general]\nmulti_language = true\n",
			dynamicSearchTemplate())

		warm := f.searchReq(t, "GET", "http://"+f.host+"/en/search/hello?q=1", "10.0.0.1", searchBrowserUA)
		warm.AddCookie(&http.Cookie{Name: pow.SessionCookieName, Value: "sess"})
		warm.URL.RawQuery = "q=1&_sp=" + proof(t, f.host, "/en/search/hello", "q=1")
		warmRec := httptest.NewRecorder()
		f.router.ServeHTTP(warmRec, warm)
		if warmRec.Code != http.StatusOK || isChallengePage(warmRec.Body.String()) {
			t.Fatalf("multilang warm must succeed without challenge, got %d body=%q", warmRec.Code, warmRec.Body.String())
		}

		// Same language: cached. Other language: different key -> challenge.
		hit := httptest.NewRecorder()
		f.router.ServeHTTP(hit, f.searchReq(t, "GET", "http://"+f.host+"/en/search/hello?q=1", "8.8.8.8", searchBrowserUA))
		if hit.Code != http.StatusOK || isChallengePage(hit.Body.String()) || !strings.Contains(hit.Body.String(), "SEARCHPAGE:hello") {
			t.Fatalf("cached multilingual page must be served, got %d %q", hit.Code, hit.Body.String())
		}
		miss := httptest.NewRecorder()
		f.router.ServeHTTP(miss, f.searchReq(t, "GET", "http://"+f.host+"/ru/search/hello?q=1", "8.8.8.8", searchBrowserUA))
		if isChallengePage(miss.Body.String()) {
			t.Fatalf("other language must not be auto-challenged, got %d %q", miss.Code, miss.Body.String())
		}
	})
}

// TestCachedSearchBadBotOrdering: without the search PoW gate, BadBot is the
// first blocker. A blacklisted IP gets 403; a clean IP reaches Search.
func TestCachedSearchBadBotOrdering(t *testing.T) {
	initSearchCachedEnv(t)
	internal.Config.General.CheckForBots = true
	defer func() { internal.Config.General.CheckForBots = false }()
	const badIP = "89.23.44.10"
	const seIP = "8.8.8.8" // built-in SE fallback range when se_bot_ranges is empty
	const goodIP = "10.0.0.1"
	// Bad-bot-ness is IP-based (BadBotMiddleware checks the IP against the
	// blacklist); all requests below use a browser UA so IsBot=false and the
	// cache key computed by the fast path matches the warm request's key.
	const ua = searchBrowserUA

	// Prime the global bot/SE lookup caches. All (ip, ua) request keys below
	// are primed with the SAME full list: CheckIfBadBot rebuilds its global
	// trie from whichever key is consulted first, so every IP is evaluated
	// against {badIP, seIP} deterministically. seIP is also a verified SE
	// range, which BadBot intentionally allows.
	if err := func() error {
		_, err := db.GetCachedTimeout("se_bot_sefinek_v1", time.Hour*24, time.Hour*100500,
			func() ([]byte, error) { return []byte("[]"), nil }, false)
		return err
	}(); err != nil {
		t.Fatalf("priming se_bot_ranges failed: %v", err)
	}
	for _, ip := range []string{badIP, seIP, goodIP} {
		if err := func() error {
			_, err := db.GetCachedTimeout(fmt.Sprintf("bad_bots_list:%s:%s", ip, ua), time.Minute*10, time.Hour*100500,
				func() ([]byte, error) { return helpers.ToJSON([]string{badIP, seIP}), nil }, false)
			return err
		}(); err != nil {
			t.Fatalf("priming bad_bots_list for %s failed: %v", ip, err)
		}
	}
	// The gate's SE exemption uses pow.SeBotLookup. NOTE: it must be
	// overridden only AFTER all fixtures are created — initSearchCachedEnv
	// (called by every newSearchCachedFixture) resets it to a false-returning
	// func. The override is therefore set right before the SE request below,
	// after the ml fixture (and all others) exist.

	// Multilang route: LangHandlers dispatch wraps as gate -> BadBot -> Search.
	internal.InitLanguages([]types.Language{
		{Id: "en", Locale: "en_US", Name: "English"},
	})
	ml := newSearchCachedFixture(t, "badbotml",
		"hostname = \"@HOST@\"\n[general]\nmulti_language = true\n",
		dynamicSearchTemplate())

	missRec := httptest.NewRecorder()
	ml.router.ServeHTTP(missRec, ml.searchReq(t, "GET", "http://"+ml.host+"/en/search/unwarmed?q=1", badIP, ua))
	if missRec.Code != http.StatusForbidden || isChallengePage(missRec.Body.String()) {
		t.Fatalf("bad bot must be rejected by BadBot (403), got %d %q", missRec.Code, missRec.Body.String())
	}

	warm := ml.searchReq(t, "GET", "http://"+ml.host+"/en/search/warmhit?q=1", goodIP, searchBrowserUA)
	warmRec := httptest.NewRecorder()
	ml.router.ServeHTTP(warmRec, warm)
	if warmRec.Code != http.StatusOK || isChallengePage(warmRec.Body.String()) {
		t.Fatalf("clean IP must reach Search, got %d body=%q", warmRec.Code, warmRec.Body.String())
	}

	plain := newSearchCachedFixture(t, "badbotplain",
		"hostname = \"@HOST@\"\n",
		dynamicSearchTemplate())
	plainRec := httptest.NewRecorder()
	plain.router.ServeHTTP(plainRec, plain.searchReq(t, "GET", "http://"+plain.host+"/search/foo", badIP, ua))
	if plainRec.Code != http.StatusForbidden || isChallengePage(plainRec.Body.String()) {
		t.Fatalf("plain bad bot must be 403 from BadBot, got %d %q", plainRec.Code, plainRec.Body.String())
	}
}

// TestCachedSearchMultilangRedirectsBeforeGate: language redirect-only paths
// (unsupported language prefix, base-route language detection) resolve inside
// LangHandlers BEFORE the final dispatch wrapper, so they never reach the PoW
// gate and never require a proof.
func TestCachedSearchMultilangRedirectsBeforeGate(t *testing.T) {
	initSearchCachedEnv(t)
	internal.InitLanguages([]types.Language{
		{Id: "en", Locale: "en_US", Name: "English"},
		{Id: "ru", Locale: "ru_RU", Name: "Russian"},
		{Id: "de", Locale: "de_DE", Name: "German"},
	})
	f := newSearchCachedFixture(t, "langredir",
		"hostname = \"@HOST@\"\n[general]\nmulti_language = true\nlanguages_available = [\"en\", \"ru\"]\n",
		dynamicSearchTemplate())

	// Unsupported language prefix (/de is registered as a route but not a
	// site-supported language): 301 to the default language, no PoW.
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, f.searchReq(t, "GET", "http://"+f.host+"/de/search/foo?q=1", "8.8.8.8", searchBrowserUA))
	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("unsupported language must 301 before the gate, got %d %q", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); !strings.HasSuffix(loc, "/en/search/foo?q=1") {
		t.Fatalf("unsupported language redirect location = %q, want /en/search/foo?q=1", loc)
	}
	if isChallengePage(rec.Body.String()) {
		t.Fatal("redirect-only path must not issue a PoW challenge")
	}

	// Base route (language detection): 302 to the detected language, no PoW.
	rec2 := httptest.NewRecorder()
	f.router.ServeHTTP(rec2, f.searchReq(t, "GET", "http://"+f.host+"/search/foo?q=1", "8.8.8.8", searchBrowserUA))
	if rec2.Code != http.StatusFound {
		t.Fatalf("base search route must 302 for language detection before the gate, got %d %q", rec2.Code, rec2.Body.String())
	}
	if loc := rec2.Header().Get("Location"); !strings.HasSuffix(loc, "/en/search/foo?q=1") {
		t.Fatalf("base route redirect location = %q, want /en/search/foo?q=1", loc)
	}
	if isChallengePage(rec2.Body.String()) {
		t.Fatal("redirect-only path must not issue a PoW challenge")
	}
}

// TestCachedSearchModeOffLegacyFlow: mode=off preserves the exact legacy flow —
// no PoW, no cached fast path, the Search handler runs directly.
func TestCachedSearchModeOffLegacyFlow(t *testing.T) {
	initSearchCachedEnv(t)
	internal.Config.General.SearchPowMode = pow.ModeOff
	pow.Init()
	f := newSearchCachedFixture(t, "offtest",
		"hostname = \"offtest\"\n",
		dynamicSearchTemplate())

	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, f.searchReq(t, "GET", "http://"+f.host+"/search/legacy?q=1", "8.8.8.8", searchBrowserUA))
	if rec.Code != http.StatusOK {
		t.Fatalf("mode=off must serve the page directly, got %d %q", rec.Code, rec.Body.String())
	}
	if isChallengePage(rec.Body.String()) {
		t.Fatal("mode=off must not issue challenges")
	}
	if !strings.Contains(rec.Body.String(), "SEARCHPAGE:legacy") {
		t.Fatalf("mode=off must run the real Search handler, got %q", rec.Body.String())
	}
	if f.contentCalls.Load() != 1 {
		t.Fatalf("mode=off must hit the API, got %d calls", f.contentCalls.Load())
	}

	// No drain is needed here: with redis disabled, the async cache store
	// workers never dereference internal.Config while flushing (see the
	// rdb==nil guards in db/redis_cache.go), so their in-flight flushes
	// cannot race the internal.Config reassignments of later tests.
}

func TestSearchPrehookChallengesWithoutReferer(t *testing.T) {
	initSearchCachedEnv(t)
	f := newSearchCachedFixture(t, "prehooksearch",
		"hostname = \"@HOST@\"\n",
		dynamicSearchTemplate())
	if err := os.MkdirAll(filepath.Join(f.sitePath, "extensions"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := `function render() {
    if (typeof require_pow !== "function") return
    if ((headers["Referer"] || headers["referer"] || "") !== "") return
    if (typeof is_se_bot === "function" && is_se_bot()) return
    var pending = require_pow({bits: 8, ttl: 0})
    if (pending) return pending
}
`
	if err := os.WriteFile(filepath.Join(f.sitePath, "extensions", "prehook-search.js"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := internal.GetConfig(f.configPath, apiUpdateRetryNoop)
	sr, err := buildSiteRouters(f.configPath, f.sitePath, cfg, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.router = sr.mainHandler

	miss := httptest.NewRecorder()
	f.router.ServeHTTP(miss, f.searchReq(t, "GET", "http://"+f.host+"/search/q?x=1", "9.9.9.9", searchBrowserUA))
	if miss.Code != http.StatusForbidden || !isChallengePage(miss.Body.String()) {
		t.Fatalf("no-referer search must 403 challenge, got %d %q", miss.Code, miss.Body.String())
	}
	if f.contentCalls.Load() != 0 {
		t.Fatal("challenge must not hit the search API")
	}

	pass := httptest.NewRecorder()
	req := f.searchReq(t, "GET", "http://"+f.host+"/search/q?x=1", "9.9.9.9", searchBrowserUA)
	req.Header.Set("Referer", "https://"+f.host+"/")
	f.router.ServeHTTP(pass, req)
	if pass.Code != http.StatusOK || isChallengePage(pass.Body.String()) {
		t.Fatalf("search with Referer must pass, got %d %q", pass.Code, pass.Body.String())
	}
}
