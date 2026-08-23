package pow

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/middlewares"
	"sersh.com/totaltube/frontend/types"
)

// limiters holds the global pools. Technical limits are global only and are
// (re)configured from the global config by Init.
type limiters struct {
	challenge *middlewares.InflightLimiter
	verify    *middlewares.InflightLimiter
	search    *middlewares.InflightLimiter
	cached    *middlewares.InflightLimiter
}

var limiterSet atomic.Pointer[limiters]

// Init (re)creates the global limiter pools from the current global config.
// Called once at router startup; safe to call again (e.g. in tests).
func Init() {
	limiterSet.Store(&limiters{
		challenge: middlewares.NewInflightLimiter(internal.Config.General.SearchPowChallengeInflight),
		verify:    middlewares.NewInflightLimiter(internal.Config.General.SearchPowVerifyInflight),
		search:    middlewares.NewInflightLimiter(internal.Config.General.SearchPowSearchInflight),
		cached:    middlewares.NewInflightLimiter(internal.Config.General.SearchCachedMaxInflight),
	})
}

func limiterSetLoad() *limiters {
	if l := limiterSet.Load(); l != nil {
		return l
	}
	Init()
	return limiterSet.Load()
}

func searchActiveGauge() int64 {
	return int64(limiterSetLoad().search.Active())
}

func cachedSearchActiveGauge() int64 {
	return int64(limiterSetLoad().cached.Active())
}

// routerThrottle is the frontend's global throttle, registered by InitRouter
// once constructed. Gates fall back to it when they were built before the
// throttle existed (the initial host rebuild during router startup), so no hot
// reload is needed for startup gates to throttle search work.
var routerThrottle atomic.Pointer[throttleFn]

type throttleFn = func(http.Handler) http.Handler

// SetRouterThrottle registers the router's global throttle (or nil to clear
// it). Safe to call at any time; gates resolve it lazily per request.
func SetRouterThrottle(fn throttleFn) {
	if fn == nil {
		routerThrottle.Store(nil)
		return
	}
	routerThrottle.Store(&fn)
}

func routerThrottleLoad() throttleFn {
	if p := routerThrottle.Load(); p != nil {
		return *p
	}
	return nil
}

// CachedSearchOutcome reports what the pre-PoW cached-search fast path did.
// Miss covers both "not found" and "expired"; both must fall through to the
// normal PoW flow (never 500, never the legacy heavy search).
type CachedSearchOutcome int

const (
	CachedSearchMiss CachedSearchOutcome = iota
	CachedSearchHit
	CachedSearchError
)

// CachedSearchFunc is the handler-side cache fast path: it may serve the
// request from the fresh HTML page cache without PoW and without the heavy
// search flow. It is supplied at gate construction (per site router) to keep
// the searchpow package free of handler imports.
type CachedSearchFunc func(w http.ResponseWriter, r *http.Request) CachedSearchOutcome

// Gate protects the search routes of one site. It runs before any site handler
// work (API calls, cache reads, template rendering) and before the global
// throttle: verified SE bots and rule-exempt traffic pass through consuming the
// search work slot plus the global slot; everyone else must present a valid
// proof or solve a challenge first. Challenge generation uses its own pool and
// never consumes global frontend slots.
type Gate struct {
	configPath     string
	globalThrottle func(http.Handler) http.Handler
	// cachedSearch is the pre-PoW cache fast path (nil disables it). A hit is
	// served with only the dedicated cached-search slot; misses fall through
	// to the normal PoW flow.
	cachedSearch CachedSearchFunc
	// getConfig resolves the site config; defaults to internal.GetConfig.
	// Exposed as a field so tests can inject a config without touching disk.
	getConfig func(string) *types.Config
}

type GateOption func(*Gate)

// WithCachedSearch installs the handler-side cached-search fast path, called
// after proof stripping and the mode/method checks but before SE/rules/proof.
func WithCachedSearch(fn CachedSearchFunc) GateOption {
	return func(g *Gate) { g.cachedSearch = fn }
}

func NewGate(configPath string, globalThrottle func(http.Handler) http.Handler, opts ...GateOption) *Gate {
	g := &Gate{configPath: configPath, globalThrottle: globalThrottle}
	for _, opt := range opts {
		opt(g)
	}
	return g
}

// SetConfigGetter overrides the site config resolution (used by tests in other
// packages; production always resolves the site config from disk).
func (g *Gate) SetConfigGetter(fn func(string) *types.Config) {
	g.getConfig = fn
}

func (g *Gate) resolveConfig() *types.Config {
	if g.getConfig != nil {
		return g.getConfig(g.configPath)
	}
	return internal.GetConfig(g.configPath, api.UpdateConfigRetry)
}

// Wrap returns the gate as a standard middleware.
func (g *Gate) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.ServeHTTP(w, r, next)
	})
}

func (g *Gate) ServeHTTP(w http.ResponseWriter, r *http.Request, next http.Handler) {
	cfg := Resolve(g.resolveConfig())
	// The proof parameter is reserved: read it, then strip it before any
	// handler or canonical output sees it.
	proof := r.URL.Query().Get(ProofParamName)
	stripProofParam(r)

	if cfg.Mode != ModeEnforce {
		// mode=off: exact legacy flow — no PoW, no search slot, only the
		// global limiter (or direct handler when throttling is disabled).
		g.serveThrottled(next).ServeHTTP(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		// Non-browsable methods are not search pages; keep them moving.
		g.acquireSearchAndServe(w, r, next)
		return
	}
	// Pre-PoW cached-search fast path: a fresh cached page is served with only
	// the dedicated cached-search slot (never the heavy search slot or the
	// global throttle). Miss/error/expired fall through to the PoW flow below.
	if g.cachedSearch != nil && g.serveCachedSearch(w, r) {
		return
	}
	ip := r.Context().Value(types.ContextKeyIp).(string)
	// Verified search-engine bots are ALWAYS exempt (not configurable, no UA
	// sniffing).
	if isSEBot, err := SeBotLookup(ip); err == nil && isSEBot {
		statsSeExempt.Add(1)
		g.acquireSearchAndServe(w, r, next)
		return
	}
	decision := Evaluate(cfg, ip, policyLookups())
	if decision.Action == ActionExempt {
		statsRuleExempt.Add(1)
		g.acquireSearchAndServe(w, r, next)
		return
	}
	if proof != "" {
		now := time.Now()
		if err := verifyProofToken(cfg, proof, requestHost(r), r.URL.Path, r.URL.RawQuery, sessionValue(r), now); err == nil {
			statsProofAccepted.Add(1)
			g.acquireSearchAndServe(w, r, next)
			return
		}
		// Invalid/expired proof: fall through and issue a fresh challenge.
	}
	g.issueChallenge(w, r, cfg, decision.Difficulty)
}

// serveCachedSearch acquires the dedicated cached-search slot (immediate, no
// backlog), runs the handler-side fast path and records metrics. It reports
// whether the response was written (cache hit, or a 429 when the pool is
// saturated); on miss/expired/error the caller continues into the PoW flow.
//
// The pool is loaded once and both TryAcquire and Release operate on that same
// instance: Init() may swap the global limiter set between the two calls, and
// releasing into a different pool would corrupt the active counters.
func (g *Gate) serveCachedSearch(w http.ResponseWriter, r *http.Request) bool {
	pool := limiterSetLoad().cached
	if !pool.TryAcquire() {
		statsCachedRejected.Add(1)
		w.Header().Set("Retry-After", strconv.Itoa(cachedSearchRetryAfter))
		http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
		return true
	}
	defer pool.Release()
	outcome := g.cachedSearch(w, r)
	switch outcome {
	case CachedSearchHit:
		statsCachedHits.Add(1)
		return true
	case CachedSearchError:
		statsCachedErrors.Add(1)
	default: // miss and expired both fall through to the PoW flow
		statsCachedMisses.Add(1)
	}
	return false
}

// acquireSearchAndServe takes the search work slot (immediate, no backlog)
// and then the existing global slot, preserving the fixed acquisition order
// search -> global. The pool is loaded once so TryAcquire and Release always
// hit the same instance even if Init() swaps the limiter set in between.
func (g *Gate) acquireSearchAndServe(w http.ResponseWriter, r *http.Request, next http.Handler) {
	pool := limiterSetLoad().search
	if !pool.TryAcquire() {
		statsSearchRejected.Add(1)
		w.Header().Set("Retry-After", strconv.Itoa(searchRetryAfter))
		http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
		return
	}
	defer pool.Release()
	g.serveThrottled(next).ServeHTTP(w, r)
}

func (g *Gate) serveThrottled(next http.Handler) http.Handler {
	if g.globalThrottle != nil {
		return g.globalThrottle(next)
	}
	// Fall back to the throttle registered by InitRouter: gates built during
	// the initial host rebuild (before the throttle exists) still throttle
	// search work without requiring a hot reload.
	if fn := routerThrottleLoad(); fn != nil {
		return fn(next)
	}
	return next
}

// issueChallenge renders the small PoW page. It is rate-limited by the
// dedicated challenge pool and bypasses the global throttle.
func (g *Gate) issueChallenge(w http.ResponseWriter, r *http.Request, cfg Config, difficulty int) {
	pool := limiterSetLoad().challenge
	if !pool.TryAcquire() {
		statsChallengesRejected.Add(1)
		w.Header().Set("Retry-After", strconv.Itoa(challengeRetryAfter))
		http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
		return
	}
	defer pool.Release()
	session := ensureSession(w, r)
	ch := createChallenge(cfg, BoundDifficulty(difficulty), requestHost(r), r.URL.Path, r.URL.RawQuery, session, time.Now())
	statsChallengesIssued.Add(1)
	renderChallengePage(w, ch)
}

// stripProofParam removes the reserved proof parameter from the request URL so
// it never reaches the Search handler, cache keys or canonical output. When
// the query is malformed it is stripped byte-wise instead of being dropped, so
// the URL binding stays consistent with what a challenge saw.
// The removed proof is preserved in the request context: route-level gates
// (site require_pow) run after the outer router has already stripped it and
// read the stashed value via ProofFromContext instead of the query string.
func stripProofParam(r *http.Request) {
	if !strings.Contains(r.URL.RawQuery, ProofParamName) {
		return
	}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err == nil {
		proof, ok := values[ProofParamName]
		if !ok {
			return
		}
		delete(values, ProofParamName)
		r.URL.RawQuery = values.Encode()
		stashProof(r, proof[0])
		return
	}
	if p, stripped, found := extractRawParam(r.URL.RawQuery, ProofParamName); found {
		r.URL.RawQuery = stripped
		stashProof(r, p)
		return
	}
	r.URL.RawQuery = stripRawParam(r.URL.RawQuery, ProofParamName)
}

// StripProofParam is the exported variant used by the outer router for
// non-search requests that may carry a stale proof parameter.
func StripProofParam(r *http.Request) {
	stripProofParam(r)
}

// VerifyHandler returns the per-site proof verification endpoint. It must be
// mounted inside the site router (after the config context middleware) so it is
// served per host; it is never a search route and uses its own limiter pool,
// bypassing the global throttle. All responses are JSON, no-store and noindex.
func VerifyHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setVerifyHeaders(w)
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeVerifyError(w, http.StatusMethodNotAllowed, "method")
			return
		}
		pool := limiterSetLoad().verify
		if !pool.TryAcquire() {
			statsVerifyRejected.Add(1)
			w.Header().Set("Retry-After", strconv.Itoa(verifyRetryAfter))
			writeVerifyError(w, http.StatusTooManyRequests, "rejected")
			return
		}
		defer pool.Release()

		cfg := Resolve(configFromRequest(r))
		// The endpoint verifies any HMAC-signed challenge regardless of the
		// search PoW mode: route-level gates (site require_pow) share it and
		// must work even where the search gate is off. Challenges can only
		// originate from this server, so there is no oracle risk.
		body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
		if err != nil {
			writeVerifyError(w, http.StatusBadRequest, "invalid")
			return
		}
		var req struct {
			Challenge string `json:"challenge"`
			Nonce     string `json:"nonce"`
		}
		if err := json.Unmarshal(body, &req); err != nil || req.Challenge == "" || req.Nonce == "" {
			statsVerifyInvalid.Add(1)
			writeVerifyError(w, http.StatusBadRequest, "invalid")
			return
		}
		now := time.Now()
		ch, err := verifyChallengeToken(cfg, req.Challenge, requestHost(r), sessionValue(r), now)
		if err == errExpiredToken {
			statsVerifyExpired.Add(1)
			writeVerifyError(w, http.StatusBadRequest, "expired")
			return
		}
		if err != nil {
			statsVerifyInvalid.Add(1)
			writeVerifyError(w, http.StatusBadRequest, "invalid")
			return
		}
		if !checkNonce(ch.Salt, req.Nonce, ch.D) {
			statsVerifyInvalid.Add(1)
			writeVerifyError(w, http.StatusBadRequest, "invalid")
			return
		}
		proofTTL := cfg.ProofTTL
		if ch.Pt > 0 {
			// Route-level gates embed their own proof lifetime in the challenge.
			proofTTL = time.Duration(ch.Pt) * time.Second
		}
		proof := createProof(Config{Secret: cfg.Secret, ProofTTL: proofTTL}, *ch, now)
		statsVerifyOk.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"proof": proof})
	})
}

// setVerifyHeaders marks every verify endpoint response as private, no-store
// and noindex: challenge pages and proofs must never be cached by proxies,
// CDNs or search engines.
func setVerifyHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "private,no-store")
	w.Header().Set("X-Robots-Tag", "noindex,nofollow")
}

func writeVerifyError(w http.ResponseWriter, status int, reason string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": reason})
}

func configFromRequest(r *http.Request) *types.Config {
	if config, ok := r.Context().Value(types.ContextKeyConfig).(*types.Config); ok && config != nil {
		return config
	}
	return nil
}

func sessionValue(r *http.Request) string {
	c, err := r.Cookie(SessionCookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

// ensureSession returns the existing browser-session nonce cookie value or
// creates one. Challenges/proofs bind to it; the IP is never bound. The
// cookie is marked Secure when the request is (believed to be) encrypted:
// a direct TLS connection, or a TLS-terminating reverse proxy that announces
// https via X-Forwarded-Proto/Forwarded.
func ensureSession(w http.ResponseWriter, r *http.Request) string {
	if v := sessionValue(r); v != "" {
		return v
	}
	session := randomHex(16)
	cookie := &http.Cookie{
		Name:     SessionCookieName,
		Value:    session,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
	if requestSecure(r) {
		cookie.Secure = true
	}
	http.SetCookie(w, cookie)
	return session
}

// requestSecure reports whether the request arrived over (or was announced as
// arriving over) an encrypted connection: the direct TLS state, a
// TLS-terminating reverse proxy announcing https via X-Forwarded-Proto (first
// comma-separated value, case-insensitive), or an RFC 7239 Forwarded header
// with proto=https. It is used only for the Secure flag of the session
// cookie; it must never be trusted for authentication or authorization — a
// spoofed header merely forces Secure, which is harmless for a nonce cookie.
func requestSecure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	for _, proto := range strings.Split(r.Header.Get("X-Forwarded-Proto"), ",") {
		if strings.EqualFold(strings.TrimSpace(proto), "https") {
			return true
		}
	}
	if fwd := r.Header.Get("Forwarded"); fwd != "" {
		for _, part := range strings.Split(fwd, ";") {
			key, value, ok := strings.Cut(part, "=")
			if ok && strings.EqualFold(strings.TrimSpace(key), "proto") {
				return strings.EqualFold(strings.Trim(strings.TrimSpace(value), `"`), "https")
			}
		}
	}
	return false
}
