package main

import (
	"context"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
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

// setupRouter creates a chi.Router for a specific configuration.
// configPath, sitePath: paths to config and site directory
// forceLang: if set, this router is strictly for this language (Dedicated Domain mode)
func setupRouter(configPath, sitePath, forceLang string) http.Handler {
	hr := chi.NewRouter()
	hr.Use(middleware.Recoverer)
	hr.Use(middleware.Timeout(60 * time.Second))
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

	// Helper to register a handler.
	// If forceLang is set, we register directly (MultiLanguage treated as false for routing structure).
	// If not, we use LangHandlers if MultiLanguage is true.
	register := func(route string, handler http.Handler) {
		if route == "" || route == "-" {
			return
		}
		// We obtain config dynamically inside handlers, but for router registration we need current snapshot.
		// Note: Route changes require server restart or hot-reload triggering rebuild.
		// Use internal.GetConfig here just for reading flags?
		// Typically InitRouter is called once, but this func is called during init.
		// We can get config from variable inside InitRouter loop and pass it?
		// But this function signature is cleaner being standalone. Use GetConfig.
		cfg := internal.GetConfig(configPath, api.UpdateConfigRetry) // potentially heavy? it should be cached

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
				handlers.LangHandlers(hr, fixPageAndIdRoute(route), cfg, handler)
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

	cfg := internal.GetConfig(configPath, api.UpdateConfigRetry)

	// Routes Registration
	if cfg.Routes.Rating != "" && cfg.Routes.Rating != "-" {
		hr.Handle(fixPageAndIdRoute(cfg.Routes.Rating), middlewares.BadBotMiddleware(handlers.Rating))
	}
	if cfg.Routes.Comments != "" && cfg.Routes.Comments != "-" {
		hr.Handle(fixPageAndIdRoute(cfg.Routes.Comments), middlewares.BadBotMiddleware(handlers.Comments))
	}

	register(cfg.Routes.Autocomplete, handlers.Autocomplete)

	registerPagination(cfg.Routes.Search, cfg.Routes.SearchPagination, handlers.Search)
	registerPagination(cfg.Routes.Category, cfg.Routes.CategoryPagination, handlers.Category)
	registerPagination(cfg.Routes.TopCategories, cfg.Routes.TopCategoriesPagination, handlers.TopCategories)
	registerPagination(cfg.Routes.TopContent, cfg.Routes.TopContentPagination, handlers.TopContent)
	registerPagination(cfg.Routes.Model, cfg.Routes.ModelPagination, handlers.Model)
	registerPagination(cfg.Routes.Channel, cfg.Routes.ChannelPagination, handlers.Channel)

	register(cfg.Routes.ContentItem, handlers.ContentItem)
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
					handlers.LangHandlers(hr, fixPageAndIdRoute(routePath), cfg, customHandler)
					if isCustomPaginationTemplate && paginationRoute != "" && paginationRoute != "-" {
						handlers.LangHandlers(hr, fixPageAndIdRoute(paginationRoute), cfg, customHandler)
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

	var siteRoutersMu sync.Mutex
	routers := map[string]*siteRouters{} // configPath -> models

	var initialized atomic.Bool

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

	rebuildHosts := func() {
		siteRoutersMu.Lock()
		defer siteRoutersMu.Unlock()

		newHosts := map[string]http.Handler{}
		for _, sr := range routers {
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
						// Register dedicated handler for this domain
						if existing := newHosts[aliasHost]; existing != nil {
							log.Printf("warning: dedicated host %q (lang %q) from %q already registered, skipping", aliasHost, langKey, sr.configPath)
							continue
						}
						newHosts[aliasHost] = dedicatedHandler
						continue
					} else {
						// Dedicated handler not found logic (if any previously existing) or just continue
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

	matches, err := filepath.Glob(filepath.Join(internal.Config.Frontend.SitesPath, "*"))
	if err != nil {
		log.Fatalln(err)
	}
	for _, m := range matches {
		configPath := filepath.Join(m, "config.toml")
		if _, err := os.Stat(configPath); err != nil {
			continue
		}
		// Load initial config to determine router structure
		config := internal.GetConfigAndWatch(configPath, updateFn)

		jsPath := filepath.Join(m, "js")
		if _, err := os.Stat(jsPath); err == nil {
			site.WatchJS(jsPath, configPath)
		}
		scssPath := filepath.Join(m, "scss")
		if _, err := os.Stat(scssPath); err == nil {
			site.WatchScss(scssPath, configPath)
		}

		// Prepare Site Routers
		sr := &siteRouters{
			configPath:        configPath,
			path:              m,
			dedicatedHandlers: make(map[string]http.Handler),
		}

		// 1. Create Main Router (Standard/Shared)
		sr.mainHandler = setupRouter(configPath, m, "")

		// 2. Identify Dedicated Domains
		dedicatedDomains := make(map[string]string) // Domain -> Lang
		for lang, raw := range config.LanguageDomains {
			target, ok := internal.ParseLanguageDomainTarget(raw)
			if ok && target.IsDedicated {
				if existingLang, exists := dedicatedDomains[target.NormalizedHost]; exists {
					log.Printf("Error: Domain %s is marked dedicated for multiple languages (%s, %s). Using %s.", target.NormalizedHost, existingLang, lang, existingLang)
				} else {
					dedicatedDomains[target.NormalizedHost] = lang
				}
			}
		}

		// 3. Create Dedicated Routers
		for domain, lang := range dedicatedDomains {
			sr.dedicatedHandlers[domain] = setupRouter(configPath, m, lang)
		}

		siteRoutersMu.Lock()
		routers[configPath] = sr
		siteRoutersMu.Unlock()
	}

	// Initial build
	rebuildHosts()
	initialized.Store(true)

	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(middlewares.Timeout(10 * time.Second))
	if internal.Config.General.DebugRoute != "" {
		r.Mount(internal.Config.General.DebugRoute, middleware.Profiler())
	}
	r.Mount("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		normalizedHost := normalizeHostHeader(r.Host)
		hostsMap := hosts.Load().(map[string]http.Handler)
		handler := hostsMap[normalizedHost]
		if handler == nil {
			http.NotFound(w, r)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), types.ContextKeyHostName, normalizedHost))
		// get first not empty value
		ip := r.Header.Get(internal.Config.General.RealIpHeader)
		if ip == "" {
			ip = r.RemoteAddr
		}
		if ip == "" || len(ip) < 7 {
			ip = "127.0.0.1"
		}
		if strings.HasPrefix(ip, "127.0.0.1") {
			ip = "127.0.0.1"
		}
		if ip == "127.0.0.1" && internal.Config.General.Development {
			ip = "89.23.44.10"
		}
		r = r.WithContext(context.WithValue(r.Context(), types.ContextKeyIp, ip))
		handler.ServeHTTP(w, r)
	}))
	if os.Getenv("GO_ENV") == "debug" {
		r.Mount("/_debug", middleware.Profiler())
	}
	r.Mount("/__do_backup", handlers.Backup)
	return r
}
