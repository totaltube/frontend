package handlers

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/helpers"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/pow"
	"sersh.com/totaltube/frontend/site"
	"sersh.com/totaltube/frontend/types"
)

// setPeekerEnv installs a minimal internal config for the cached-search fast
// path tests (the badger DB itself is initialized by TestMain) and restores
// the previous config on cleanup.
func setPeekerEnv(t *testing.T) {
	t.Helper()
	previousConfig := internal.Config
	internal.Config = &internal.ConfigT{
		General: internal.General{
			ApiSecret:             "test-secret",
			RecreateWorkers:       1,
			InnerRecreateWorkers:  1,
			BadgerReadConcurrency: 4,
		},
		Database: internal.Database{
			Engine:     "badger",
			SyncWrites: false,
			LowMemory:  true,
		},
		CacheTimeouts: internal.CacheTimeouts{},
		Translations:  make(map[string]map[string]string),
	}
	t.Cleanup(func() { internal.Config = previousConfig })
}

// makeSiteDir creates a site directory with a posthook that appends a marker —
// proving posthooks run on the cached fast path.
func makeSiteDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "extensions"), 0o755); err != nil {
		t.Fatal(err)
	}
	source := `function marker(parsed_html) { return parsed_html + "<!--POSTHOOK-->"; }`
	if err := os.WriteFile(filepath.Join(dir, "extensions", "posthook-marker.js"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// drainCacheStore waits until the async cache store pipeline has flushed
// everything enqueued so far. Two rounds: the store workers flush on their
// own 1s tickers, and the second round (after a full tick) covers the other
// worker's flush tail. Used before db.BeforeClose() so no batch is written
// to a closed badger. A drain entry is expired only after its L0 entry was
// deleted by a finished batch flush (badger written), so the poll observes
// the flush COMPLETION, not a wall-clock guess.
func drainCacheStore() error {
	for round := 0; round < 2; round++ {
		if round == 1 {
			time.Sleep(1100 * time.Millisecond)
		}
		if _, err := db.GetCachedTimeout("searchpow:drain", time.Second, time.Hour,
			func() ([]byte, error) { return []byte("1"), nil }, false); err != nil {
			return fmt.Errorf("cache drain warm failed: %w", err)
		}
		deadline := time.Now().Add(30 * time.Second)
		for {
			_, _, expired, _ := db.GetCachedOnly("searchpow:drain")
			if expired {
				break
			}
			if time.Now().After(deadline) {
				return errors.New("cache store pipeline did not drain in time")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	return nil
}

// peekerHostSeq makes every peeker test's hostname unique within the
// process: the badger DB and the L0 cache survive across -count runs, and
// the page-cache key embeds the hostname, so a unique host per test call
// guarantees no test reads an entry warmed by an earlier run of itself.
var peekerHostSeq atomic.Uint64

func peekerHost(base string) string {
	return fmt.Sprintf("%s-%d", base, peekerHostSeq.Add(1))
}

// peekerRequest builds a search request with chi route params injected the way
// the registered Search/SearchPagination routes provide them, plus the site
// router context (config/path/hostname/lang/ip).
func peekerRequest(t *testing.T, config *types.Config, sitePath, target, lang, ip, ua string, params map[string]string) *http.Request {
	t.Helper()
	req := httptest.NewRequest("GET", target, nil)
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyConfig, config))
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyPath, sitePath))
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyHostName, hostOf(target)))
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyLang, lang))
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyIp, ip))
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	rctx := chi.NewRouteContext()
	for k, v := range params {
		rctx.URLParams.Add(k, v)
	}
	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
}

// hostOf extracts the hostname from a peeker test URL ("http://host/path").
func hostOf(target string) string {
	if u, err := url.Parse(target); err == nil {
		return u.Host
	}
	return "testsite"
}

// dynamicHTML carries a signed short marker evaluating the context "ip":
// the same per-request substitution the {% dynamic ip %} tag produces.
// Built lazily (not at package init) so the signing secret reflects the
// config installed by each test's env setup.
func dynamicHTML() string {
	return `<html><body>cached page <data class="_dynamic" value="short">` +
		site.SignDynamicPayload(helpers.Base64([]byte("ip"))) + `</data></body></html>`
}

func warmSearchPage(t *testing.T, key string, timeout time.Duration, html string) {
	t.Helper()
	_, err := db.GetCachedTimeout(key, timeout, time.Hour, func() ([]byte, error) {
		return []byte(html), nil
	}, false)
	if err != nil {
		t.Fatalf("warm failed for %s: %v", key, err)
	}
}

func TestTryServeCachedSearchHit(t *testing.T) {
	setPeekerEnv(t)
	host := peekerHost("testsite")
	sitePath := makeSiteDir(t)
	config := types.NewConfig()

	// First pass: cache is empty — miss, nothing written.
	req1 := peekerRequest(t, config, sitePath, "http://"+host+"/search/hello", "en", "9.9.9.9", "", map[string]string{"query": "hello"})
	key := site.HTMLCacheKey(ParseSearchRequest(req1).CacheKey, config)
	rec1 := httptest.NewRecorder()
	if outcome := TryServeCachedSearch(rec1, req1); outcome != pow.CachedSearchMiss {
		t.Fatalf("empty cache must miss, got outcome %d", outcome)
	}
	if rec1.Body.Len() != 0 {
		t.Fatalf("miss must not write a body, got %q", rec1.Body.String())
	}

	// Warm the exact page-cache key with a dynamic placeholder.
	warmSearchPage(t, key, time.Hour, dynamicHTML())

	// Second pass: fresh cache entry — served without PoW, with the same
	// per-request dynamic processing (ip replaced) and posthooks as the normal
	// template response; no API/template recreate is involved.
	req2 := peekerRequest(t, config, sitePath, "http://"+host+"/search/hello", "en", "9.9.9.9", "", map[string]string{"query": "hello"})
	rec2 := httptest.NewRecorder()
	if outcome := TryServeCachedSearch(rec2, req2); outcome != pow.CachedSearchHit {
		t.Fatalf("fresh cache entry must hit, got outcome %d", outcome)
	}
	body := rec2.Body.String()
	if !strings.Contains(body, "cached page") {
		t.Fatalf("cached HTML must be served, got %q", body)
	}
	if !strings.Contains(body, "9.9.9.9") {
		t.Fatalf("dynamic ip must be re-processed per request, got %q", body)
	}
	if strings.Contains(body, "1.1.1.1") {
		t.Fatalf("stale inner value of the dynamic placeholder must be replaced, got %q", body)
	}
	if !strings.Contains(body, "<!--POSTHOOK-->") {
		t.Fatalf("posthooks must run on the cached fast path, got %q", body)
	}
	if ct := rec2.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("cached page must be served with text/html, got %q", ct)
	}
}

func TestTryServeCachedSearchExpired(t *testing.T) {
	setPeekerEnv(t)
	host := peekerHost("testsite")
	sitePath := makeSiteDir(t)
	config := types.NewConfig()

	req := peekerRequest(t, config, sitePath, "http://"+host+"/search/expired", "en", "9.9.9.9", "", map[string]string{"query": "expired"})
	key := site.HTMLCacheKey(ParseSearchRequest(req).CacheKey, config)
	warmSearchPage(t, key, time.Second, dynamicHTML())

	// Wait until the entry is expired in the persistent cache (L0 does not
	// know expiry; the batch flush removes it first).
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, found, expired, _ := db.GetCachedOnly(key)
		if found && expired {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("cache entry never became expired")
		}
		time.Sleep(10 * time.Millisecond)
	}

	rec := httptest.NewRecorder()
	if outcome := TryServeCachedSearch(rec, req); outcome != pow.CachedSearchMiss {
		t.Fatalf("expired cache entry must miss (fall through to PoW), got outcome %d", outcome)
	}
}

func TestTryServeCachedSearchNocache(t *testing.T) {
	setPeekerEnv(t)
	host := peekerHost("testsite")
	sitePath := makeSiteDir(t)
	config := types.NewConfig()

	req := peekerRequest(t, config, sitePath, "http://"+host+"/search/nocached?nocache=true", "en", "9.9.9.9", "", map[string]string{"query": "nocached"})
	key := site.HTMLCacheKey(ParseSearchRequest(req).CacheKey, config)
	warmSearchPage(t, key, time.Hour, dynamicHTML())

	rec := httptest.NewRecorder()
	if outcome := TryServeCachedSearch(rec, req); outcome != pow.CachedSearchMiss {
		t.Fatalf("nocache=true must disable the fast path even with a warm entry, got outcome %d", outcome)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("nocache miss must not write a body, got %q", rec.Body.String())
	}
}

func TestTryServeCachedSearchQueryEmpty(t *testing.T) {
	setPeekerEnv(t)
	host := peekerHost("testsite")
	sitePath := makeSiteDir(t)
	config := types.NewConfig()

	// No query at all: the Search handler 404s here; the fast path must defer
	// to the normal flow (miss), not serve anything.
	req := peekerRequest(t, config, sitePath, "http://"+host+"/search/", "en", "9.9.9.9", "", nil)
	rec := httptest.NewRecorder()
	if outcome := TryServeCachedSearch(rec, req); outcome != pow.CachedSearchMiss {
		t.Fatalf("empty query must miss, got outcome %d", outcome)
	}
}

// TestParseSearchRequestKeyParity locks the cache key logic shared by the
// Search handler and the pre-PoW fast path: identical logical requests must
// produce identical keys across query encodings, and every key dimension
// (filters, sort, IDs/slugs, isBot, amount, page, language, CacheKeyQueryParams)
// must be reflected.
func TestParseSearchRequestKeyParity(t *testing.T) {
	setPeekerEnv(t)
	host := peekerHost("testsite")
	sitePath := makeSiteDir(t)
	config := types.NewConfig()
	botUA := "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"

	keyOf := func(target string, params map[string]string, ua string) string {
		req := peekerRequest(t, config, sitePath, target, "en", "1.2.3.4", ua, params)
		return ParseSearchRequest(req).CacheKey
	}

	// Same logical query via path param, query param, base64 and
	// htmlentities — all must produce the same key.
	pathKey := keyOf("http://"+host+"/search/hello", map[string]string{"query": "hello"}, "")
	queryParamKey := keyOf("http://"+host+"/search?q=hello", nil, "")
	if pathKey != queryParamKey {
		t.Fatalf("path and query-param queries must share a key: %s vs %s", pathKey, queryParamKey)
	}
	b64 := base64.RawURLEncoding.EncodeToString([]byte("hello"))
	if k := keyOf("http://"+host+"/search/"+b64, map[string]string{"query_base64": b64}, ""); k != pathKey {
		t.Fatalf("query_base64 must share a key with the plain query: %s vs %s", k, pathKey)
	}
	if k := keyOf("http://"+host+"/search/a%26b", map[string]string{"query_htmlentities": "a&amp;b"}, ""); k != keyOf("http://"+host+"/search/a&b", map[string]string{"query": "a&b"}, "") {
		t.Fatal("query_htmlentities must share a key with the unescaped query")
	}

	// Sort mapping: only recognized values survive; garbage maps to "".
	if keyOf("http://"+host+"/search/x?sort=views", map[string]string{"query": "x"}, "") == keyOf("http://"+host+"/search/x?sort=garbage", map[string]string{"query": "x"}, "") {
		t.Fatal("different sort values must produce different keys")
	}
	if keyOf("http://"+host+"/search/x?sort=views", map[string]string{"query": "x"}, "") == keyOf("http://"+host+"/search/x", map[string]string{"query": "x"}, "") {
		t.Fatal("recognized sort must change the key")
	}

	// CacheKeyQueryParams: present params change the key, absent do not.
	cfgWithRef := types.NewConfig()
	cfgWithRef.General.CacheKeyQueryParams = []string{"ref"}
	keyOfRef := func(target string) string {
		req := peekerRequest(t, cfgWithRef, sitePath, target, "en", "1.2.3.4", "", map[string]string{"query": "x"})
		return ParseSearchRequest(req).CacheKey
	}
	noRef := keyOfRef("http://" + peekerHost("testsite") + "/search/x")
	refA := keyOfRef("http://" + peekerHost("testsite") + "/search/x?ref=abc")
	refB := keyOfRef("http://" + peekerHost("testsite") + "/search/x?ref=def")
	if noRef == refA || refA == refB {
		t.Fatal("CacheKeyQueryParams values must be reflected in the key")
	}

	// isBot is part of the exact key (no bypass hacks).
	if keyOf("http://"+host+"/search/hello", map[string]string{"query": "hello"}, botUA) == pathKey {
		t.Fatal("bot requests must use a different cache key")
	}

	// Pagination and language are part of the key.
	if keyOf("http://"+host+"/search/page-2", map[string]string{"query": "hello", "page": "2"}, "") == pathKey {
		t.Fatal("page must be reflected in the key")
	}
	reqRu := peekerRequest(t, config, sitePath, "http://"+host+"/search/hello", "ru", "1.2.3.4", "", map[string]string{"query": "hello"})
	if ParseSearchRequest(reqRu).CacheKey == pathKey {
		t.Fatal("language must be reflected in the key")
	}

	// nocache does not belong to the key (the fast path checks it separately).
	reqNo := peekerRequest(t, config, sitePath, "http://"+host+"/search/hello?nocache=true", "en", "1.2.3.4", "", map[string]string{"query": "hello"})
	if ParseSearchRequest(reqNo).CacheKey != pathKey {
		t.Fatal("nocache must not change the cache key")
	}

	// Amount (SearchResultsPerPage) is part of the key.
	cfgAmt := types.NewConfig()
	cfgAmt.General.SearchResultsPerPage = 40
	reqAmt := peekerRequest(t, cfgAmt, sitePath, "http://"+host+"/search/hello", "en", "1.2.3.4", "", map[string]string{"query": "hello"})
	if ParseSearchRequest(reqAmt).CacheKey == pathKey {
		t.Fatal("results-per-page amount must be reflected in the key")
	}
}

// The cached-search fast path must read the same threshold-versioned key that
// ParseTemplate writes. Legacy/unversioned HTML (or HTML warmed under another
// threshold) can embed an old footer models fetch and must not be served.
func TestTryServeCachedSearchUsesModelThresholdVersionedKey(t *testing.T) {
	setPeekerEnv(t)
	host := peekerHost("testsite")
	sitePath := makeSiteDir(t)
	config := types.NewConfig()
	minContent := 30
	config.General.ModelsMinContent = &minContent

	req := peekerRequest(t, config, sitePath, "http://"+host+"/search/thresholded", "en", "9.9.9.9", "", map[string]string{"query": "thresholded"})
	rawKey := ParseSearchRequest(req).CacheKey
	warmSearchPage(t, rawKey, time.Hour, `<html><body>stale unversioned models</body></html>`)

	rec := httptest.NewRecorder()
	if outcome := TryServeCachedSearch(rec, req); outcome != pow.CachedSearchMiss {
		t.Fatalf("unversioned HTML must not be served under a model threshold, got outcome %d body %q", outcome, rec.Body.String())
	}

	versionedKey := site.HTMLCacheKey(rawKey, config)
	warmSearchPage(t, versionedKey, time.Hour, dynamicHTML())
	rec = httptest.NewRecorder()
	if outcome := TryServeCachedSearch(rec, req); outcome != pow.CachedSearchHit {
		t.Fatalf("threshold-versioned HTML must hit, got outcome %d", outcome)
	}
	if !strings.Contains(rec.Body.String(), "cached page") {
		t.Fatalf("threshold-versioned HTML must be served, got %q", rec.Body.String())
	}
}
