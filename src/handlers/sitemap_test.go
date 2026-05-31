package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

// We need to initialize languages for internal.GetLanguagesAvailableInSitemap to work
func init() {
	internal.InitLanguages([]types.Language{
		{Id: "en", Locale: "en_US", Name: "English"},
		{Id: "ru", Locale: "ru_RU", Name: "Russian"},
		{Id: "de", Locale: "de_DE", Name: "German"},
	})
}

func TestSitemapXDefaultAndAlternates(t *testing.T) {
	// Setup Config
	config := types.NewConfig()
	config.General.MultiLanguage = true
	config.General.DefaultLanguage = "en"
	config.Hostname = "totaltube.com"
	config.LanguageDomains = map[string]string{
		"en":      "totaltube.com",
		"ru":      "ru.totaltube.com:dedicated", // Dedicated domain test
		"de":      "totaltube.de",
		"default": "totaltube.com", // Explicit default
	}
	config.General.LanguagesAvailableInSitemap = []string{"en", "ru", "de"}

	// We expect "top_categories" to be present (from NewConfig default) which maps to "/"
	// Create request
	req, _ := http.NewRequest("GET", "/sitemap.xml?type=main", nil)

	// Add context
	ctx := context.WithValue(req.Context(), types.ContextKeyConfig, config)
	ctx = context.WithValue(ctx, types.ContextKeyPath, "/tmp")
	ctx = context.WithValue(ctx, types.ContextKeyHostName, "ru.totaltube.com") // Request from RU domain
	req = req.WithContext(ctx)

	rr := httptest.NewRecorder()

	// Call handler
	Sitemap.ServeHTTP(rr, req)

	// Check response
	if rr.Code != http.StatusOK {
		t.Errorf("handler returned wrong status code: got %v want %v", rr.Code, http.StatusOK)
	}
	body := rr.Body.String()

	// 1. Check <loc> is current host (dedicated RU domain shows root without language prefix)
	if !strings.Contains(body, "<loc>https://ru.totaltube.com/</loc>") {
		t.Errorf("Response body does not contain expected loc for current host.\nGot: %s", body)
	}

	// 2. Check x-default is main host (or configured default)
	if !strings.Contains(body, `hreflang="x-default" href="https://totaltube.com/en/"`) {
		t.Errorf("Response body does not contain expected x-default.\nGot: %s", body)
	}

	// 3. Check alternates
	if !strings.Contains(body, `hreflang="en" href="https://totaltube.com/en/"`) {
		t.Errorf("Response body does not contain expected en alternate.\nGot: %s", body)
	}
	// RU is dedicated now, so it should NOT have /ru/ prefix
	if !strings.Contains(body, `hreflang="ru" href="https://ru.totaltube.com/"`) {
		t.Errorf("Response body does not contain expected ru alternate (dedicated).\nGot: %s", body)
	}
	if !strings.Contains(body, `hreflang="de" href="https://totaltube.de/de/"`) {
		t.Errorf("Response body does not contain expected de alternate.\nGot: %s", body)
	}
}

func TestSitemapXDefaultWithCustomDefault(t *testing.T) {
	// Setup Config with custom default domain
	config := types.NewConfig()
	config.General.MultiLanguage = true
	config.General.DefaultLanguage = "en"
	config.Hostname = "totaltube.com"
	config.LanguageDomains = map[string]string{
		"en":      "totaltube.com",
		"default": "custom.com", // Custom default
	}
	config.General.LanguagesAvailableInSitemap = []string{"en"}

	// Create request
	req, _ := http.NewRequest("GET", "/sitemap.xml?type=main", nil)
	ctx := context.WithValue(req.Context(), types.ContextKeyConfig, config)
	ctx = context.WithValue(ctx, types.ContextKeyPath, "/tmp")
	ctx = context.WithValue(ctx, types.ContextKeyHostName, "totaltube.com")
	req = req.WithContext(ctx)

	rr := httptest.NewRecorder()

	// Call handler
	Sitemap.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("handler returned wrong status code: got %v want %v", rr.Code, http.StatusOK)
	}
	body := rr.Body.String()

	// Check x-default points to custom.com
	if !strings.Contains(body, `hreflang="x-default" href="https://custom.com/en/"`) {
		t.Errorf("Response body does not contain expected custom x-default.\nGot: %s", body)
	}
}

func TestSitemapNoRedirectDefaultLanguage(t *testing.T) {
	config := types.NewConfig()
	config.General.MultiLanguage = true
	config.General.DefaultLanguage = "en"
	config.General.NoRedirectDefaultLanguage = true // Strict mode: no /en/ for default
	config.Hostname = "totaltube.com"
	config.LanguageDomains = map[string]string{
		"en": "totaltube.com",
		"ru": "totaltube.com",
	}
	config.General.LanguagesAvailableInSitemap = []string{"en", "ru"}

	req, _ := http.NewRequest("GET", "/sitemap.xml?type=main", nil)
	ctx := context.WithValue(req.Context(), types.ContextKeyConfig, config)
	ctx = context.WithValue(ctx, types.ContextKeyPath, "/tmp")
	ctx = context.WithValue(ctx, types.ContextKeyHostName, "totaltube.com")
	req = req.WithContext(ctx)

	rr := httptest.NewRecorder()
	Sitemap.ServeHTTP(rr, req)
	body := rr.Body.String()

	// 1. Alternate for EN should NOT have /en/ prefix
	if strings.Contains(body, `hreflang="en" href="https://totaltube.com/en/"`) {
		t.Errorf("Alternate for default language (en) should NOT have /en/ prefix when NoRedirectDefaultLanguage is true.\nGot: %s", body)
	}
	if !strings.Contains(body, `hreflang="en" href="https://totaltube.com/"`) {
		t.Errorf("Alternate for default language (en) SHOULD have root link.\nGot: %s", body)
	}

	// 2. Alternate for RU SHOULD have /ru/ prefix
	if !strings.Contains(body, `hreflang="ru" href="https://totaltube.com/ru/"`) {
		t.Errorf("Alternate for RU should have /ru/ prefix.\nGot: %s", body)
	}
}

func TestSitemapHomepageExpansion(t *testing.T) {
	config := types.NewConfig()
	config.General.MultiLanguage = true
	config.General.DefaultLanguage = "en"
	config.General.NoRedirectDefaultLanguage = true // Enable clean URLs for default lang
	config.Hostname = "totaltube.com"
	config.LanguageDomains = map[string]string{
		"en": "totaltube.com",
		"ru": "ru.totaltube.com:dedicated",
		"de": "totaltube.de",
	}
	config.General.LanguagesAvailableInSitemap = []string{"en", "ru", "de"}
	// Assume top_categories maps to "/" or check "popular".
	// Let's set Routes.TopCategories to "/" for this test to simulate homepage
	config.Routes.TopCategories = "/"
	config.Routes.New = "/new"

	req, _ := http.NewRequest("GET", "/sitemap.xml?type=main", nil)
	ctx := context.WithValue(req.Context(), types.ContextKeyConfig, config)
	ctx = context.WithValue(ctx, types.ContextKeyPath, "/tmp")
	ctx = context.WithValue(ctx, types.ContextKeyHostName, "totaltube.com")
	req = req.WithContext(ctx)

	rr := httptest.NewRecorder()
	Sitemap.ServeHTTP(rr, req)
	body := rr.Body.String()

	// 1. Check Homepage (/) - Should list current domain and its subdomains
	// EN (Current/Default)
	if !strings.Contains(body, `<loc>https://totaltube.com/</loc>`) {
		t.Errorf("Sitemap should contain homepage for current/default domain.\nGot: %s", body)
	}
	// RU (Dedicated subdomain - should be included)
	if !strings.Contains(body, `<loc>https://ru.totaltube.com/</loc>`) {
		t.Errorf("Sitemap should contain homepage for dedicated subdomain (ru).\nGot: %s", body)
	}
	// DE (Different domain - NOT a subdomain, should NOT be included in sitemap for totaltube.com)
	// This is correct SEO behavior - each domain should have its own sitemap
	if strings.Contains(body, `<loc>https://totaltube.de/`) {
		t.Errorf("Sitemap should NOT contain homepage for different domain (de) when requested from totaltube.com.\nGot: %s", body)
	}

	// 2. Check Other Page (/new) - Should ONLY list current domain
	if !strings.Contains(body, `<loc>https://totaltube.com/new</loc>`) {
		t.Errorf("Sitemap should contain /new for current domain.\nGot: %s", body)
	}
	if strings.Contains(body, `<loc>https://ru.totaltube.com/new`) {
		t.Errorf("Sitemap UNEXPECTEDLY contains /new for dedicated domain (should be filtered).\nGot: %s", body)
	}
	if strings.Contains(body, `<loc>https://totaltube.de/new`) {
		t.Errorf("Sitemap UNEXPECTEDLY contains /new for de domain (should be filtered).\nGot: %s", body)
	}
}

func TestSitemapHomepageExpansionWithDistinctDefault(t *testing.T) {
	config := types.NewConfig()
	config.General.MultiLanguage = true
	config.General.DefaultLanguage = "en"
	config.General.NoRedirectDefaultLanguage = true
	config.Hostname = "main.com"
	config.LanguageDomains = map[string]string{
		"en": "alt-en.com",
		"ru": "ru.main.com",
	}
	config.General.LanguagesAvailableInSitemap = []string{"en", "ru"}
	config.Routes.TopCategories = "/"

	req, _ := http.NewRequest("GET", "/sitemap.xml?type=main", nil)
	ctx := context.WithValue(req.Context(), types.ContextKeyConfig, config)
	ctx = context.WithValue(ctx, types.ContextKeyPath, "/tmp")
	ctx = context.WithValue(ctx, types.ContextKeyHostName, "main.com")
	req = req.WithContext(ctx)

	rr := httptest.NewRecorder()
	Sitemap.ServeHTTP(rr, req)
	body := rr.Body.String()

	// Should contain Main default host (x-default location)
	if !strings.Contains(body, `<loc>https://main.com/</loc>`) {
		t.Errorf("Sitemap should contain homepage for default host (main.com).\nGot: %s", body)
	}
	// Should contain RU subdomain
	if !strings.Contains(body, `<loc>https://ru.main.com/ru/</loc>`) {
		t.Errorf("Sitemap should contain homepage for RU subdomain.\nGot: %s", body)
	}
	// alt-en.com is a different domain (not a subdomain of main.com), so it should NOT be in sitemap
	// Each domain should have its own sitemap
	if strings.Contains(body, `<loc>https://alt-en.com/`) {
		t.Errorf("Sitemap should NOT contain different domain (alt-en.com) when requested from main.com.\nGot: %s", body)
	}
}

func TestSitemapHomepageExpansionCrossDomain(t *testing.T) {
	config := types.NewConfig()
	config.General.MultiLanguage = true
	config.General.DefaultLanguage = "en"
	config.General.NoRedirectDefaultLanguage = true // Strict URLs
	config.Hostname = "vipwank.org"
	config.LanguageDomains = map[string]string{
		"en": "vipwank.org",
		"ru": "vipwank.online", // Simulates external domain
	}
	config.General.LanguagesAvailableInSitemap = []string{"en", "ru"}
	config.Routes.TopCategories = "/"

	req, _ := http.NewRequest("GET", "/sitemap.xml?type=main", nil)
	ctx := context.WithValue(req.Context(), types.ContextKeyConfig, config)
	ctx = context.WithValue(ctx, types.ContextKeyPath, "/tmp")
	ctx = context.WithValue(ctx, types.ContextKeyHostName, "vipwank.org")
	req = req.WithContext(ctx)

	rr := httptest.NewRecorder()
	Sitemap.ServeHTTP(rr, req)
	body := rr.Body.String()
	t.Logf("Response Body: %s", body)

	// Should contain Main default host
	if !strings.Contains(body, `<loc>https://vipwank.org/</loc>`) {
		t.Errorf("Sitemap should contain homepage for vipwank.org.\nGot: %s", body)
	}

	// Should NOT contain external domain vipwank.online in <loc>
	if strings.Contains(body, `<loc>https://vipwank.online`) {
		t.Errorf("Sitemap should NOT contain external domain (vipwank.online) in <loc> when requested from vipwank.org.\nGot: %s", body)
	}
}

func TestSitemapHomepageExpansionOnSecondaryDomain(t *testing.T) {
	config := types.NewConfig()
	config.General.MultiLanguage = true
	config.General.DefaultLanguage = "en"
	config.Hostname = "vipwank.org"
	config.LanguageDomains = map[string]string{
		"en": "vipwank.org",
		"tr": "vipwank.online",
	}
	config.General.LanguagesAvailableInSitemap = []string{"en", "tr"}
	config.Routes.TopCategories = "/"

	// Requesting from vipwank.online (Secondary/Language Domain)
	req, _ := http.NewRequest("GET", "/sitemap.xml?type=main", nil)
	ctx := context.WithValue(req.Context(), types.ContextKeyConfig, config)
	ctx = context.WithValue(ctx, types.ContextKeyPath, "/tmp")
	ctx = context.WithValue(ctx, types.ContextKeyHostName, "vipwank.online") // Request Host
	req = req.WithContext(ctx)
	req.Host = "vipwank.online" // Ensure r.Host is set

	rr := httptest.NewRecorder()
	Sitemap.ServeHTTP(rr, req)
	body := rr.Body.String()

	// Should contain the secondary domain TR link
	if !strings.Contains(body, `<loc>https://vipwank.online`) {
		t.Errorf("Sitemap should contain homepage for vipwank.online when requested from vipwank.online.\nGot: %s", body)
	}

	// Should NOT contain the main domain (vipwank.org) because it is external to vipwank.online
	if strings.Contains(body, `<loc>https://vipwank.org`) {
		t.Errorf("Sitemap should NOT contain main domain (vipwank.org) when requested from vipwank.online.\nGot: %s", body)
	}
}

func TestSitemapIndexDomainFiltering(t *testing.T) {
	config := types.NewConfig()
	config.General.MultiLanguage = true
	config.General.DefaultLanguage = "en"
	config.Hostname = "totaltube.com"
	config.Sitemap.Route = "/sitemap.xml" // Ensure default route
	config.Sitemap.SearchesAmount = 100   // Enable searches sitemap
	config.LanguageDomains = map[string]string{
		"en": "totaltube.com",
		"ru": "ru.totaltube.com",
	}
	config.General.LanguagesAvailableInSitemap = []string{"en", "ru"}

	// 1. Request from main domain (en)
	req, _ := http.NewRequest("GET", "/sitemap.xml", nil)
	ctx := context.WithValue(req.Context(), types.ContextKeyConfig, config)
	ctx = context.WithValue(ctx, types.ContextKeyPath, "/tmp")
	ctx = context.WithValue(ctx, types.ContextKeyHostName, "totaltube.com")
	req = req.WithContext(ctx)

	rr := httptest.NewRecorder()
	Sitemap.ServeHTTP(rr, req)
	body := rr.Body.String()

	// Should contain EN searches
	if !strings.Contains(body, "https://totaltube.com/sitemap.xml?type=searches&amp;lang=en") {
		t.Errorf("Sitemap index should contain EN searches on EN domain.\nGot: %s", body)
	}
	// Should NOT contain RU searches (different domain)
	if strings.Contains(body, "https://ru.totaltube.com/sitemap.xml?type=searches&amp;lang=ru") {
		t.Errorf("Sitemap index should NOT contain RU searches on EN domain.\nGot: %s", body)
	}

	// 2. Request from RU domain
	reqRu, _ := http.NewRequest("GET", "/sitemap.xml", nil)
	ctxRu := context.WithValue(reqRu.Context(), types.ContextKeyConfig, config)
	ctxRu = context.WithValue(ctxRu, types.ContextKeyPath, "/tmp")
	ctxRu = context.WithValue(ctxRu, types.ContextKeyHostName, "ru.totaltube.com")
	reqRu = reqRu.WithContext(ctxRu)

	rrRu := httptest.NewRecorder()
	Sitemap.ServeHTTP(rrRu, reqRu)
	bodyRu := rrRu.Body.String()

	// Should contain RU searches
	if !strings.Contains(bodyRu, "https://ru.totaltube.com/sitemap.xml?type=searches&amp;lang=ru") {
		t.Errorf("Sitemap index should contain RU searches on RU domain.\nGot: %s", bodyRu)
	}
	// Should NOT contain EN searches
	if strings.Contains(bodyRu, "https://totaltube.com/sitemap.xml?type=searches&amp;lang=en") {
		t.Errorf("Sitemap index should NOT contain EN searches on RU domain.\nGot: %s", bodyRu)
	}
}

func TestSitemapStaticPagesIndexDisabled(t *testing.T) {
	config := types.NewConfig()
	config.Hostname = "example.test"
	config.Sitemap.Route = "/sitemap.xml"
	config.Sitemap.StaticPagesAmount = 0
	config.Routes.StaticPage = "/blog-page/{slug}"

	body := performSitemapRequest(t, config, "/sitemap.xml", "example.test")
	if strings.Contains(body, "type=static-pages") {
		t.Fatalf("sitemap index should not contain static pages when amount is 0.\nGot: %s", body)
	}
}

func TestSitemapStaticPagesIndexEnabled(t *testing.T) {
	config := types.NewConfig()
	config.Hostname = "example.test"
	config.Sitemap.Route = "/sitemap.xml"
	config.Sitemap.StaticPagesAmount = 2
	config.Sitemap.MaxLinks = 100
	config.Routes.StaticPage = "/blog-page/{slug}"

	body := performSitemapRequest(t, config, "/sitemap.xml", "example.test")
	if !strings.Contains(body, "https://example.test/sitemap.xml?type=static-pages") {
		t.Fatalf("sitemap index should contain static pages when amount is positive.\nGot: %s", body)
	}
}

func TestSitemapStaticPagesUrl(t *testing.T) {
	config := staticPagesSitemapTestConfig(t, `{"success":true,"value":{"total":1,"from":1,"to":1,"page":1,"pages":1,"items":[{"id":10,"slug":"about-us","title":"About us","dated":"2026-05-30T00:00:00Z","type":"static-page"}]}}`)

	body := performSitemapRequest(t, config, "/sitemap.xml?type=static-pages", "example.test")
	if !strings.Contains(body, "<loc>https://example.test/blog-page/about-us</loc>") {
		t.Fatalf("static page sitemap should contain about-us URL.\nGot: %s", body)
	}
	if strings.Contains(body, "type=videos") {
		t.Fatalf("static page sitemap should not include video sitemap links.\nGot: %s", body)
	}
}

func TestSitemapStaticPagesMultilingualAlternates(t *testing.T) {
	config := staticPagesSitemapTestConfig(t, `{"success":true,"value":{"total":1,"from":1,"to":1,"page":1,"pages":1,"items":[{"id":10,"slug":"about-us","title":"About us","dated":"2026-05-30T00:00:00Z","type":"static-page"}]}}`)
	config.General.MultiLanguage = true
	config.General.DefaultLanguage = "en"
	config.General.LanguagesAvailableInSitemap = []string{"en", "ru"}
	config.LanguageDomains = map[string]string{
		"en":      "example.test",
		"ru":      "ru.example.test:dedicated",
		"default": "example.test",
	}

	body := performSitemapRequest(t, config, "/sitemap.xml?type=static-pages", "example.test")
	if !strings.Contains(body, `hreflang="x-default" href="https://example.test/en/blog-page/about-us"`) {
		t.Fatalf("static page sitemap should contain x-default alternate.\nGot: %s", body)
	}
	if !strings.Contains(body, `hreflang="en" href="https://example.test/en/blog-page/about-us"`) {
		t.Fatalf("static page sitemap should contain en alternate.\nGot: %s", body)
	}
	if !strings.Contains(body, `hreflang="ru" href="https://ru.example.test/blog-page/about-us"`) {
		t.Fatalf("static page sitemap should contain ru alternate.\nGot: %s", body)
	}
}

func staticPagesSitemapTestConfig(t *testing.T, response string) *types.Config {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/static-pages" {
			t.Fatalf("expected /v1/static-pages path, got %q", r.URL.Path)
		}
		if r.URL.Query().Get("amount") != "100" {
			t.Fatalf("expected amount=100, got %q", r.URL.Query().Get("amount"))
		}
		if r.URL.Query().Get("page") != "1" {
			t.Fatalf("expected page=1, got %q", r.URL.Query().Get("page"))
		}
		if r.URL.Query().Get("sort") != "dated" {
			t.Fatalf("expected sort=dated, got %q", r.URL.Query().Get("sort"))
		}
		if r.URL.Query().Get("lang") != "en" {
			t.Fatalf("expected lang=en, got %q", r.URL.Query().Get("lang"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(response))
	}))
	t.Cleanup(server.Close)

	previousConfig := internal.Config
	internal.Config = &internal.ConfigT{
		General: internal.General{
			ApiUrl:     server.URL + "/",
			ApiSecret:  "test-secret",
			ApiTimeout: types.Duration(5 * time.Second),
		},
	}
	t.Cleanup(func() {
		internal.Config = previousConfig
	})

	config := types.NewConfig()
	config.Hostname = "example.test"
	config.General.ApiUrl = server.URL + "/"
	config.General.ApiSecret = "test-secret"
	config.General.DefaultLanguage = "en"
	config.Sitemap.Route = "/sitemap.xml"
	config.Sitemap.StaticPagesAmount = 1
	config.Sitemap.MaxLinks = 100
	config.Routes.StaticPage = "/blog-page/{slug}"

	return config
}

func performSitemapRequest(t *testing.T, config *types.Config, target string, hostName string) string {
	t.Helper()

	req, _ := http.NewRequest("GET", target, nil)
	ctx := context.WithValue(req.Context(), types.ContextKeyConfig, config)
	ctx = context.WithValue(ctx, types.ContextKeyPath, "/tmp")
	ctx = context.WithValue(ctx, types.ContextKeyHostName, hostName)
	req = req.WithContext(ctx)

	rr := httptest.NewRecorder()
	Sitemap.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("handler returned wrong status code: got %v want %v, body: %s", rr.Code, http.StatusOK, rr.Body.String())
	}
	return rr.Body.String()
}
