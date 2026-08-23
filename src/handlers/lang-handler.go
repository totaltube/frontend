package handlers

import (
	"context"
	"log"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/samber/lo"
	"sersh.com/totaltube/frontend/middlewares"
	"sersh.com/totaltube/frontend/types"

	"github.com/go-chi/chi/v5"

	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/internal"
)

func fixPageAndIdRoute(route string) string {
	res := strings.ReplaceAll(route, "{page}", "{page:[0-9]+}")
	res = strings.ReplaceAll(res, "{id}", "{id:[0-9]+}")
	return res
}

func languageDomainRedirectPath(r *http.Request, target *internal.LanguageDomainTarget, stripLangPrefix string) string {
	requestPath := r.URL.Path
	if stripLangPrefix != "" {
		prefix := "/" + strings.Trim(stripLangPrefix, "/")
		if requestPath == prefix || requestPath == prefix+"/" {
			requestPath = "/"
		} else if strings.HasPrefix(requestPath, prefix+"/") {
			requestPath = strings.TrimPrefix(requestPath, prefix)
		}
	}
	redirectPath := path.Join(target.Path, strings.TrimPrefix(requestPath, "/"))
	if redirectPath == "" || redirectPath == "." {
		redirectPath = target.Path
	}
	if redirectPath == "" {
		redirectPath = "/"
	}
	if !strings.HasPrefix(redirectPath, "/") {
		redirectPath = "/" + redirectPath
	}
	if r.URL.RawQuery != "" {
		redirectPath += "?" + r.URL.RawQuery
	}
	return redirectPath
}

func redirectToLanguageDomain(w http.ResponseWriter, r *http.Request, target *internal.LanguageDomainTarget, status int, hostName, reason string) {
	redirectToLanguageDomainWithPath(w, r, target, status, hostName, reason, "")
}

func redirectToLanguageDomainWithPath(w http.ResponseWriter, r *http.Request, target *internal.LanguageDomainTarget, status int, hostName, reason, stripLangPrefix string) {
	if target == nil {
		return
	}
	redirectPath := languageDomainRedirectPath(r, target, stripLangPrefix)
	location := target.Scheme + target.Host + redirectPath
	http.Redirect(w, r, location, status)
	if internal.Config.General.EnableAccessLog {
		log.Println(hostName, status, reason, location)
	}
}

// HandleLanguageDomainRedirect handles redirects for unknown domains only.
// Known domains (in language_domains) are handled by LangHandlers which know about routes.
// - Unknown domains (not in language_domains) → 301 redirect to default
// - Known domains → no redirect, let handlers decide
// Returns true if redirect happened.
func HandleLanguageDomainRedirect(w http.ResponseWriter, r *http.Request, siteConfig *types.Config) bool {
	if siteConfig == nil || len(siteConfig.LanguageDomains) == 0 {
		return false
	}
	requestHost := internal.NormalizeHost(r.Host)
	if requestHost == "" {
		if ctxHost, ok := r.Context().Value(types.ContextKeyHostName).(string); ok {
			requestHost = internal.NormalizeHost(ctxHost)
		}
	}
	if requestHost == "" {
		return false
	}
	// Known domain (in language_domains) → no redirect, let handlers decide
	if internal.HostInLanguageDomains(requestHost, siteConfig.LanguageDomains) {
		return false
	}
	// Unknown domain → 301 redirect to default
	defaultDomain, hasDefault := internal.GetDefaultLanguageDomainTarget(siteConfig)
	if !hasDefault {
		return false
	}
	redirectToLanguageDomain(w, r, defaultDomain, http.StatusMovedPermanently, requestHost, "Unknown language domain")
	return true
}

func configFromRequest(r *http.Request, fallback *types.Config) *types.Config {
	if config, ok := r.Context().Value(types.ContextKeyConfig).(*types.Config); ok && config != nil {
		return config
	}
	return fallback
}

func languageTemplateForRoute(route string, siteConfig *types.Config) string {
	langTemplate := siteConfig.Routes.LanguageTemplate
	for k, v := range siteConfig.Routes.Custom {
		if v == route {
			if langTemplateCustom, ok := siteConfig.Routes.Custom[k+"_multilang"]; ok {
				langTemplate = langTemplateCustom
			}
			break
		}
	}
	return langTemplate
}

// LangHandlers Function creates language routes like /ru/someroute, /en/someroute etc.
// The final dispatch wrapper is BadBotMiddleware, applied exactly once.
func LangHandlers(hr *chi.Mux, route string, siteConfig *types.Config, handler http.Handler) {
	LangHandlersWithWrapper(hr, route, siteConfig, handler, middlewares.BadBotMiddleware)
}

// LangHandlersWithWrapper is LangHandlers with an injectable final dispatch
// wrapper. The wrapper is applied exactly once, AFTER the language context is
// resolved — redirect-only paths (dedicated domain, unsupported language,
// x-default) return before it. The default wrapper is BadBotMiddleware; gated
// search routes pass a composed wrapper such as gate -> BadBot -> handler, so
// the gate's verified-SE exemption and cached-search fast path run before the
// broad BadBot rejection, matching the plain/dedicated route order.
func LangHandlersWithWrapper(hr *chi.Mux, route string, siteConfig *types.Config, handler http.Handler, wrap func(http.Handler) http.Handler) {
	allLanguages := internal.GetLanguages(nil)
	languages := internal.GetLanguages(siteConfig)
	var langMap = make(map[string]struct{})
	for _, l := range languages {
		langMap[l.Id] = struct{}{}
	}
	var langTemplate = languageTemplateForRoute(route, siteConfig)
	// Final dispatch handler: the wrapper applied exactly once, after all
	// redirect-only paths returned above/below.
	finalHandler := wrap(handler)
	for _, l := range allLanguages {
		langId := l.Id
		var preparedRoute string
		if strings.Contains(route, "{lang}") {
			preparedRoute = strings.ReplaceAll(route, "{lang}", langId)
		} else {
			preparedRoute = strings.ReplaceAll(langTemplate, "{lang}", langId)
			preparedRoute = strings.ReplaceAll(preparedRoute, "{route}", route)
		}
		if len(preparedRoute) > 1 {
			preparedRoute = strings.TrimSuffix(preparedRoute, "/")
		}
		hr.Handle(fixPageAndIdRoute(preparedRoute), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			config := configFromRequest(r, siteConfig)
			requestLangId := langId
			requestLangTemplate := languageTemplateForRoute(route, config)
			currentHost := internal.NormalizeHost(r.Host)

			// Fix for Dedicated Domains falling back to Main Router...
			if requestLangId == config.General.DefaultLanguage {
				if dedicatedLang := internal.GetLanguageForDomain(currentHost, config); dedicatedLang != "" && dedicatedLang != requestLangId {
					// Verify it is indeed dedicated (GetLanguageForDomain implies strict configuration)
					if d, ok := config.LanguageDomains[dedicatedLang]; ok {
						if target, ok := internal.ParseLanguageDomainTarget(d); ok && target.IsDedicated && target.NormalizedHost == currentHost {
							// Switch to the dedicated language
							requestLangId = dedicatedLang
						}
					}
				}
			}

			// Check if we need to redirect to the correct domain for this language
			if d, ok := config.LanguageDomains[requestLangId]; ok && d != "" {
				if target, ok := internal.ParseLanguageDomainTarget(d); ok && target.NormalizedHost != currentHost {
					if target.IsDedicated {
						redirectToLanguageDomainWithPath(w, r, target, http.StatusMovedPermanently, currentHost, "Dedicated language domain", requestLangId)
						return
					}
					// Current domain is not configured for this language, redirect
					redirectPath := r.URL.Path
					if r.URL.RawQuery != "" {
						redirectPath += "?" + r.URL.RawQuery
					}
					http.Redirect(w, r, target.Scheme+target.Host+redirectPath, http.StatusMovedPermanently)
					return
				}
			}
			// Проверяем, входит ли язык в список поддерживаемых
			_, isLanguageSupported := langMap[requestLangId]
			if !isLanguageSupported {
				// Редирект на страницу с дефолтным языком
				defaultLang := config.General.DefaultLanguage
				var redirectUri string

				// Формируем путь с дефолтным языком
				if strings.Contains(route, "{lang}") {
					redirectUri = strings.ReplaceAll(route, "{lang}", defaultLang)
				} else {
					redirectUri = strings.ReplaceAll(requestLangTemplate, "{lang}", defaultLang)
					redirectUri = strings.ReplaceAll(redirectUri, "{route}", route)
				}

				if len(redirectUri) > 1 {
					redirectUri = strings.TrimSuffix(redirectUri, "/")
				}
				// нам надо параметры тоже переписать в урле, типа {slug}, {id} и т.д.
				ctx := chi.RouteContext(r.Context())
				for i, key := range ctx.URLParams.Keys {
					value := ctx.URLParams.Values[i]
					redirectUri = strings.ReplaceAll(redirectUri, "{"+key+"}", value)
				}
				// Сохраняем параметры запроса
				if r.URL.RawQuery != "" {
					redirectUri += "?" + r.URL.RawQuery
				}

				http.Redirect(w, r, redirectUri, http.StatusMovedPermanently)
				if internal.Config.General.EnableAccessLog {
					log.Println(r.Context().Value(types.ContextKeyHostName).(string), 301, "Unsupported language redirect to", redirectUri)
				}
				return
			}
			ctx := context.WithValue(r.Context(), types.ContextKeyLang, requestLangId)
			ctx = context.WithValue(ctx, types.ContextKeyIsXDefault, false)
			cookie := &http.Cookie{
				Name:     internal.Config.General.LangCookie,
				Value:    requestLangId,
				Expires:  time.Now().Add(time.Hour * 24 * 30),
				Path:     "/",
				SameSite: http.SameSiteLaxMode,
			}
			r.AddCookie(cookie)
			http.SetCookie(w, cookie)
			if config.General.NoRedirectDefaultLanguage && requestLangId == config.General.DefaultLanguage && !strings.Contains(route, "{lang}") {
				// for default language, we need to redirect to x-default uri
				escapedTemplate := regexp.QuoteMeta(requestLangTemplate)
				regexPattern := strings.ReplaceAll(escapedTemplate, "\\{route\\}", "(.*)")
				regexPattern = strings.ReplaceAll(regexPattern, "\\{lang\\}", config.General.DefaultLanguage)
				re := regexp.MustCompile("^" + regexPattern + "$")
				matches := re.FindStringSubmatch(r.URL.Path)
				if len(matches) > 1 {
					// redirect to x-default
					w.Header().Add("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
					w.Header().Add("Pragma", "no-cache")
					http.Redirect(w, r, matches[1], http.StatusMovedPermanently)
					if internal.Config.General.EnableAccessLog {
						log.Println(r.Context().Value(types.ContextKeyHostName).(string), 301, matches[1])
					}
					return
				}
				if len(matches) > 0 {
					w.Header().Add("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
					w.Header().Add("Pragma", "no-cache")
					http.Redirect(w, r, route, http.StatusMovedPermanently)
					if internal.Config.General.EnableAccessLog {
						log.Println(r.Context().Value(types.ContextKeyHostName).(string), 301, route)
					}
					return
				}
			}
			finalHandler.ServeHTTP(w, r.WithContext(ctx))
		}))
	}
	if strings.Contains(route, "{lang}") {
		// if route has {lang} - it will not have x-default and language detect version
		return
	}
	// And route to detect lang
	if route == siteConfig.Routes.TopCategories {
		hr.Handle(fixPageAndIdRoute(route), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			config := configFromRequest(r, siteConfig)
			requestLangTemplate := languageTemplateForRoute(route, config)
			langCookie, _ := r.Cookie(internal.Config.General.LangCookie)
			hostName := r.Context().Value(types.ContextKeyHostName).(string)
			// If on language-specific domain without cookie, redirect to default domain for lang detection
			if langCookie == nil && len(config.LanguageDomains) > 0 {
				defaultDomain, hasDefault := internal.GetDefaultLanguageDomainTarget(config)
				currentHost := internal.NormalizeHost(r.Host)

				isDedicated := false
				for _, raw := range config.LanguageDomains {
					if target, ok := internal.ParseLanguageDomainTarget(raw); ok && target.IsDedicated && target.NormalizedHost == currentHost {
						isDedicated = true
						break
					}
				}

				if hasDefault && !isDedicated && currentHost != defaultDomain.NormalizedHost && internal.HostInLanguageDomains(currentHost, config.LanguageDomains) {
					redirectPath := r.URL.Path
					if r.URL.RawQuery != "" {
						redirectPath += "?" + r.URL.RawQuery
					}
					w.Header().Add("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
					w.Header().Add("Pragma", "no-cache")
					http.Redirect(w, r, defaultDomain.Scheme+defaultDomain.Host+redirectPath, http.StatusFound)
					if internal.Config.General.EnableAccessLog {
						log.Println(hostName, 302, "Redirect to default domain for lang detection")
					}
					return
				}
			}
			langValue := ""
			if langCookie != nil {
				langValue = langCookie.Value
			}
			if domainLang := internal.GetLanguageForDomain(hostName, config); domainLang != "" {
				langValue = domainLang
			} else if config.General.NoDetectLanguage && langCookie == nil {
				langValue = config.General.DefaultLanguage
			}
			lang := internal.DetectLanguage(langValue, config.General.DefaultLanguage, r.Header.Get("Accept-Language"))
			// Проверяем, что обнаруженный язык поддерживается
			_, isLanguageSupported := langMap[lang.Id]
			if !isLanguageSupported {
				// Используем дефолтный язык вместо обнаруженного
				lang = internal.GetLanguage(config.General.DefaultLanguage)
			}
			var redirectUri string
			if lang.Id == config.General.DefaultLanguage && config.General.NoRedirectDefaultLanguage {
				redirectUri = "{route}"
			} else {
				redirectUri = strings.ReplaceAll(requestLangTemplate, "{lang}", lang.Id)
			}

			ip := r.Context().Value(types.ContextKeyIp).(string)
			groupId := internal.DetectCountryGroup(net.ParseIP(ip)).Id
			if ref := r.Header.Get("Referer"); ref != "" && !config.General.DisableCategoriesRedirect {
				if u, err := url.Parse(ref); err == nil &&
					strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.") != hostName &&
					!internal.IsBot(r.Header.Get("User-Agent")) {
					var s = strings.ToLower(u.Path + " " + u.RawQuery)
					if categories, err := db.GetCachedTopCategories(config, hostName, groupId); err == nil {
						for _, cat := range categories.Items {
							tags := make([]string, 0, len(cat.Tags)+1)
							for _, t := range cat.Tags {
								tags = append(tags, strings.ToLower(t))
							}
							title := strings.ToLower(cat.Title)
							if !lo.Contains(tags, title) {
								tags = append(tags, title)
							}
							for _, t := range tags {
								if strings.Contains(s, t) {
									redirectUrl := strings.ReplaceAll(redirectUri, "{route}", config.Routes.Category)
									redirectUrl = strings.ReplaceAll(redirectUrl, "{slug}", cat.Slug)
									catId := int64(cat.Id)
									if config.Routes.IdXorKey > 0 {
										catId = catId ^ config.Routes.IdXorKey
									}
									redirectUrl = strings.ReplaceAll(redirectUrl, "{id}", strconv.FormatInt(catId, 10))
									if qs := r.URL.RawQuery; qs != "" {
										redirectUrl = redirectUrl + "?" + qs
									}
									w.Header().Add("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
									w.Header().Add("Pragma", "no-cache")
									http.Redirect(w, r, redirectUrl, http.StatusFound)
									if internal.Config.General.EnableAccessLog {
										log.Println(hostName, 302, redirectUrl)
									}
									return
								}
							}
						}
					}
				}
			}
			isDedicatedAndCorrect := false
			var targetDomain *internal.LanguageDomainTarget
			if d, ok := config.LanguageDomains[lang.Id]; ok {
				if target, ok := internal.ParseLanguageDomainTarget(d); ok {
					if target.IsDedicated && target.NormalizedHost == hostName {
						isDedicatedAndCorrect = true
					}
					targetDomain = target
				}
			}

			if (config.General.NoRedirectDefaultLanguage && lang.Id == config.General.DefaultLanguage) || isDedicatedAndCorrect {
				ctx := context.WithValue(r.Context(), types.ContextKeyLang, lang.Id)
				ctx = context.WithValue(ctx, types.ContextKeyIsXDefault, true)
				finalHandler.ServeHTTP(w, r.WithContext(ctx))
				return
			}

			if targetDomain != nil && targetDomain.IsDedicated {
				// Redirect to dedicated domain without prefix
				redirectUri = targetDomain.Scheme + targetDomain.Host + r.URL.Path
				if qs := r.URL.RawQuery; qs != "" {
					redirectUri = redirectUri + "?" + qs
				}
				w.Header().Add("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
				w.Header().Add("Pragma", "no-cache")
				http.Redirect(w, r, redirectUri, http.StatusFound)
				if internal.Config.General.EnableAccessLog {
					log.Println("Dedicated Redirect", hostName, 302, redirectUri)
				}
				return
			}

			redirectUri = strings.ReplaceAll(redirectUri, "{route}", route)
			if qs := r.URL.RawQuery; qs != "" {
				redirectUri = redirectUri + "?" + qs
			}
			w.Header().Add("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
			w.Header().Add("Pragma", "no-cache")
			http.Redirect(w, r, redirectUri, http.StatusFound)
			if internal.Config.General.EnableAccessLog {
				log.Println("Redirected", hostName, 302, redirectUri)
			}
		}))
	} else {
		hr.Handle(fixPageAndIdRoute(route), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			config := configFromRequest(r, siteConfig)
			requestLangTemplate := languageTemplateForRoute(route, config)
			langCookie, _ := r.Cookie(internal.Config.General.LangCookie)
			// If on language-specific domain without cookie, redirect to default domain for lang detection
			if langCookie == nil && len(config.LanguageDomains) > 0 {
				defaultDomain, hasDefault := internal.GetDefaultLanguageDomainTarget(config)
				currentHost := internal.NormalizeHost(r.Host)

				isDedicated := false
				for _, raw := range config.LanguageDomains {
					if target, ok := internal.ParseLanguageDomainTarget(raw); ok && target.IsDedicated && target.NormalizedHost == currentHost {
						isDedicated = true
						break
					}
				}

				if hasDefault && !isDedicated && currentHost != defaultDomain.NormalizedHost && internal.HostInLanguageDomains(currentHost, config.LanguageDomains) {
					redirectPath := r.URL.Path
					if r.URL.RawQuery != "" {
						redirectPath += "?" + r.URL.RawQuery
					}
					w.Header().Add("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
					w.Header().Add("Pragma", "no-cache")
					http.Redirect(w, r, defaultDomain.Scheme+defaultDomain.Host+redirectPath, http.StatusFound)
					if internal.Config.General.EnableAccessLog {
						log.Println("Redirect to default domain for lang detection")
					}
					return
				}
			}
			langValue := ""
			if langCookie != nil {
				langValue = langCookie.Value
			}
			if domainLang := internal.GetLanguageForDomain(internal.NormalizeHost(r.Host), config); domainLang != "" {
				langValue = domainLang
			} else if config.General.NoDetectLanguage && langCookie == nil {
				langValue = config.General.DefaultLanguage
			}
			lang := internal.DetectLanguage(langValue, config.General.DefaultLanguage, r.Header.Get("Accept-Language"))
			// Проверяем, что обнаруженный язык поддерживается
			_, isLanguageSupported := langMap[lang.Id]
			if !isLanguageSupported {
				// Используем дефолтный язык вместо обнаруженного
				lang = internal.GetLanguage(config.General.DefaultLanguage)
			}
			var redirectUri string
			redirectUri = strings.ReplaceAll(requestLangTemplate, "{lang}", lang.Id)
			var uri = r.URL.Path
			redirectUri = strings.ReplaceAll(redirectUri, "{route}", uri)
			isDedicatedAndCorrect := false
			currentHost := internal.NormalizeHost(r.Host)
			var targetDomain *internal.LanguageDomainTarget
			if d, ok := config.LanguageDomains[lang.Id]; ok {
				if target, ok := internal.ParseLanguageDomainTarget(d); ok {
					if target.IsDedicated && target.NormalizedHost == currentHost {
						isDedicatedAndCorrect = true
					}
					targetDomain = target
				}
			}

			if (config.General.NoRedirectDefaultLanguage && lang.Id == config.General.DefaultLanguage) || redirectUri == uri || isDedicatedAndCorrect {
				ctx := context.WithValue(r.Context(), types.ContextKeyLang, lang.Id)
				ctx = context.WithValue(ctx, types.ContextKeyIsXDefault, true)
				finalHandler.ServeHTTP(w, r.WithContext(ctx))
				return
			}

			if targetDomain != nil && targetDomain.IsDedicated {
				// Redirect to dedicated domain without prefix
				redirectUri = targetDomain.Scheme + targetDomain.Host + r.URL.Path
				if qs := r.URL.RawQuery; qs != "" {
					redirectUri = redirectUri + "?" + qs
				}
				w.Header().Add("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
				w.Header().Add("Pragma", "no-cache")
				http.Redirect(w, r, redirectUri, http.StatusFound)
				if internal.Config.General.EnableAccessLog {
					log.Println("Dedicated Redirect to ", redirectUri)
				}
				return
			}

			if r.URL.RawQuery != "" {
				redirectUri += "?" + r.URL.RawQuery
			}
			w.Header().Add("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
			w.Header().Add("Pragma", "no-cache")
			http.Redirect(w, r, redirectUri, http.StatusFound)
			if internal.Config.General.EnableAccessLog {
				log.Println("Redirected to ", redirectUri)
			}
		}))
	}
}
