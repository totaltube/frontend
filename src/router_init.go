package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/internal/watcher"
	"sersh.com/totaltube/frontend/middlewares"
	"sersh.com/totaltube/frontend/pow"
	"sersh.com/totaltube/frontend/site"
	"sersh.com/totaltube/frontend/types"
)

func InitRouter() http.Handler {
	pow.Init()

	// Declared here (before rebuildHosts, which builds the PoW gates) and
	// assigned further down once the throttle config is known.
	var globalThrottle func(http.Handler) http.Handler

	var hosts atomic.Value // map[string]http.Handler
	hosts.Store(map[string]http.Handler{})
	var outRoutes atomic.Value // map[string]string
	outRoutes.Store(map[string]string{})
	var powSpecs atomic.Value // map[string]*hostPowSpec
	powSpecs.Store(map[string]*hostPowSpec{})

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

		sr, err := buildSiteRouters(configPath, sitePath, cfg, true, globalThrottle)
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
		// Перечитанный конфиг без SiteId (сменился миньон сайта или id ещё
		// неизвестен) — id и группы стран его миньона загрузятся в фоне, не
		// ждём 10-минутного обновления.
		if cfg.SiteId == 0 {
			siteMinions.refresh(siteMinionKey(cfg))
		}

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

		if err := validateHotHostConflicts(configPath, sitePath, cfg); err != nil {
			return err
		}

		sr, err := buildSiteRouters(configPath, sitePath, cfg, true, globalThrottle)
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
		internal.SetConfigRetired(configPath, false)
		siteRoutersMu.Unlock()
		// SiteId нового сайта — у его собственного миньона, группы стран тоже;
		// загружаются в фоне, когда сайт уже в списке обслуживаемых.
		siteMinions.refresh(siteMinionKey(cfg))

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
		// Иначе 10-минутное обновление групп стран продолжит опрашивать миньон
		// снятого сайта до рестарта.
		internal.SetConfigRetired(configPath, true)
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
		newOutRoutes := map[string]string{}
		newPowSpecs := map[string]*hostPowSpec{}
		newSpec := func(configPath string, cfg *types.Config, forceLang string) *hostPowSpec {
			matchers := buildSearchMatchers(cfg, forceLang)
			if len(matchers) == 0 {
				return nil
			}
			// The PoW gate itself lives on the registered Search/SearchPagination
			// routes inside the site router; the host spec only classifies the
			// routes for the outer dispatch (verify endpoint + search route
			// bypass of the global throttle).
			return &hostPowSpec{
				searchMatchers: matchers,
				verifyPath:     pow.VerifyPath,
			}
		}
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
			newOutRoutes[primaryHost] = cfg.Routes.Out
			if spec := newSpec(sr.configPath, cfg, ""); spec != nil {
				newPowSpecs[primaryHost] = spec
			}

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
						newOutRoutes[aliasHost] = cfg.Routes.Out
						if spec := newSpec(sr.configPath, cfg, langKey); spec != nil {
							newPowSpecs[aliasHost] = spec
						}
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
				newOutRoutes[aliasHost] = cfg.Routes.Out
				if spec := newSpec(sr.configPath, cfg, ""); spec != nil {
					newPowSpecs[aliasHost] = spec
				}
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
				cfg := internal.GetConfig(sr.configPath, api.UpdateConfigRetry)
				newOutRoutes[alias.host] = cfg.Routes.Out
				if spec := newSpec(sr.configPath, cfg, ""); spec != nil {
					newPowSpecs[alias.host] = spec
				}
			}
		}

		hosts.Store(newHosts)
		outRoutes.Store(newOutRoutes)
		powSpecs.Store(newPowSpecs)
	}

	// The global throttle is built before any host rebuild (the initial one
	// below and the debounced goroutine right after this block) so PoW gates
	// created during router startup already carry the real limiter. The gate
	// also resolves the registered limiter lazily (pow.SetRouterThrottle)
	// as a fallback, so even a gate built before this assignment throttles
	// search work without requiring a hot reload.
	if internal.Config.General.MaxInflightRequests > 0 {
		rateLimiter := middlewares.NewRateLimiter(
			internal.Config.General.FrequentUserThreshold,
			time.Duration(internal.Config.General.FrequentUserWindow),
		)
		getPriority := func(r *http.Request) middlewares.Priority {
			if internal.IsBot(r.UserAgent()) {
				return middlewares.PriorityBot
			}
			if rateLimiter.IsFrequent(extractClientIP(r)) {
				return middlewares.PriorityLow
			}
			return middlewares.PriorityNormal
		}
		globalThrottle = middlewares.ThrottleWithPriority(
			internal.Config.General.MaxInflightRequests,
			internal.Config.General.MaxInflightBacklog,
			internal.Config.General.ThrottleLowPriorityBacklog,
			time.Duration(internal.Config.General.MaxInflightBacklogTimeout),
			time.Duration(internal.Config.General.ThrottleLowPriorityTimeout),
			internal.Config.General.ThrottleBotRetryAfter,
			internal.Config.General.ThrottleLowRetryAfter,
			internal.Config.General.ThrottleNormalRetryAfter,
			getPriority,
		)
	}
	pow.SetRouterThrottle(globalThrottle)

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

	// SiteId — id сайта на его миньоне. Сайты одного фронта могут жить на
	// разных миньонах (свой api_url в конфиге сайта), id у каждого миньона
	// свои: список сайтов берём по одному запросу на миньон. На старте ждём
	// только миньон по умолчанию; id сайтов других миньонов загружает
	// siteMinions в фоне (мёртвый миньон не держит старт).
	siteIds := newSiteIdResolver()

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

		if siteMinionKey(config) == siteMinionKey(nil) {
			config.SiteId = siteIds.resolve(config)
		}

		jsPath := filepath.Join(m, "js")
		if _, err := os.Stat(jsPath); err == nil {
			site.WatchJS(jsPath, configPath)
		}
		scssPath := filepath.Join(m, "scss")
		if _, err := os.Stat(scssPath); err == nil {
			site.WatchScss(scssPath, configPath)
		}

		sr, err := buildSiteRouters(configPath, m, config, false, globalThrottle)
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
	r.Use(middleware.Recoverer)
	r.Use(middlewares.Timeout(10 * time.Second))
	if internal.Config.General.DebugRoute != "" {
		r.Mount(internal.Config.General.DebugRoute, middleware.Profiler())
	}
	r.Mount("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		normalizedHost := normalizeHostHeader(r.Host)
		if internal.Config.General.FastReject {
			for _, re := range internal.Config.General.FastRejectRegexps {
				if re.MatchString(r.URL.Path) {
					middlewares.IncFastRejectRejected()
					w.Header().Set("Content-Type", "text/plain; charset=utf-8")
					w.WriteHeader(http.StatusNotFound)
					_, _ = w.Write([]byte("404\n"))
					return
				}
			}
		}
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
		r = r.WithContext(internal.WithCountryGroupMemo(context.WithValue(r.Context(), types.ContextKeyIp, ip)))
		dispatchHostRequest(w, r, normalizedHost,
			hosts.Load().(map[string]http.Handler),
			outRoutes.Load().(map[string]string),
			powSpecs.Load().(map[string]*hostPowSpec),
			globalThrottle)
	}))
	if os.Getenv("GO_ENV") == "debug" {
		r.Mount("/_debug", middleware.Profiler())
	}
	// Id сайтов и группы стран миньонов сайтов: конфиги сайтов уже загружены.
	// Загрузка идёт в фоне, дальше её повторяет refreshCountryGroups раз в 10
	// минут.
	siteMinions.refreshAll()
	return r
}
