package main

import (
	"context"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/samber/lo"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/handlers"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/internal/watcher"
	"sersh.com/totaltube/frontend/middlewares"
	"sersh.com/totaltube/frontend/site"
	"sersh.com/totaltube/frontend/types"
)

type siteRouters struct {
	configPath        string
	path              string
	mainHandler       http.Handler
	dedicatedHandlers map[string]http.Handler // domain -> handler
}

func fixPageAndIdRoute(pageRoute string) string {
	res := strings.ReplaceAll(pageRoute, "{page}", "{page:[0-9]+}")
	res = strings.ReplaceAll(res, "{id}", "{id:[0-9]+}")
	return res
}

func normalizeHostHeader(hostHeader string) string {
	hostHeader = strings.TrimSpace(hostHeader)
	if hostHeader == "" {
		return ""
	}
	normalizedHost := internal.NormalizeHost(hostHeader)
	// Prefer proper host parsing if a port is present (handles IPv6 like "[::1]:8080")
	if _, _, err := net.SplitHostPort(hostHeader); err == nil {
		if h, _, err2 := net.SplitHostPort(hostHeader); err2 == nil {
			normalizedHost = internal.NormalizeHost(h)
		}
	}
	return normalizedHost
}

func extractClientIP(r *http.Request) string {
	ip := strings.TrimSpace(r.Header.Get(internal.Config.General.RealIpHeader))
	if ip == "" {
		ip = strings.TrimSpace(r.RemoteAddr)
	}
	if ip == "" {
		return "127.0.0.1"
	}
	// X-Forwarded-For may contain a list. We always use the first hop.
	if comma := strings.Index(ip, ","); comma >= 0 {
		ip = strings.TrimSpace(ip[:comma])
	}
	// RemoteAddr is often in host:port form.
	if host, _, err := net.SplitHostPort(ip); err == nil {
		ip = host
	}
	ip = strings.Trim(ip, "[]")
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return "127.0.0.1"
	}
	if parsed.IsLoopback() {
		return "127.0.0.1"
	}
	return parsed.String()
}

func resolvePrimaryHost(cfg *types.Config, sitePath string) string {
	if def, ok := internal.GetDefaultLanguageDomainTarget(cfg); ok && def.NormalizedHost != "" {
		return def.NormalizedHost
	}
	return internal.NormalizeHost(filepath.Base(sitePath))
}

func collectConfigHosts(cfg *types.Config, sitePath string, strict bool) ([]string, error) {
	seen := make(map[string]string)
	hosts := make([]string, 0, 1+len(cfg.LanguageDomains))
	addHost := func(host, source string) error {
		host = internal.NormalizeHost(host)
		if host == "" {
			return nil
		}
		if prev, exists := seen[host]; exists {
			if strict {
				return fmt.Errorf("duplicate host %q in config (%s and %s)", host, prev, source)
			}
			return nil
		}
		seen[host] = source
		hosts = append(hosts, host)
		return nil
	}

	primaryHost := resolvePrimaryHost(cfg, sitePath)
	if primaryHost == "" {
		return nil, fmt.Errorf("empty primary host for site %q", sitePath)
	}
	if err := addHost(primaryHost, "primary"); err != nil {
		return nil, err
	}

	for lang, raw := range cfg.LanguageDomains {
		target, ok := internal.ParseLanguageDomainTarget(raw)
		if !ok || target == nil || target.NormalizedHost == "" {
			continue
		}
		// `language_domains.default` is another way to define the primary host.
		// Treat it as the same host source and do not flag it as an internal duplicate.
		if lang == "default" && target.NormalizedHost == primaryHost {
			continue
		}
		if err := addHost(target.NormalizedHost, "language_domains."+lang); err != nil {
			return nil, err
		}
	}

	return hosts, nil
}

func buildSiteRouters(configPath, sitePath string, cfg *types.Config, strict bool) (*siteRouters, error) {
	sr := &siteRouters{
		configPath:        configPath,
		path:              sitePath,
		dedicatedHandlers: make(map[string]http.Handler),
	}

	// Main router serves primary/shared domains.
	sr.mainHandler = setupRouter(configPath, sitePath, "")

	// Dedicated domains get per-language handlers.
	dedicatedDomains := make(map[string]string) // domain -> lang
	for lang, raw := range cfg.LanguageDomains {
		target, ok := internal.ParseLanguageDomainTarget(raw)
		if !ok || target == nil || !target.IsDedicated || target.NormalizedHost == "" {
			continue
		}
		if existingLang, exists := dedicatedDomains[target.NormalizedHost]; exists {
			if strict {
				return nil, fmt.Errorf("dedicated domain %q is configured for multiple languages (%s, %s)", target.NormalizedHost, existingLang, lang)
			}
			log.Printf("Error: Domain %s is marked dedicated for multiple languages (%s, %s). Using %s.", target.NormalizedHost, existingLang, lang, existingLang)
			continue
		}
		dedicatedDomains[target.NormalizedHost] = lang
	}

	for domain, lang := range dedicatedDomains {
		sr.dedicatedHandlers[domain] = setupRouter(configPath, sitePath, lang)
	}

	return sr, nil
}

func latestTreeModTime(root string) (time.Time, error) {
	var latest time.Time
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			return infoErr
		}
		if mt := info.ModTime(); mt.After(latest) {
			latest = mt
		}
		return nil
	})
	return latest, err
}

func waitForPathQuiet(root string, quietFor, maxWait time.Duration) bool {
	deadline := time.Now().Add(maxWait)
	for {
		latest, err := latestTreeModTime(root)
		if err == nil && !latest.IsZero() && time.Since(latest) >= quietFor {
			return true
		}
		if err != nil && !os.IsNotExist(err) {
			log.Printf("warning: unable to inspect path quiet state %q: %v", root, err)
			return false
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func isConfigStableForHotAdd(configPath string, stabilizationLag time.Duration) (bool, error) {
	stat, err := os.Stat(configPath)
	if err != nil {
		return false, err
	}
	return time.Since(stat.ModTime()) >= stabilizationLag, nil
}

type siteConfigEntry struct {
	sitePath   string
	configPath string
}

func listSiteConfigs(sitesRoot string) ([]siteConfigEntry, error) {
	matches, err := filepath.Glob(filepath.Join(sitesRoot, "*"))
	if err != nil {
		return nil, err
	}

	sort.Strings(matches)
	entries := make([]siteConfigEntry, 0, len(matches))

	for _, sitePath := range matches {
		info, err := os.Lstat(sitePath)
		if err != nil {
			if !os.IsNotExist(err) {
				log.Printf("warning: failed to stat site path %q: %v", sitePath, err)
			}
			continue
		}

		isSymlink := info.Mode()&os.ModeSymlink != 0
		if !info.IsDir() || isSymlink {
			continue
		}

		configPath := filepath.Join(sitePath, "config.toml")
		if _, err := os.Stat(configPath); err != nil {
			continue
		}

		entries = append(entries, siteConfigEntry{
			sitePath:   sitePath,
			configPath: configPath,
		})
	}

	return entries, nil
}

type siteSymlinkAlias struct {
	sitePath string
	realPath string
	host     string
}

func listSiteSymlinkAliases(sitesRoot string) ([]siteSymlinkAlias, error) {
	matches, err := filepath.Glob(filepath.Join(sitesRoot, "*"))
	if err != nil {
		return nil, err
	}

	sort.Strings(matches)
	aliases := make([]siteSymlinkAlias, 0, len(matches))

	for _, sitePath := range matches {
		info, err := os.Lstat(sitePath)
		if err != nil {
			if !os.IsNotExist(err) {
				log.Printf("warning: failed to stat site symlink %q: %v", sitePath, err)
			}
			continue
		}
		if info.Mode()&os.ModeSymlink == 0 {
			continue
		}

		configPath := filepath.Join(sitePath, "config.toml")
		if _, err := os.Stat(configPath); err != nil {
			continue
		}

		realPath, err := filepath.EvalSymlinks(sitePath)
		if err != nil || realPath == "" {
			continue
		}

		host := internal.NormalizeHost(filepath.Base(sitePath))
		if host == "" {
			continue
		}

		aliases = append(aliases, siteSymlinkAlias{
			sitePath: sitePath,
			realPath: realPath,
			host:     host,
		})
	}

	return aliases, nil
}

// setupRouter creates a chi.Router for a specific configuration.
// configPath, sitePath: paths to config and site directory
// forceLang: if set, this router is strictly for this language (Dedicated Domain mode)
func setupRouter(configPath, sitePath, forceLang string) http.Handler {
	hr := chi.NewRouter()
	hr.Use(middleware.Recoverer)
	hr.Use(middleware.GetHead)
	if internal.Config.General.EnableAccessLog {
		hr.Use(middleware.Logger)
		log.Println("Using access log")
	}
	hr.Use(middleware.StripSlashes)

	// Context and Redirect Middleware
	hr.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			config := internal.GetConfig(configPath, api.UpdateConfigRetry)
			r = r.WithContext(context.WithValue(r.Context(), types.ContextKeyConfig, config))
			r = r.WithContext(context.WithValue(r.Context(), types.ContextKeyPath, sitePath))

			if forceLang != "" {
				// Dedicated Domain: Force language in context
				r = r.WithContext(context.WithValue(r.Context(), types.ContextKeyLang, forceLang))
				// No HandleLanguageDomainRedirect here because we assume the routing to this handler
				// implies we are on the correct dedicated domain.
			} else {
				// Standard/Main/Shared Mode
				r = r.WithContext(context.WithValue(r.Context(), types.ContextKeyLang, config.General.DefaultLanguage))
				if handlers.HandleLanguageDomainRedirect(w, r, config) {
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	})

	dir := http.Dir(filepath.Join(sitePath, "public"))
	fileServer := http.FileServer(dir)
	// Serving static if it exists in the public route
	hr.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if (r.Method == "GET" || r.Method == "") && strings.ContainsRune(r.URL.Path, '.') {
				// Special handling for robots.txt (dynamic)
				if r.URL.Path == "/robots.txt" {
					next.ServeHTTP(w, r)
					return
				}
				if _, err := os.Stat(filepath.Join(sitePath, "public", r.URL.Path)); err == nil {
					fileServer.ServeHTTP(w, r)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	})
	// Can check if headers are sent
	hr.Use(middlewares.HeadersSentMiddleware)
	currentCfg := internal.GetConfig(configPath, api.UpdateConfigRetry)

	// If any custom route is "**" — register it as catch-all and skip all other routes
	if currentCfg.Routes.Custom != nil {
		for templateName, routePath := range currentCfg.Routes.Custom {
			if routePath != "**" {
				continue
			}
			if strings.HasSuffix(templateName, "_multilang") || strings.HasSuffix(templateName, "_pagination") {
				continue
			}
			tName := templateName
			catchAllHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ctx := context.WithValue(r.Context(), types.ContextKeyCustomTemplateName, tName)
				middlewares.BadBotMiddleware(handlers.Custom).ServeHTTP(w, r.WithContext(ctx))
			})
			hr.Handle("/*", catchAllHandler)
			return hr
		}
	}
	// Helper to register a handler.
	// If forceLang is set, we register directly (MultiLanguage treated as false for routing structure).
	// If not, we use LangHandlers if MultiLanguage is true.
	register := func(route string, handler http.Handler) {
		if route == "" || route == "-" {
			return
		}
		// Use the config already loaded at the start of setupRouter
		cfg := currentCfg

		if forceLang != "" {
			// Dedicated mode: Serve at root, clean path.
			// Remove {lang} form route if present?
			// LangHandlers logic:
			// if route has {lang} -> replace with langId.
			// if route uses language_template -> template it.
			// Here we want the FINAL route for this language.

			// Simplified logic mirroring LangHandlers but for single lang without prefix
			// CAUTION: Some routes might be defined as "/{lang}/foo". matching logic needs care.
			// If route is "/category/{slug}", it stays same.
			// If route is generic like top_content, it stays same.

			// If the USER defined a custom route with {lang}, we should replace it with forceLang (or empty if it implies prefix?)
			// Usually {lang} implies a prefix. In dedicated domain, we want NO prefix.
			// So "/{lang}/popular" should become "/popular".

			preparedRoute := route
			if strings.Contains(route, "{lang}") {
				// Route explicitly contains {lang}, e.g. "/{lang}/video".
				// For dedicated domain, we likely want to REMOVE the lang part or replace with nothing?
				// replacing with forceLang would make it "/ru/video", which defeats the purpose of dedicated domain "clean URL".
				// BUT: The plan says "clean URLs".
				// If config.Routes.Autocomplete is "/autocomplete", LangHandlers makes it "/ru/autocomplete".
				// Here we want "/autocomplete".
				// So we just use `route` as is?
				// What if route is "/{lang}/..." ?
				// In that case, we should probably strip it.
				// For now let's assume standard routes usually don't have {lang} unless custom?
				// Standard `LanguageTemplate` is used in LangHandlers. Here we IGNORE LanguageTemplate.

				// If the route definition ITSELF has {lang}, we replace it with empty string? or forceLang?
				// If I replace with `forceLang`, I get `/ru/...`.
				// If valid clean url is desired, we should probably strip the prefix.
				// Let's replace {lang} with "" (and clean double slashes).
				preparedRoute = strings.ReplaceAll(route, "{lang}", "")
				preparedRoute = strings.ReplaceAll(preparedRoute, "//", "/")
			}
			// If normal route (e.g. "/video"), we just use it.
			hr.Handle(fixPageAndIdRoute(preparedRoute), middlewares.BadBotMiddleware(handler))
			// Pagination?
			// If pagination route is passed, we handle it same way.

		} else {
			// Standard mode
			if cfg.General.MultiLanguage {
				handlers.LangHandlers(hr, route, cfg, handler)
			} else {
				hr.Handle(fixPageAndIdRoute(route), middlewares.BadBotMiddleware(handler))
			}
		}
	}

	// Wrapper for pagination registration
	registerPagination := func(route, paginationRoute string, handler http.Handler) {
		register(route, handler)
		if paginationRoute != "" && paginationRoute != "-" {
			register(paginationRoute, handler)
		}
	}
	cfg := currentCfg

	// Routes Registration
	if cfg.Routes.Rating != "" && cfg.Routes.Rating != "-" {
		hr.Handle(fixPageAndIdRoute(cfg.Routes.Rating), middlewares.BadBotMiddleware(handlers.Rating))
	}

	register(cfg.Routes.Autocomplete, handlers.Autocomplete)

	registerPagination(cfg.Routes.Search, cfg.Routes.SearchPagination, handlers.Search)
	registerPagination(cfg.Routes.Category, cfg.Routes.CategoryPagination, handlers.Category)
	registerPagination(cfg.Routes.TopCategories, cfg.Routes.TopCategoriesPagination, handlers.TopCategories)
	registerPagination(cfg.Routes.TopContent, cfg.Routes.TopContentPagination, handlers.TopContent)
	registerPagination(cfg.Routes.Model, cfg.Routes.ModelPagination, handlers.Model)
	registerPagination(cfg.Routes.Channel, cfg.Routes.ChannelPagination, handlers.Channel)

	register(cfg.Routes.ContentItem, handlers.ContentItem)
	register(cfg.Routes.StaticPage, handlers.StaticPage)
	registerPagination(cfg.Routes.StaticPages, cfg.Routes.StaticPagesPagination, handlers.StaticPages)
	registerPagination(cfg.Routes.New, cfg.Routes.NewPagination, handlers.New)
	registerPagination(cfg.Routes.Long, cfg.Routes.LongPagination, handlers.Long)
	registerPagination(cfg.Routes.Popular, cfg.Routes.PopularPagination, handlers.Popular)
	registerPagination(cfg.Routes.Models, cfg.Routes.ModelsPagination, handlers.Models)

	if cfg.Routes.Out != "" && cfg.Routes.Out != "-" {
		hr.Handle(cfg.Routes.Out, middlewares.BadBotMiddleware(handlers.Out))
	}

	if cfg.Routes.FakePlayer != "" && cfg.Routes.FakePlayer != "-" {
		// FakePlayer might need language handling?
		// Existing code: if MultiLanguage { LangHandlers(...) }
		register(cfg.Routes.FakePlayer, handlers.FakePlayer)
	}

	if cfg.Routes.VideoEmbed != "" && cfg.Routes.VideoEmbed != "-" {
		register(cfg.Routes.VideoEmbed, handlers.VideoEmbed)
	}

	if cfg.Routes.Dmca != "" && cfg.Routes.Dmca != "-" {
		register(cfg.Routes.Dmca, handlers.Dmca)
	}

	if internal.Config.Frontend.RouteRedirectContentItem != "" && internal.Config.Frontend.RouteRedirectContentItem != "-" {
		hr.Handle(internal.Config.Frontend.RouteRedirectContentItem, handlers.RedirectToContentItem)
	}

	// Custom Routes
	if cfg.Routes.Custom != nil {
		for templateName, routePath := range cfg.Routes.Custom {
			if strings.HasSuffix(templateName, "_multilang") {
				continue
			}
			if strings.HasSuffix(templateName, "_pagination") {
				continue
			}
			if routePath == "**" {
				continue // handled as catch-all middleware above
			}
			tName := templateName
			paginationRoute, isCustomPaginationTemplate := cfg.Routes.Custom[tName+"_pagination"]
			_, isCustomMultilangTemplate := cfg.Routes.Custom[tName+"_multilang"]

			customHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ctx := context.WithValue(r.Context(), types.ContextKeyCustomTemplateName, tName)
				middlewares.BadBotMiddleware(handlers.Custom).ServeHTTP(w, r.WithContext(ctx))
			})

			// Logic for Custom Routes in Dedicated Mode:
			// If forceLang set, and route has {lang}, strip/handle it?
			// LangHandlers logic handles custom multilang template lookup.
			// Here we just want to serve the template.
			// If isCustomMultilangTemplate is true, it implies this route is language varied.
			// In dedicated mode, we just serve it.

			if forceLang != "" {
				// Dedicated
				preparedRoute := routePath
				if strings.Contains(routePath, "{lang}") {
					preparedRoute = strings.ReplaceAll(routePath, "{lang}", "")
					preparedRoute = strings.ReplaceAll(preparedRoute, "//", "/")
				}
				hr.Handle(fixPageAndIdRoute(preparedRoute), customHandler)
				if isCustomPaginationTemplate && paginationRoute != "" && paginationRoute != "-" {
					preparedPag := paginationRoute
					if strings.Contains(paginationRoute, "{lang}") {
						preparedPag = strings.ReplaceAll(paginationRoute, "{lang}", "")
						preparedPag = strings.ReplaceAll(preparedPag, "//", "/")
					}
					hr.Handle(fixPageAndIdRoute(preparedPag), customHandler)
				}
			} else {
				// Standard
				if cfg.General.MultiLanguage && (strings.Contains(routePath, "{lang}") || isCustomMultilangTemplate) {
					handlers.LangHandlers(hr, routePath, cfg, customHandler)
					if isCustomPaginationTemplate && paginationRoute != "" && paginationRoute != "-" {
						handlers.LangHandlers(hr, paginationRoute, cfg, customHandler)
					}
				} else {
					hr.Handle(fixPageAndIdRoute(routePath), customHandler)
					if isCustomPaginationTemplate && paginationRoute != "" && paginationRoute != "-" {
						hr.Handle(fixPageAndIdRoute(paginationRoute), customHandler)
					}
				}
			}
		}
	}

	if cfg.General.ToplistDataUrl == "" {
		cfg.General.ToplistDataUrl = internal.Config.General.ToplistDataUrl
	}
	if cfg.General.ToplistDataUrl != "" {
		hr.Handle(cfg.General.ToplistDataUrl, middlewares.BadBotMiddleware(handlers.ToplistData))
	}
	if cfg.Sitemap.Route != "" {
		hr.Handle(cfg.Sitemap.Route, handlers.Sitemap)
	}

	// Dynamic Robots.txt
	hr.Handle("/robots.txt", middlewares.BadBotMiddleware(handlers.RobotsTxt))

	blackholeRoute := internal.Config.General.DefaultBlackholeRoute
	if cfg.Routes.Blackhole != "" {
		blackholeRoute = cfg.Routes.Blackhole
	}
	if blackholeRoute != "" && blackholeRoute != "-" {
		lo.ForEach(strings.Split(blackholeRoute, ","), func(s string, i int) {
			route := strings.TrimSpace(s)
			hr.Handle(route, handlers.Blackhole)
		})
	}
	hr.NotFound(handlers.Handle404)
	return hr
}

func InitRouter() http.Handler {
	var hosts atomic.Value // map[string]http.Handler
	hosts.Store(map[string]http.Handler{})

	const hotSiteStabilizationLag = 3 * time.Second

	var siteRoutersMu sync.Mutex
	routers := map[string]*siteRouters{} // configPath -> models

	var initialized atomic.Bool

	// Forward declarations to allow mutual references between closures.
	var addSiteHot func(configPath string) error
	var triggerSitesSync func()

	rebuildCh := make(chan struct{}, 1)
	triggerRebuild := func() {
		if !initialized.Load() {
			return
		}
		select {
		case rebuildCh <- struct{}{}:
		default:
		}
	}
	updateFn := func(cfg *types.Config, configSource string) error {
		// Trigger host map rebuild early; API update may retry/sleep.
		triggerRebuild()
		return api.UpdateConfigRetry(cfg, configSource)
	}

	startAssetWatchersHot := func(sitePath, configPath string) {
		go func() {
			time.Sleep(hotSiteStabilizationLag)

			jsPath := filepath.Join(sitePath, "js")
			if _, err := os.Stat(jsPath); err == nil {
				if waitForPathQuiet(jsPath, hotSiteStabilizationLag, 30*time.Second) {
					site.WatchJS(jsPath, configPath)
				} else {
					log.Printf("warning: js watcher delayed/skipped for %q: path is not quiet yet", jsPath)
				}
			}

			scssPath := filepath.Join(sitePath, "scss")
			if _, err := os.Stat(scssPath); err == nil {
				if waitForPathQuiet(scssPath, hotSiteStabilizationLag, 30*time.Second) {
					site.WatchScss(scssPath, configPath)
				} else {
					log.Printf("warning: scss watcher delayed/skipped for %q: path is not quiet yet", scssPath)
				}
			}
		}()
	}

	validateHotHostConflicts := func(targetConfigPath, targetSitePath string, targetCfg *types.Config) error {
		targetHosts, err := collectConfigHosts(targetCfg, targetSitePath, true)
		if err != nil {
			return err
		}

		existingOwners := make(map[string]string)
		siteRoutersMu.Lock()
		for configPath, sr := range routers {
			if configPath == targetConfigPath {
				continue
			}
			cfg := internal.GetConfig(configPath, api.UpdateConfigRetry)
			hostsForSite, err := collectConfigHosts(cfg, sr.path, false)
			if err != nil {
				log.Printf("warning: unable to collect existing hosts for %q: %v", configPath, err)
				continue
			}
			for _, host := range hostsForSite {
				if _, exists := existingOwners[host]; !exists {
					existingOwners[host] = configPath
				}
			}
		}
		siteRoutersMu.Unlock()

		for _, host := range targetHosts {
			if owner, exists := existingOwners[host]; exists {
				return fmt.Errorf("host %q already used by %q", host, owner)
			}
		}

		return nil
	}

	rebuildSiteRouterHot := func(configPath string) {
		if !initialized.Load() {
			return
		}

		sitePath := filepath.Dir(configPath)
		cfg := internal.GetConfig(configPath, api.UpdateConfigRetry)
		if cfg == nil {
			log.Printf("warning: hot-reload skipped for %q: config not found", configPath)
			return
		}

		if err := validateHotHostConflicts(configPath, sitePath, cfg); err != nil {
			log.Printf("warning: hot-reload rejected for %q: %v", configPath, err)
			return
		}

		sr, err := buildSiteRouters(configPath, sitePath, cfg, true)
		if err != nil {
			log.Printf("warning: hot-reload failed for %q: %v", configPath, err)
			return
		}

		siteRoutersMu.Lock()
		if _, exists := routers[configPath]; !exists {
			siteRoutersMu.Unlock()
			log.Printf("info: site %q not yet registered on config change, attempting hot-add", configPath)
			if err := addSiteHot(configPath); err != nil {
				log.Printf("warning: hot-add failed for %q: %v", configPath, err)
			}
			return
		}
		routers[configPath] = sr
		siteRoutersMu.Unlock()

		triggerRebuild()
		log.Printf("site routes hot-reloaded: %q", configPath)
	}

	addSiteHot = func(configPath string) error {
		sitePath := filepath.Dir(configPath)

		siteRoutersMu.Lock()
		if _, exists := routers[configPath]; exists {
			siteRoutersMu.Unlock()
			return nil
		}
		siteRoutersMu.Unlock()

		stable, err := isConfigStableForHotAdd(configPath, hotSiteStabilizationLag)
		if err != nil {
			return err
		}
		if !stable {
			return fmt.Errorf("site config is not stable yet (wait %s)", hotSiteStabilizationLag)
		}

		cfg, err := internal.GetConfigAndWatchSafe(configPath, updateFn)
		if err != nil {
			return err
		}

		// Fetch SiteId for this newly added site via domain lookup.
		if s, err := api.SiteByDomain(cfg.Hostname); err == nil && s != nil {
			cfg.SiteId = int32(s.Id)
		} else if err != nil {
			log.Printf("warning: failed to fetch site id for %s: %v", cfg.Hostname, err)
		}

		if err := validateHotHostConflicts(configPath, sitePath, cfg); err != nil {
			return err
		}

		sr, err := buildSiteRouters(configPath, sitePath, cfg, true)
		if err != nil {
			return err
		}

		startAssetWatchersHot(sitePath, configPath)

		siteRoutersMu.Lock()
		if _, exists := routers[configPath]; exists {
			siteRoutersMu.Unlock()
			return nil
		}
		routers[configPath] = sr
		siteRoutersMu.Unlock()

		triggerRebuild()
		log.Printf("site hot-added: %q", configPath)
		return nil
	}

	removeSiteHot := func(configPath string) bool {
		siteRoutersMu.Lock()
		if _, exists := routers[configPath]; !exists {
			siteRoutersMu.Unlock()
			return false
		}
		delete(routers, configPath)
		siteRoutersMu.Unlock()
		triggerRebuild()
		log.Printf("site hot-removed: %q", configPath)
		return true
	}

	syncSitesFromDiskHot := func() {
		if !initialized.Load() {
			return
		}

		siteEntries, err := listSiteConfigs(internal.Config.Frontend.SitesPath)
		if err != nil {
			log.Printf("warning: failed to scan sites for hot-sync: %v", err)
			return
		}

		onDisk := make(map[string]struct{})
		for _, siteEntry := range siteEntries {
			onDisk[siteEntry.configPath] = struct{}{}
		}

		toRemove := make([]string, 0)
		siteRoutersMu.Lock()
		for configPath := range routers {
			if _, exists := onDisk[configPath]; !exists {
				toRemove = append(toRemove, configPath)
			}
		}
		siteRoutersMu.Unlock()

		for _, configPath := range toRemove {
			removeSiteHot(configPath)
		}

		hadUnstable := false
		for configPath := range onDisk {
			if err := addSiteHot(configPath); err != nil {
				if strings.Contains(err.Error(), "not stable yet") {
					hadUnstable = true
					continue
				}
				log.Printf("warning: site hot-add rejected for %q: %v", configPath, err)
			}
		}
		if hadUnstable {
			// Some sites were not stable yet — retry after stabilization lag
			time.AfterFunc(4*time.Second, triggerSitesSync)
		}
	}

	rebuildHosts := func() {
		siteRoutersMu.Lock()
		defer siteRoutersMu.Unlock()

		newHosts := map[string]http.Handler{}
		routersByRealPath := make(map[string]*siteRouters, len(routers))
		for _, sr := range routers {
			if realPath, err := filepath.EvalSymlinks(sr.path); err == nil && realPath != "" {
				routersByRealPath[realPath] = sr
			}

			// Register aliases and dedicated domains logic
			cfg := internal.GetConfig(sr.configPath, api.UpdateConfigRetry)

			primaryHost := ""
			// If default domain is set in config, strict to it as primary host (handling symlinked folders)
			if def, ok := internal.GetDefaultLanguageDomainTarget(cfg); ok && def.NormalizedHost != "" {
				primaryHost = def.NormalizedHost
			} else {
				primaryHost = internal.NormalizeHost(filepath.Base(sr.path))
			}

			if primaryHost == "" {
				log.Printf("warning: empty host for site directory %q (config %q), skipping", sr.path, sr.configPath)
				continue
			}
			if existing := newHosts[primaryHost]; existing != nil {
				// We don't have easy access to configPath of existing handler here since it's just http.Handler interface
				// But collision logic remains same (first wins).
				log.Printf("warning: host %q from %q already registered, skipping", primaryHost, sr.configPath)
				continue
			}
			newHosts[primaryHost] = sr.mainHandler

			// We iterate through language domains to register them to correct handlers
			for langKey, raw := range cfg.LanguageDomains {
				target, ok := internal.ParseLanguageDomainTarget(raw)
				if !ok || target == nil {
					continue
				}
				aliasHost := target.NormalizedHost
				if aliasHost == "" {
					continue
				}

				// Check if this domain is dedicated and has a dedicated handler
				if target.IsDedicated {
					if dedicatedHandler, ok := sr.dedicatedHandlers[aliasHost]; ok {
						// Register dedicated handler for this domain
						if existing := newHosts[aliasHost]; existing != nil {
							log.Printf("warning: dedicated host %q (lang %q) from %q already registered, skipping", aliasHost, langKey, sr.configPath)
							continue
						}
						newHosts[aliasHost] = dedicatedHandler
						continue
					}
				}

				// Otherwise (Shared or Main Alias), map to mainHandler
				if aliasHost == primaryHost {
					continue
				}
				if existing := newHosts[aliasHost]; existing != nil {
					// skipping log for aliases might be too verbose, but let's keep it safe
					log.Printf("warning: alias host %q (lang %q) from %q already registered, skipping", aliasHost, langKey, sr.configPath)
					continue
				}
				newHosts[aliasHost] = sr.mainHandler
			}
		}

		if aliases, err := listSiteSymlinkAliases(internal.Config.Frontend.SitesPath); err != nil {
			log.Printf("warning: failed to scan site symlinks: %v", err)
		} else {
			for _, alias := range aliases {
				if _, exists := newHosts[alias.host]; exists {
					continue
				}
				sr, ok := routersByRealPath[alias.realPath]
				if !ok {
					continue
				}
				newHosts[alias.host] = sr.mainHandler
			}
		}

		hosts.Store(newHosts)
	}

	// Debounced rebuild
	go func() {
		var t *time.Timer
		for range rebuildCh {
			if t != nil {
				if !t.Stop() {
					select {
					case <-t.C:
					default:
					}
				}
			}
			t = time.NewTimer(250 * time.Millisecond)
		Drain:
			for {
				select {
				case <-rebuildCh:
					if !t.Stop() {
						select {
						case <-t.C:
						default:
						}
					}
					t.Reset(250 * time.Millisecond)
				case <-t.C:
					rebuildHosts()
					t = nil
					break Drain
				}
			}
		}
	}()

	siteEntries, err := listSiteConfigs(internal.Config.Frontend.SitesPath)
	if err != nil {
		log.Fatalln(err)
	}

	// Prefetch all sites from minion in one request to avoid N per-site api.Options calls.
	domainToSiteId := make(map[string]int32)
	if allSites, err := api.Sites(); err == nil {
		for _, s := range allSites {
			for _, d := range s.Domains {
				domainToSiteId[d] = int32(s.Id)
			}
		}
	} else {
		log.Printf("warning: failed to prefetch sites from minion, SiteId will be 0: %v", err)
	}

	siteNames := make([]string, 0, len(siteEntries))
	additionalDomains := make([]string, 0, len(siteEntries))
	for _, siteEntry := range siteEntries {
		m := siteEntry.sitePath
		configPath := siteEntry.configPath
		siteNames = append(siteNames, filepath.Base(m))
		// Load initial config to determine router structure
		config := internal.GetConfigAndWatch(configPath, updateFn)
		for _, raw := range config.LanguageDomains {
			target, ok := internal.ParseLanguageDomainTarget(raw)
			if !ok || target == nil || target.NormalizedHost == "" {
				continue
			}
			additionalDomains = append(additionalDomains, target.NormalizedHost)
		}

		// Resolve SiteId from prefetched map — no extra network call per site.
		if id, ok := domainToSiteId[config.Hostname]; ok {
			config.SiteId = id
		}

		jsPath := filepath.Join(m, "js")
		if _, err := os.Stat(jsPath); err == nil {
			site.WatchJS(jsPath, configPath)
		}
		scssPath := filepath.Join(m, "scss")
		if _, err := os.Stat(scssPath); err == nil {
			site.WatchScss(scssPath, configPath)
		}

		sr, err := buildSiteRouters(configPath, m, config, false)
		if err != nil {
			log.Printf("warning: failed to build routers for %q: %v", configPath, err)
			continue
		}

		siteRoutersMu.Lock()
		routers[configPath] = sr
		siteRoutersMu.Unlock()
	}
	// SyncCommentsSystemData makes POST requests to the comments API — fully independent
	// of HTTP routing, run in background so it doesn't delay server startup.
	go internal.SyncCommentsSystemData(siteNames, additionalDomains)

	// Initial build
	rebuildHosts()
	initialized.Store(true)

	internal.SetConfigReloadHook(func(configPath string, _ *types.Config) {
		rebuildSiteRouterHot(configPath)
	})

	var sitesSyncCh = make(chan struct{}, 1)
	triggerSitesSync = func() {
		if !initialized.Load() {
			return
		}
		select {
		case sitesSyncCh <- struct{}{}:
		default:
		}
	}
	go func() {
		var t *time.Timer
		for range sitesSyncCh {
			if t != nil {
				if !t.Stop() {
					select {
					case <-t.C:
					default:
					}
				}
			}
			t = time.NewTimer(500 * time.Millisecond)
		Drain:
			for {
				select {
				case <-sitesSyncCh:
					if !t.Stop() {
						select {
						case <-t.C:
						default:
						}
					}
					t.Reset(500 * time.Millisecond)
				case <-t.C:
					syncSitesFromDiskHot()
					t = nil
					break Drain
				}
			}
		}
	}()

	watcher.Watch(internal.Config.Frontend.SitesPath, func(_ string) {
		triggerSitesSync()
		triggerRebuild()
	})

	r := chi.NewRouter()
	var globalThrottle func(http.Handler) http.Handler
	if internal.Config.General.MaxInflightRequests > 0 {
		globalThrottle = middlewares.ThrottleWithBotProtection(
			internal.Config.General.MaxInflightRequests,
			internal.Config.General.MaxInflightRequests/2,
			15*time.Second,
		)
	}
	r.Use(middleware.Recoverer)
	r.Use(middlewares.Timeout(10 * time.Second))
	if internal.Config.General.DebugRoute != "" {
		r.Mount(internal.Config.General.DebugRoute, middleware.Profiler())
	}
	r.Mount("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		normalizedHost := normalizeHostHeader(r.Host)
		hostsMap := hosts.Load().(map[string]http.Handler)
		var handler http.Handler
		if normalizedHost == "localhost" {
			defaultHost := internal.NormalizeHost(internal.Config.General.DefaultDomain)
			if defaultHost != "" {
				handler = hostsMap[defaultHost]
				if handler != nil {
					normalizedHost = defaultHost
				}
			}
			if handler == nil && len(hostsMap) > 0 {
				keys := make([]string, 0, len(hostsMap))
				for k := range hostsMap {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				if first := keys[0]; first != "" {
					handler = hostsMap[first]
					if handler != nil {
						normalizedHost = first
					}
				}
			}
		} else {
			handler = hostsMap[normalizedHost]
		}
		if handler == nil {
			http.NotFound(w, r)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), types.ContextKeyHostName, normalizedHost))
		ip := extractClientIP(r)
		if ip == "127.0.0.1" && internal.Config.General.Development {
			ip = "89.23.44.10"
		}
		r = r.WithContext(context.WithValue(r.Context(), types.ContextKeyIp, ip))
		if globalThrottle != nil {
			globalThrottle(handler).ServeHTTP(w, r)
		} else {
			handler.ServeHTTP(w, r)
		}
	}))
	if os.Getenv("GO_ENV") == "debug" {
		r.Mount("/_debug", middleware.Profiler())
	}
	return r
}
