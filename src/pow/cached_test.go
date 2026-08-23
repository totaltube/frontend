package pow

import (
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

// cachedSpy is a fake handler-side cache fast path. On Hit it writes a marker
// body (like the real implementation renders the cached page); it can block to
// hold a cached-search slot.
type cachedSpy struct {
	mu      sync.Mutex
	calls   int
	block   chan struct{}
	outcome CachedSearchOutcome
}

func (s *cachedSpy) fn() CachedSearchFunc {
	return func(w http.ResponseWriter, _ *http.Request) CachedSearchOutcome {
		s.mu.Lock()
		s.calls++
		s.mu.Unlock()
		if s.block != nil {
			<-s.block
		}
		if s.outcome == CachedSearchHit {
			_, _ = w.Write([]byte("CACHED"))
		}
		return s.outcome
	}
}

func (s *cachedSpy) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// gateForCached builds a gate with the cached-search fast path installed.
func gateForCached(siteCfg *types.Config, global func(http.Handler) http.Handler, cached CachedSearchFunc) *Gate {
	g := NewGate("", global, WithCachedSearch(cached))
	g.getConfig = func(string) *types.Config {
		if siteCfg != nil {
			return siteCfg
		}
		return types.NewConfig()
	}
	return g
}

func TestGateCachedHitServesWithoutHeavyOrGlobal(t *testing.T) {
	setupEnforce(t, nil)
	inner := &spyHandler{}
	throttle := &throttleSpy{}
	spy := &cachedSpy{outcome: CachedSearchHit}
	gate := gateForCached(nil, func(h http.Handler) http.Handler { return throttle.Wrap(h) }, spy.fn())

	before := StatsSnapshot()
	rec := httptest.NewRecorder()
	gate.Wrap(inner).ServeHTTP(rec, testRequest("GET", "http://example.com/search/test?q=1", "8.8.8.8"))

	if rec.Code != http.StatusOK {
		t.Fatalf("cache hit must serve 200, got %d", rec.Code)
	}
	if rec.Body.String() != "CACHED" {
		t.Fatalf("cache hit must be served by the fast path, got %q", rec.Body.String())
	}
	if inner.count() != 0 {
		t.Fatal("cache hit must never run the heavy handler")
	}
	if throttle.isCalled() {
		t.Fatal("cache hit must not consume the global throttle")
	}
	if searchActiveGauge() != 0 {
		t.Fatal("cache hit must not consume the heavy search slot")
	}
	after := StatsSnapshot()
	if after.CachedHits-before.CachedHits != 1 {
		t.Fatalf("cached hits delta = %d, want 1", after.CachedHits-before.CachedHits)
	}
}

func TestGateCachedMissFallsThroughToChallenge(t *testing.T) {
	setupEnforce(t, nil)
	inner := &spyHandler{}
	spy := &cachedSpy{outcome: CachedSearchMiss}
	gate := gateForCached(nil, nil, spy.fn())

	before := StatsSnapshot()
	rec := httptest.NewRecorder()
	gate.Wrap(inner).ServeHTTP(rec, testRequest("GET", "http://example.com/search/test?q=1", "8.8.8.8"))

	if inner.count() != 0 {
		t.Fatal("cache miss must not run the heavy handler without proof")
	}
	if !strings.Contains(rec.Body.String(), "Verifying your browser") {
		t.Fatal("cache miss must fall through to the PoW challenge")
	}
	after := StatsSnapshot()
	if after.CachedMisses-before.CachedMisses != 1 {
		t.Fatalf("cached misses delta = %d, want 1", after.CachedMisses-before.CachedMisses)
	}
}

func TestGateCachedErrorFallsThroughToChallenge(t *testing.T) {
	setupEnforce(t, nil)
	inner := &spyHandler{}
	spy := &cachedSpy{outcome: CachedSearchError}
	gate := gateForCached(nil, nil, spy.fn())

	before := StatsSnapshot()
	rec := httptest.NewRecorder()
	gate.Wrap(inner).ServeHTTP(rec, testRequest("GET", "http://example.com/search/test?q=1", "8.8.8.8"))

	if inner.count() != 0 {
		t.Fatal("cache error must not run the heavy handler without proof")
	}
	if !strings.Contains(rec.Body.String(), "Verifying your browser") {
		t.Fatal("cache error must fail closed into the PoW challenge, not 500")
	}
	after := StatsSnapshot()
	if after.CachedErrors-before.CachedErrors != 1 {
		t.Fatalf("cached errors delta = %d, want 1", after.CachedErrors-before.CachedErrors)
	}
}

func TestGateCachedPoolSaturatedRejectsImmediately(t *testing.T) {
	setupEnforce(t, nil)
	inner := &spyHandler{}
	throttle := &throttleSpy{}
	blocker := &cachedSpy{block: make(chan struct{})}
	gate := gateForCached(nil, func(h http.Handler) http.Handler { return throttle.Wrap(h) }, blocker.fn())

	done := make(chan struct{})
	go func() {
		defer close(done)
		gate.Wrap(inner).ServeHTTP(httptest.NewRecorder(), testRequest("GET", "http://example.com/search/a?q=1", "8.8.8.8"))
	}()
	defer func() {
		close(blocker.block)
		<-done
	}()
	waitFor(func() bool { return limiterSetLoad().cached.Active() == 1 })

	before := StatsSnapshot()
	start := time.Now()
	rec := httptest.NewRecorder()
	gate.Wrap(inner).ServeHTTP(rec, testRequest("GET", "http://example.com/search/b?q=1", "8.8.8.8"))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("cached pool saturation must reject with 429, got %d", rec.Code)
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Fatal("cached pool rejection must be immediate, no queueing")
	}
	if ra := rec.Header().Get("Retry-After"); ra == "" {
		t.Fatal("cached 429 must carry Retry-After")
	}
	if searchActiveGauge() != 0 {
		t.Fatal("cached pool saturation must not consume the heavy search slot")
	}
	if throttle.isCalled() {
		t.Fatal("cached pool saturation must not consume the global throttle")
	}
	after := StatsSnapshot()
	if after.CachedRejected-before.CachedRejected != 1 {
		t.Fatalf("cached rejected delta = %d, want 1", after.CachedRejected-before.CachedRejected)
	}
}

// TestGateCachedHitWhileSearchAndGlobalBusy proves the cached-search pool is
// fully independent: a cache hit is served even when the heavy search pool and
// the global throttle are saturated.
func TestGateCachedHitWhileSearchAndGlobalBusy(t *testing.T) {
	setupEnforce(t, nil)
	cfg := Resolve(nil)

	// Saturate the heavy search pool with a proof request that blocks.
	chA := createChallenge(cfg, 8, "example.com", "/search/a", "q=1", "sess", time.Now())
	proofA := createProof(cfg, chA.Payload, time.Now())
	heavyGate := gateFor(nil, nil)
	blocker := &spyHandler{block: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		blockerReq := testRequest("GET", "http://example.com/search/a?q=1&_sp="+proofA, "8.8.8.8")
		blockerReq.AddCookie(&http.Cookie{Name: SessionCookieName, Value: "sess"})
		heavyGate.Wrap(blocker).ServeHTTP(httptest.NewRecorder(), blockerReq)
	}()
	defer func() {
		close(blocker.block)
		<-done
	}()
	waitFor(func() bool { return limiterSetLoad().search.Active() == 1 })

	// Saturate the global throttle too.
	global := middlewares.ThrottleWithPriority(1, 0, 0, time.Second, time.Second, 5, 5, 5,
		func(*http.Request) middlewares.Priority { return middlewares.PriorityNormal })
	globalBlocker := &spyHandler{block: make(chan struct{})}
	doneGlobal := make(chan struct{})
	go func() {
		defer close(doneGlobal)
		global(globalBlocker).ServeHTTP(httptest.NewRecorder(), testRequest("GET", "http://example.com/", "8.8.8.8"))
	}()
	defer func() {
		close(globalBlocker.block)
		<-doneGlobal
	}()
	waitFor(func() bool { return middlewares.ThrottleStatsSnapshot().Active == 1 })

	spy := &cachedSpy{outcome: CachedSearchHit}
	gate := gateForCached(nil, global, spy.fn())
	start := time.Now()
	inner := &spyHandler{}
	rec := httptest.NewRecorder()
	gate.Wrap(inner).ServeHTTP(rec, testRequest("GET", "http://example.com/search/b?q=1", "8.8.8.8"))
	if time.Since(start) > 500*time.Millisecond {
		t.Fatal("cache hit must not wait on the saturated heavy search or global slots")
	}
	if rec.Code != http.StatusOK || rec.Body.String() != "CACHED" {
		t.Fatalf("cache hit must be served while heavy/global are busy, got %d %q", rec.Code, rec.Body.String())
	}
	if inner.count() != 0 {
		t.Fatal("cache hit must not run the heavy handler")
	}
}

func TestGateCachedFastPathModeOffExactLegacyFlow(t *testing.T) {
	setupEnforce(t, nil)
	internal.Config.General.SearchPowMode = ModeOff
	Init()

	inner := &spyHandler{}
	throttle := &throttleSpy{}
	spy := &cachedSpy{outcome: CachedSearchHit}
	gate := gateForCached(nil, func(h http.Handler) http.Handler { return throttle.Wrap(h) }, spy.fn())

	rec := httptest.NewRecorder()
	gate.Wrap(inner).ServeHTTP(rec, testRequest("GET", "http://example.com/search/test?q=1", "8.8.8.8"))

	if spy.count() != 0 {
		t.Fatal("mode=off must skip the cached-search fast path entirely")
	}
	if inner.count() != 1 {
		t.Fatalf("mode=off must invoke the handler directly, called=%d", inner.count())
	}
	if !throttle.isCalled() {
		t.Fatal("mode=off must keep the global throttle wrapper")
	}
}

// TestGateCachedSeBotMissUnchanged: a verified SE bot on a cache miss must keep
// the exact legacy exemption path — heavy search slot + global throttle.
func TestGateCachedSeBotMissUnchanged(t *testing.T) {
	setupEnforce(t, nil)
	oldLookup := SeBotLookup
	SeBotLookup = func(ip string) (bool, error) { return ip == "66.249.66.1", nil }
	defer func() { SeBotLookup = oldLookup }()

	inner := &spyHandler{}
	throttle := &throttleSpy{}
	spy := &cachedSpy{outcome: CachedSearchMiss}
	gate := gateForCached(nil, func(h http.Handler) http.Handler { return throttle.Wrap(h) }, spy.fn())

	rec := httptest.NewRecorder()
	gate.Wrap(inner).ServeHTTP(rec, testRequest("GET", "http://example.com/search/test?q=1", "66.249.66.1"))

	if inner.count() != 1 {
		t.Fatalf("SE bot on cache miss must be exempt and reach the handler, called=%d", inner.count())
	}
	if !throttle.isCalled() {
		t.Fatal("SE bot on cache miss must still consume the global throttle")
	}
	if strings.Contains(rec.Body.String(), "Verifying your browser") {
		t.Fatal("SE bot must not get a challenge")
	}
}

func TestGateCachedFastPathNonGetSkipped(t *testing.T) {
	setupEnforce(t, nil)
	inner := &spyHandler{}
	spy := &cachedSpy{outcome: CachedSearchHit}
	gate := gateForCached(nil, nil, spy.fn())

	rec := httptest.NewRecorder()
	gate.Wrap(inner).ServeHTTP(rec, testRequest("POST", "http://example.com/search/test", "8.8.8.8"))
	if spy.count() != 0 {
		t.Fatal("non-GET/HEAD must skip the cached-search fast path")
	}
	if inner.count() != 1 {
		t.Fatalf("non-GET/HEAD must pass through the gate, called=%d", inner.count())
	}
}

// TestGateCachedPoolSwapReleasesSameInstance proves the cached-search slot is
// acquired and released on the SAME pool instance even when Init() swaps the
// global limiter set while the slot is held: releasing into a different pool
// would drive its active counter negative and corrupt the limiter.
func TestGateCachedPoolSwapReleasesSameInstance(t *testing.T) {
	setupEnforce(t, nil)
	inner := &spyHandler{}
	spy := &cachedSpy{block: make(chan struct{}), outcome: CachedSearchHit}
	gate := gateForCached(nil, nil, spy.fn())

	done := make(chan struct{})
	go func() {
		defer close(done)
		gate.Wrap(inner).ServeHTTP(httptest.NewRecorder(), testRequest("GET", "http://example.com/search/a?q=1", "8.8.8.8"))
	}()
	released := false
	defer func() {
		if !released {
			close(spy.block)
			<-done
		}
	}()
	waitFor(func() bool { return limiterSetLoad().cached.Active() == 1 })

	// Swap the limiter set while the slot is held: Init() creates a brand new
	// pool; the deferred Release must still hit the pool that was acquired.
	Init()
	close(spy.block)
	released = true
	<-done

	if got := limiterSetLoad().cached.Active(); got != 0 {
		t.Fatalf("cached pool active after set swap + release = %d, want 0 (release hit a different pool instance)", got)
	}
	// The current pool must still admit new work.
	if !limiterSetLoad().cached.TryAcquire() {
		t.Fatal("cached pool must accept new work after the swap")
	}
	limiterSetLoad().cached.Release()
}

// TestGateSearchPoolSwapReleasesSameInstance is the heavy-search equivalent of
// the cached pool test above.
func TestGateSearchPoolSwapReleasesSameInstance(t *testing.T) {
	setupEnforce(t, nil)
	cfg := Resolve(nil)
	ch := createChallenge(cfg, 8, "example.com", "/search/a", "q=1", "sess", time.Now())
	proof := createProof(cfg, ch.Payload, time.Now())
	gate := gateFor(nil, nil)
	blocker := &spyHandler{block: make(chan struct{})}

	done := make(chan struct{})
	go func() {
		defer close(done)
		req := testRequest("GET", "http://example.com/search/a?q=1&_sp="+proof, "8.8.8.8")
		req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: "sess"})
		gate.Wrap(blocker).ServeHTTP(httptest.NewRecorder(), req)
	}()
	released := false
	defer func() {
		if !released {
			close(blocker.block)
			<-done
		}
	}()
	waitFor(func() bool { return limiterSetLoad().search.Active() == 1 })

	Init()
	close(blocker.block)
	released = true
	<-done

	if got := limiterSetLoad().search.Active(); got != 0 {
		t.Fatalf("search pool active after set swap + release = %d, want 0 (release hit a different pool instance)", got)
	}
	if !limiterSetLoad().search.TryAcquire() {
		t.Fatal("search pool must accept new work after the swap")
	}
	limiterSetLoad().search.Release()
}
