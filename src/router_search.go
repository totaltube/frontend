package main

import (
	"fmt"
	"regexp"
	"strings"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

// hostPowSpec carries the per-host search PoW route classification (verify
// endpoint + search route bypass of the outer global throttle). It is rebuilt
// atomically together with the host map on (hot) reload, from the same config
// source used for route registration — no guessed route patterns. The PoW
// gate itself lives on the registered Search/SearchPagination routes inside
// the site router.
type hostPowSpec struct {
	searchMatchers []*regexp.Regexp
	verifyPath     string
}

// searchLangTemplate mirrors the language template resolution used by
// handlers.LangHandlers for search routes (a custom route may override the
// language template with its *_multilang entry).
func searchLangTemplate(route string, cfg *types.Config) string {
	tpl := cfg.Routes.LanguageTemplate
	for k, v := range cfg.Routes.Custom {
		if v == route {
			if custom, ok := cfg.Routes.Custom[k+"_multilang"]; ok {
				tpl = custom
			}
			break
		}
	}
	return tpl
}

// compileRoutePattern converts a chi-style route template (as written in
// config.toml) into an anchored regexp with the same placeholder semantics as
// the route registration: {page}/{id} are digits, any other named parameter
// matches a single path segment.
func compileRoutePattern(pattern string) (*regexp.Regexp, error) {
	var sb strings.Builder
	sb.WriteString("^")
	for pattern != "" {
		i := strings.IndexByte(pattern, '{')
		if i < 0 {
			sb.WriteString(regexp.QuoteMeta(pattern))
			break
		}
		sb.WriteString(regexp.QuoteMeta(pattern[:i]))
		pattern = pattern[i:]
		j := strings.IndexByte(pattern, '}')
		if j < 0 {
			return nil, fmt.Errorf("unbalanced '{' in route pattern %q", pattern)
		}
		name := pattern[1:j]
		pattern = pattern[j+1:]
		switch name {
		case "page", "id":
			sb.WriteString(`[0-9]+`)
		default:
			sb.WriteString(`[^/]+`)
		}
	}
	sb.WriteString("$")
	return regexp.Compile(sb.String())
}

// buildSearchMatchers returns compiled path matchers for the Search and
// SearchPagination routes of a site, expanded exactly like the route
// registration in setupRouter: plain routes, language-prefixed variants for
// multi-language sites, and {lang}-stripped variants for dedicated language
// domains.
func buildSearchMatchers(cfg *types.Config, forceLang string) []*regexp.Regexp {
	var routes []string
	for _, route := range []string{cfg.Routes.Search, cfg.Routes.SearchPagination} {
		route = strings.TrimSpace(route)
		if route != "" && route != "-" {
			routes = append(routes, route)
		}
	}
	if len(routes) == 0 {
		return nil
	}
	var patterns []string
	addPattern := func(p string) {
		p = strings.TrimSuffix(p, "/")
		if p == "" {
			p = "/"
		}
		patterns = append(patterns, p)
	}
	if forceLang != "" {
		// Dedicated domain: same clean-path expansion as setupRouter.
		for _, route := range routes {
			prepared := strings.ReplaceAll(route, "{lang}", "")
			prepared = strings.ReplaceAll(prepared, "//", "/")
			addPattern(prepared)
		}
	} else if cfg.General.MultiLanguage {
		// LangHandlers registers per-language variants for ALL known languages
		// (site-supported or not) plus the base route for language detection.
		allLanguages := internal.GetLanguages(nil)
		for _, route := range routes {
			if strings.Contains(route, "{lang}") {
				// Routes with an explicit {lang} segment have no base route.
				for _, l := range allLanguages {
					addPattern(strings.ReplaceAll(route, "{lang}", l.Id))
				}
				continue
			}
			addPattern(route)
			for _, l := range allLanguages {
				tpl := strings.ReplaceAll(searchLangTemplate(route, cfg), "{lang}", l.Id)
				addPattern(strings.ReplaceAll(tpl, "{route}", route))
			}
		}
	} else {
		for _, route := range routes {
			addPattern(route)
		}
	}
	matchers := make([]*regexp.Regexp, 0, len(patterns))
	seen := make(map[string]struct{}, len(patterns))
	for _, pattern := range patterns {
		if pattern == "/" {
			pattern = ""
		}
		if _, ok := seen[pattern]; ok {
			continue
		}
		seen[pattern] = struct{}{}
		if re, err := compileRoutePattern(pattern); err == nil {
			matchers = append(matchers, re)
		}
	}
	return matchers
}

// matchesSearchRoute reports whether the request path matches one of the site's
// search route matchers. A trailing slash is tolerated because chi's
// StripSlashes middleware (inside the site router) would normalize it anyway.
func matchesSearchRoute(path string, matchers []*regexp.Regexp) bool {
	candidates := []string{path}
	if len(path) > 1 && strings.HasSuffix(path, "/") {
		candidates = append(candidates, strings.TrimSuffix(path, "/"))
	}
	for _, candidate := range candidates {
		for _, re := range matchers {
			if re.MatchString(candidate) {
				return true
			}
		}
	}
	return false
}
