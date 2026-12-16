package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/samber/lo"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/handlers"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/middlewares"
	"sersh.com/totaltube/frontend/pow"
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

func buildSiteRouters(configPath, sitePath string, cfg *types.Config, strict bool, globalThrottle func(http.Handler) http.Handler) (*siteRouters, error) {
	sr := &siteRouters{
		configPath:        configPath,
		path:              sitePath,
		dedicatedHandlers: make(map[string]http.Handler),
	}

	// Main router serves primary/shared domains.
	sr.mainHandler = setupRouter(configPath, sitePath, "", globalThrottle)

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
		sr.dedicatedHandlers[domain] = setupRouter(configPath, sitePath, lang, globalThrottle)
	}

	return sr, nil
}

// setupRouter creates a chi.Router for a specific configuration.
// configPath, sitePath: paths to config and site directory
// forceLang: if set, this router is strictly for this language (Dedicated Domain mode)
// globalThrottle: the router's global throttle, applied by the search PoW gate
// to heavy search work; nil means throttling is disabled.
func setupRouter(configPath, sitePath, forceLang string, globalThrottle func(http.Handler) http.Handler) http.Handler {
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
				middlewares.BadBotMiddleware(handlers.PreHookMiddleware(tName)(handlers.Custom)).ServeHTTP(w, r.WithContext(ctx))
			})
			hr.Handle("/*", catchAllHandler)
			return hr
		}
	}
	// PoW proof verification endpoint. Served per site/host inside the site
	// router (after the config context middleware). Challenges come from
	// require_pow / prehooks; this endpoint is never a content route and
	// bypasses the global throttle via the outer router's classification.
	hr.Handle(pow.VerifyPath, pow.VerifyHandler())
	// Helper to register a handler.
	// If forceLang is set, we register directly (MultiLanguage treated as false for routing structure).
	// If not, we use LangHandlers if MultiLanguage is true.
	register := func(route string, handler http.Handler) {
		if route == "" || route == "-" {
			return
		}
		// BadBotMiddleware is applied exactly once per route. Non-multilang
		// (and dedicated) routes wrap it here. Multilang routes let
		// LangHandlers apply it at its dispatch sites, after the language
		// context exists.
		cfg := currentCfg

		if forceLang != "" {
			preparedRoute := route
			if strings.Contains(route, "{lang}") {
				preparedRoute = strings.ReplaceAll(route, "{lang}", "")
				preparedRoute = strings.ReplaceAll(preparedRoute, "//", "/")
			}
			handler = middlewares.BadBotMiddleware(handler)
			hr.Handle(fixPageAndIdRoute(preparedRoute), handler)
		} else if cfg.General.MultiLanguage {
			handlers.LangHandlers(hr, route, cfg, handler)
		} else {
			handler = middlewares.BadBotMiddleware(handler)
			hr.Handle(fixPageAndIdRoute(route), handler)
		}
	}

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

	withPre := func(routeName string, h http.Handler) http.Handler {
		return handlers.PreHookMiddleware(routeName)(h)
	}

	register(cfg.Routes.Autocomplete, handlers.Autocomplete)

	registerPagination(cfg.Routes.Search, cfg.Routes.SearchPagination, withPre("search", handlers.Search))
	registerPagination(cfg.Routes.Category, cfg.Routes.CategoryPagination, withPre("category", handlers.Category))
	registerPagination(cfg.Routes.TopCategories, cfg.Routes.TopCategoriesPagination, withPre("top_categories", handlers.TopCategories))
	registerPagination(cfg.Routes.TopContent, cfg.Routes.TopContentPagination, withPre("top_content", handlers.TopContent))
	registerPagination(cfg.Routes.Model, cfg.Routes.ModelPagination, withPre("model", handlers.Model))
	registerPagination(cfg.Routes.Channel, cfg.Routes.ChannelPagination, withPre("channel", handlers.Channel))

	register(cfg.Routes.ContentItem, withPre("content_item", handlers.ContentItem))
	register(cfg.Routes.StaticPage, withPre("static_page", handlers.StaticPage))
	registerPagination(cfg.Routes.StaticPages, cfg.Routes.StaticPagesPagination, withPre("static_pages", handlers.StaticPages))
	registerPagination(cfg.Routes.New, cfg.Routes.NewPagination, withPre("new", handlers.New))
	registerPagination(cfg.Routes.Long, cfg.Routes.LongPagination, withPre("long", handlers.Long))
	registerPagination(cfg.Routes.Popular, cfg.Routes.PopularPagination, withPre("popular", handlers.Popular))
	registerPagination(cfg.Routes.Models, cfg.Routes.ModelsPagination, withPre("models", handlers.Models))

	if cfg.Routes.Out != "" && cfg.Routes.Out != "-" {
		hr.Handle(cfg.Routes.Out, middlewares.BadBotMiddleware(handlers.Out))
	}

	if cfg.Routes.FakePlayer != "" && cfg.Routes.FakePlayer != "-" {
		// FakePlayer might need language handling?
		// Existing code: if MultiLanguage { LangHandlers(...) }
		register(cfg.Routes.FakePlayer, withPre("fake_player", handlers.FakePlayer))
	}

	if cfg.Routes.VideoEmbed != "" && cfg.Routes.VideoEmbed != "-" {
		register(cfg.Routes.VideoEmbed, withPre("video_embed", handlers.VideoEmbed))
	}

	if cfg.Routes.Dmca != "" && cfg.Routes.Dmca != "-" {
		register(cfg.Routes.Dmca, withPre("dmca", handlers.Dmca))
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
				middlewares.BadBotMiddleware(handlers.PreHookMiddleware(tName)(handlers.Custom)).ServeHTTP(w, r.WithContext(ctx))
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

	// Опубликованный конфиг сайта не меняем: его без блокировки читают запросы
	// и копирует фоновая загрузка id сайтов (internal.SetSiteIds).
	toplistDataUrl := cfg.General.ToplistDataUrl
	if toplistDataUrl == "" {
		toplistDataUrl = internal.Config.General.ToplistDataUrl
	}
	if toplistDataUrl != "" {
		hr.Handle(toplistDataUrl, middlewares.BadBotMiddleware(handlers.ToplistData))
	}
	if cfg.Sitemap.Route != "" {
		hr.Handle(cfg.Sitemap.Route, handlers.Sitemap)
	}

	// Dynamic Robots.txt
	hr.Handle("/robots.txt", middlewares.BadBotMiddleware(handlers.RobotsTxt))

	// CTR-трекер (этап 1): скрипт показов/кликов и его API. Адреса берутся из
	// [routes].ctr_script / [routes].ctr_api; "-" в любом из них или пустой
	// секрет выключают оба (тот же помощник решает и для шаблонов).
	if ctrScriptRoute, ctrApiRoute, ok := site.CtrTrackerRoutes(cfg); ok {
		// HEAD обслуживает middleware.GetHead через GET-маршрут.
		hr.Get(ctrScriptRoute, handlers.CtrTrackerScript)
		hr.Method(http.MethodPost, ctrApiRoute, middlewares.BadBotMiddleware(handlers.CtrTrackerApi))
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
