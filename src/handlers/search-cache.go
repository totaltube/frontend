package handlers

import (
	"net/http"
	"strconv"

	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/middlewares"
	"sersh.com/totaltube/frontend/pow"
	"sersh.com/totaltube/frontend/site"
	"sersh.com/totaltube/frontend/types"
)

// TryServeCachedSearch is the pre-PoW cache fast path installed into the
// search gate (pow.WithCachedSearch). It serves a fresh cached
// Search/SearchPagination page to any client without PoW and without the heavy
// search flow: no API calls, no template recreate, no cache write. Cache
// population still happens only through the normal proof-gated Search handler.
//
// It must run after the gate stripped the proof parameter and after the site
// router set the config/path/language context (chi route params included), and
// it never serves when nocache=true. On miss/expired/error it reports the
// outcome and the gate falls through to the normal PoW flow — never a 500 and
// never the legacy heavy search.
func TryServeCachedSearch(w http.ResponseWriter, r *http.Request) pow.CachedSearchOutcome {
	config := r.Context().Value(types.ContextKeyConfig).(*types.Config)
	nocache, _ := strconv.ParseBool(r.URL.Query().Get(config.Params.Nocache))
	if nocache {
		// nocache=true must reproduce the exact legacy (uncached) flow.
		return pow.CachedSearchMiss
	}
	req := ParseSearchRequest(r)
	if req.SearchQuery == "" {
		// The Search handler 404s here; let the normal PoW flow decide.
		return pow.CachedSearchMiss
	}
	cachedHTML, found, expired, err := db.GetCachedOnly(site.HTMLCacheKey(req.CacheKey, config))
	if err != nil {
		return pow.CachedSearchError
	}
	if !found || expired {
		return pow.CachedSearchMiss
	}
	// Same per-request dynamic processing and posthooks as the normal template
	// response, then the same status/content-type behavior.
	customContext := generateCustomContext(w, r, "search")
	parsed, err := site.ProcessCachedHTML(cachedHTML, "search", req.Path, config, customContext, nocache, w, r)
	if err != nil {
		if middlewares.HeadersSent(w) {
			// A per-request dynamic function (custom_send/redirect_to) already
			// wrote the response: do not double-write, treat as served.
			return pow.CachedSearchHit
		}
		// Fail closed into the normal PoW flow (challenge), never a 500 and
		// never the legacy heavy search.
		return pow.CachedSearchError
	}
	if middlewares.HeadersSent(w) {
		return pow.CachedSearchHit
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(parsed))
	}
	return pow.CachedSearchHit
}
