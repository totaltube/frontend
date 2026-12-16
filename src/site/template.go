package site

import (
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
	"sersh.com/totaltube/frontend/geoip"
	"sersh.com/totaltube/frontend/types"

	"github.com/flosch/pongo2/v6"
	"github.com/pkg/errors"

	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/helpers"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/internal/watcher"
)

var ErrTemplateNotFound = errors.New("template not found")

type templates struct {
	sync.Mutex
	path            string
	templates       map[string]*pongo2.Template
	templateSet     *pongo2.TemplateSet
	lastChange      time.Time
	customFunctions map[string]string
}

func (ts *templates) loadCustomFunctions() {
	ts.customFunctions = make(map[string]string)
	matches, _ := filepath.Glob(filepath.Join(ts.path, "extensions", "function-*.js"))
	for _, m := range matches {
		baseName := filepath.Base(m)
		funcName := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(baseName, "function-"), ".js"))
		if funcName == "" {
			continue
		}
		// We use getJsSource from goja.go which might do its own caching/stat,
		// but here we cache it strings to avoid repeated calls/globbing.
		// Actually getJsSource does Stat(), so calling it here once per change is better.
		source := getJsSource(m)
		if len(source) == 0 {
			continue
		}
		ts.customFunctions[funcName] = string(source)
	}
}

func (ts *templates) getCustomFunctions() map[string]string {
	ts.Lock()
	defer ts.Unlock()
	// Return copy
	res := make(map[string]string, len(ts.customFunctions))
	for k, v := range ts.customFunctions {
		res[k] = v
	}
	return res
}

func (ts *templates) get(name string) (*pongo2.Template, error) {
	ts.Lock()
	defer ts.Unlock()
	if t, ok := ts.templates[name]; ok {
		return t, nil
	}
	// Парсим шаблон
	matches, err := filepath.Glob(filepath.Join(ts.path, "templates", "*"))
	if err != nil {
		return nil, errors.Wrap(err, "can't open "+ts.path)
	}
	for _, m := range matches {
		if strings.Split(filepath.Base(m), ".")[0] == name {
			// Found the template
			template, err := ts.templateSet.FromFile(m)
			if err != nil {
				return nil, err
			}
			return template, nil
		}
	}
	if name != "sitemap-video" {
		log.Println(name, ts.path, "template not found")
	}
	return nil, ErrTemplateNotFound
}

func NewTemplates(path string) *templates {
	n := templates{path: path, templates: make(map[string]*pongo2.Template), customFunctions: make(map[string]string)}
	n.templateSet = pongo2.NewSet(filepath.Base(path), pongo2.DefaultLoader)
	n.loadCustomFunctions()
	n.templateSet.Options.LStripBlocks = true
	n.templateSet.Options.TrimBlocks = true
	host := filepath.Base(path)

	watcher.Watch(filepath.Join(path, "templates"), func(p string) {
		if internal.Config.General.Development {
			// In dev mode we invalidate all cache
			err := db.ClearCacheByPrefix("")
			if err != nil {
				log.Println(err)
			}
		} else {
			var changedTemplatePath = p
			abs, _ := filepath.Abs(filepath.Join(path, "templates"))
			if filepath.Dir(changedTemplatePath) == abs && filepath.Ext(changedTemplatePath) == ".twig" {
				templateName := strings.TrimSuffix(filepath.Base(changedTemplatePath), filepath.Ext(changedTemplatePath))
				switch templateName {
				case "top-categories", "category", "top-content", "404", "500",
					"model", "models", "content-item", "search", "fake-player", "sitemap-video":
					err := db.ClearCacheByPrefix(templateName + ":" + host + ":")
					if err != nil {
						log.Println(err)
					}
				}
				if after, ok := strings.CutPrefix(templateName, "custom-"); ok {
					err := db.ClearCacheByPrefix("custom:" + host + ":" + after + ":")
					if err != nil {
						log.Println(err)
					}
				}
			}
		}

		n.Lock()
		n.lastChange = time.Now()
		n.Unlock()

		// After 1.5 seconds after last change we invalidate all template cache
		go func() {
			time.Sleep(time.Millisecond * 1500)
			n.Lock()
			defer n.Unlock()
			if !n.lastChange.After(time.Now().Add(-time.Millisecond * 1500)) {
				n.lastChange = time.Now()
				n.templates = make(map[string]*pongo2.Template)
			}
		}()
	})

	watcher.Watch(filepath.Join(path, "extensions"), func(p string) {
		n.Lock()
		defer n.Unlock()
		n.loadCustomFunctions()
	})

	return &n
}

type siteTemplatesT struct {
	sync.Mutex
	siteTemplates map[string]*templates
}

func (st *siteTemplatesT) get(name, path string) (*pongo2.Template, error) {
	st.Lock()
	if ts, ok := st.siteTemplates[path]; ok {
		st.Unlock()
		return ts.get(name)
	}
	st.siteTemplates[path] = NewTemplates(path)
	st.Unlock()
	return st.siteTemplates[path].get(name)
}

func (st *siteTemplatesT) getCustomFunctions(path string) map[string]string {
	st.Lock()
	ts, ok := st.siteTemplates[path]
	if !ok {
		// Initialization should happen if not exists
		ts = NewTemplates(path)
		st.siteTemplates[path] = ts
	}
	st.Unlock()
	return ts.getCustomFunctions()
}

var siteTemplates = siteTemplatesT{siteTemplates: map[string]*templates{}}

func GetTemplate(name, path string) (*pongo2.Template, error) {
	return siteTemplates.get(name, path)
}

// addDynamicFunctions injects the per-request dynamic context (cookies,
// headers, client IP/country and write-response helpers) into a template
// context. It is shared by ParseTemplate and ProcessCachedHTML.
func addDynamicFunctions(ctx pongo2.Context, w http.ResponseWriter, r *http.Request) {
	ctx["set_cookie"] = func(name string, value any, expire any) {
		var expires = time.Now().Add(time.Minute * 60)
		if e, ok := expire.(time.Time); ok {
			expires = e
		}
		if e, ok := expire.(time.Duration); ok {
			expires = time.Now().Add(e)
		}
		if e, ok := expire.(int64); ok {
			expires = time.Now().Add(time.Hour * 24 * time.Duration(e))
		}
		if e, ok := expire.(int); ok {
			expires = time.Now().Add(time.Hour * 24 * time.Duration(e))
		}
		var cookie = &http.Cookie{
			Path:    "/",
			Name:    name,
			Value:   fmt.Sprintf("%v", value),
			Expires: expires,
		}
		http.SetCookie(w, cookie)
	}
	headers := make(map[string]string)
	for k := range r.Header {
		headers[k] = r.Header.Get(k)
	}
	cookies := make(map[string]string)
	for _, cookie := range r.Cookies() {
		cookies[cookie.Name] = cookie.Value
	}
	ctx["cookies"] = cookies
	ctx["headers"] = headers
	ip := r.Context().Value(types.ContextKeyIp).(string)

	ctx["ip"] = ip
	// Трекер показов и кликов тумб: токен страницы и подключение скрипта.
	// Токен зависит от запроса (адрес, группа стран, время), поэтому он
	// собирается здесь, а не в закэшированном HTML.
	ctx["ctr_tracker"] = CtrTrackerTag(ctx, ip)
	ctx["ctr_script_url"] = func() string {
		config, _ := ctx["config"].(*types.Config)
		return CtrTrackerScriptURL(config)
	}
	ctx["ctr_api_url"] = func() string {
		config, _ := ctx["config"].(*types.Config)
		return CtrTrackerApiURL(config)
	}
	// Restore real request context for dynamic blocks (they render after cache fetch,
	// so these values never leak into the cached skeleton).
	ctx["uri"] = r.URL.Path
	ctx["request_uri"] = r.URL.RequestURI()
	ctx["querystring"] = r.URL.RawQuery
	ctx["user_agent"] = r.Header.Get("User-Agent")
	if pageTemplate, ok := ctx["page_template"].(string); ok && pageTemplate == "404" {
		// On 404 the custom context is sanitized (stable cache skeleton), so rebuild
		// the query map from the real request for dynamic blocks only.
		realQuery := make(map[string]string)
		for k := range r.URL.Query() {
			realQuery[k] = r.URL.Query().Get(k)
		}
		ctx["query"] = realQuery
	}
	ctx["country"] = func() string {
		country, _ := geoip.Country(net.ParseIP(ip))
		return country
	}
	ctx["country_group"] = func() types.CountryGroup {
		return internal.RequestCountryGroup(r)
	}
	ctx["redirect_to"] = func(params ...any) {
		var url string
		var code = http.StatusFound
		if len(params) == 0 {
			return
		}
		if len(params) >= 1 {
			url = fmt.Sprintf("%v", params[0])
		}
		if len(params) >= 2 {
			code1, _ := strconv.ParseInt(fmt.Sprintf("%v", params[1]), 10, 32)
			code = int(code1)
			if code < 300 || code > 399 {
				code = http.StatusFound
			}
		}
		http.Redirect(w, r, url, code)
		if internal.Config.General.EnableAccessLog {
			log.Println("Redirected to", url)
		}
	}
	ctx["custom_send"] = func(params ...any) {
		if len(params) == 0 {
			return
		}
		var data string
		var code = http.StatusOK
		var headers = make(map[string]string)
		if len(params) >= 1 {
			data = fmt.Sprintf("%v", params[0])
		}
		k := ""
		v := ""
		for i := 1; i < len(params); i += 2 {
			if i+1 < len(params) {
				k = fmt.Sprintf("%v", params[i])
				v = fmt.Sprintf("%v", params[i+1])
				if k == "status" {
					code1, _ := strconv.ParseInt(v, 10, 32)
					code = int(code1)
					continue
				}
				headers[k] = v
			}
		}
		if len(params) >= 2 {
			code1, _ := strconv.ParseInt(fmt.Sprintf("%v", params[1]), 10, 32)
			code = int(code1)
		}
		for k := range headers {
			w.Header().Add(k, headers[k])
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(data))
	}
}

// addCustomFunctions injects the site's custom JS template functions
// (sitePath/js/*.js) into a template context. Shared by ParseTemplate and
// ProcessCachedHTML.
func addCustomFunctions(c pongo2.Context, name, path string, config *types.Config, nocache bool) {
	funcs := siteTemplates.getCustomFunctions(path)
	for funcName, source := range funcs {
		fName := funcName
		fSource := source
		c[fName] = func(args ...any) any {
			// log.Printf("DEBUG: Executing custom function %s", fName)
			if len(fSource) == 0 {
				return nil
			}
			//helpers.KeyMutex.Lock(baseName)
			//defer helpers.KeyMutex.Unlock(baseName)
			vm := gojaVmPool.Get().(*goja.Runtime)
			defer func() {
				_ = vm.Set("ctx", goja.Undefined())
				// We only need to clear "ctx" because it's the only global variable we set now.
				// "config", "fetch", "nocache" are handled by the proxy.
				gojaVmPool.Put(vm)
			}()
			var argsString string
			proxy := makeContextProxy(vm, map[string]any(c), config, nocache, false)
			_ = vm.Set("ctx", proxy)
			var argsNameArray = make([]string, 0, len(args))
			for argIndex, arg := range args {
				var argName = fmt.Sprintf("arg%d", argIndex)
				_ = vm.Set(argName, arg)
				argsNameArray = append(argsNameArray, argName)
			}
			argsString = strings.Join(argsNameArray, ",")
			var program *goja.Program
			var err error
			// Wrap execution in "with(ctx)" to allow transparent access to context variables
			program, err = getJsProgram("function:"+fName, "with(ctx) { "+string(fSource)+" "+fName+"("+argsString+") }")
			if err != nil {
				log.Println("JS Compile Error:", err, fName)
				return nil
			}
			var v goja.Value
			v, err = runJsProgram(vm, program, fmt.Sprintf("template function %s for %s %s", fName, name, path))
			if err != nil {
				log.Println(err, path, name, config.Hostname, funcName+"("+argsString+")")
				return nil
			}
			return v.Export()
		}
	}
}

// HTMLCacheKey versions a rendered-page cache key with the effective model
// content threshold. Every rendered HTML read/write path must use it: the
// threshold changes the models embedded in a page (e.g. a footer fetch), so a
// warm page rendered under another threshold must not be served.
//
// A page rendered while the CTR tracker is on but the site id is not yet
// known has no CTR labels, so it gets its own temporary key and never takes
// the place of the ready page.
func HTMLCacheKey(cacheKey string, config *types.Config) string {
	key := cacheKey + MinContentCacheSuffix(config)
	if ctrTrackerWaitsSiteId(config) {
		key += ":ctr_no_site_id"
	}
	return key
}

// MinContentCacheSuffix — суффикс ключа кэша с эффективными порогами моделей, категорий и каналов.
// Пустые пороги категорий/каналов не меняют старый формат ключа.
func MinContentCacheSuffix(config *types.Config) string {
	suffix := fmt.Sprintf(":min_total=%d", internal.ModelsMinContent(config))
	if c, ch := internal.CategoriesMinContent(config), internal.ChannelsMinContent(config); c > 0 || ch > 0 {
		suffix += fmt.Sprintf(":cat_min=%d:ch_min=%d", c, ch)
	}
	// Исключения [exclude] влияют на листинги и виджеты страницы; без исключений формат ключа прежний.
	var excl []string
	for _, pageType := range []string{internal.ExcludeTopContent, internal.ExcludePopular, internal.ExcludeCategory, internal.ExcludeTopCategories} {
		excl = append(excl, internal.ContentExcludeFor(config, pageType).CacheKey())
	}
	if e := strings.Join(excl, ","); e != ",,," {
		suffix += ":excl=" + e
	}
	return suffix
}

func ParseTemplate(name, path string, config *types.Config, customContext pongo2.Context,
	nocache bool, cacheKey string, cacheTtl time.Duration,
	prepare func() (pongo2.Context, error),
	w http.ResponseWriter, r *http.Request) (parsed []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("PANIC in ParseTemplate for %s %s: %v\nStack: %s", name, path, r, debug.Stack())
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	var extendedTtl = time.Duration(math.Max(float64(time.Minute*5), float64(cacheTtl)))
	var dataCtx pongo2.Context
	dataCtx, err = prepare()
	if err != nil {
		if !strings.Contains(err.Error(), "redirect to") && !strings.Contains(err.Error(), "not found") {
			log.Println(err, path, name, config.Hostname)
		}
		return
	}
	customContext.Update(dataCtx)
	var cached []byte
	// copy custom context for GetCachedTimeout recreate function call to avoid concurrent map write
	var customContextCopy = make(pongo2.Context)
	for k, v := range customContext {
		customContextCopy[k] = v
	}
	recreateFunc := func() (result []byte, err error) {
		c := generateContext(name, path, customContextCopy)
		addCustomFunctions(c, name, path, config, nocache)
		var template *pongo2.Template
		template, err = GetTemplate(name, path)
		if err != nil {
			if err != ErrTemplateNotFound {
				log.Println(err, name, path, config.Hostname)
			}
			return
		}
		result, err = template.ExecuteBytes(c)
		if err != nil {
			log.Println(err, name, path, config.Hostname)
			return
		}
		// выведем строку из result, которая содержит слово dynamic
		if config.General.MinifyHtml && name != "sitemap-video" {
			result, err = helpers.MinifyBytes(result)
			if err != nil {
				log.Println("can't minify html:", err, name, path, config.Hostname)
			}
		}
		return
	}
	if cacheTtl > 0 {
		cached, err = db.GetCachedTimeout(HTMLCacheKey(cacheKey, config), cacheTtl, extendedTtl, recreateFunc, nocache)
	} else {
		cached, err = recreateFunc()
	}
	if err != nil {
		if !strings.Contains(err.Error(), "not found") {
			log.Println(err, path, name, config.Hostname)
		}
		return
	}
	parsed, err = ProcessCachedHTML(cached, name, path, config, customContext, nocache, w, r)
	return
}

// ProcessCachedHTML applies the same per-request dynamic processing and
// posthooks to previously rendered (cached) HTML that ParseTemplate applies on
// cache hits. It is the single path for serving cached pages (e.g. the
// pre-PoW cached Search fast path) without re-rendering the template,
// touching the API or triggering a cache recreate.
//
// Unlike ParseTemplate, the caller is not always protected by an outer
// recover, so panics raised by per-request dynamic functions or posthooks are
// caught here and returned as errors instead of crashing the request.
func ProcessCachedHTML(cached []byte, name, path string, config *types.Config, customContext pongo2.Context,
	nocache bool, w http.ResponseWriter, r *http.Request) (parsed []byte, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("PANIC in ProcessCachedHTML for %s %s: %v\nStack: %s", name, path, rec, debug.Stack())
			err = fmt.Errorf("panic: %v", rec)
		}
	}()
	c := generateContext(name, path, customContext)
	addCustomFunctions(c, name, path, config, nocache)
	if disableDynamicRequestContext, _ := customContext["__disable_dynamic_request_context"].(bool); !disableDynamicRequestContext {
		addDynamicFunctions(c, w, r)
	}
	parsed = InsertDynamic(cached, path, c)
	return postHook(parsed, name, path, config, c, nocache), nil
}
