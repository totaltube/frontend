package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

func TestMain(m *testing.M) {
	dbPath, err := os.MkdirTemp("", "static_page_handler_db")
	if err != nil {
		panic(err)
	}
	previousConfig := internal.Config
	internal.InitLanguages([]types.Language{
		{Id: "en", Locale: "en_US", Name: "English"},
		{Id: "ru", Locale: "ru_RU", Name: "Russian"},
		{Id: "de", Locale: "de_DE", Name: "German"},
		{Id: "tr", Locale: "tr_TR", Name: "Turkish"},
	})
	internal.Config = &internal.ConfigT{
		General: internal.General{
			ApiSecret:             "test-secret",
			ApiTimeout:            types.Duration(5 * time.Second),
			RecreateWorkers:       1,
			InnerRecreateWorkers:  1,
			BadgerReadConcurrency: 4,
			MaxInflightRequests:   10,
			FrameAncestors:        []string{"*"},
			MaxCommentsPerHour:    120,
		},
		Database: internal.Database{
			Path:            dbPath,
			LowMemory:       true,
			Engine:          "badger",
			SyncWrites:      false,
			DetectConflicts: false,
		},
		CacheTimeouts: internal.CacheTimeouts{
			ContentItem: types.Duration(time.Minute),
		},
		Translations: make(map[string]map[string]string),
	}
	db.InitDB()
	code := m.Run()
	db.BeforeClose()
	internal.Config = previousConfig
	_ = os.RemoveAll(dbPath)
	os.Exit(code)
}

type staticPageAPIRequest struct {
	path  string
	query url.Values
	calls int
}

func newStaticPageAPI(t *testing.T, body string) (*httptest.Server, *staticPageAPIRequest) {
	t.Helper()
	captured := &staticPageAPIRequest{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured.calls++
		captured.path = r.URL.Path
		captured.query = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server, captured
}

func newStaticPageSite(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	templatesDir := filepath.Join(dir, "templates")
	if err := os.MkdirAll(templatesDir, 0755); err != nil {
		t.Fatal(err)
	}
	staticPageTemplate := `{{ static_page.Title }}|{{ params.slug }}|{{ params.id }}{% if content_item %}|content-item-alias{% endif %}`
	if err := os.WriteFile(filepath.Join(templatesDir, "static-page.twig"), []byte(staticPageTemplate), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(templatesDir, "404.twig"), []byte(`404 {{ error }}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(templatesDir, "500.twig"), []byte(`500 {{ error }}`), 0644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func newStaticPageConfig(serverURL string) *types.Config {
	config := types.NewConfig()
	config.Hostname = "example.test"
	config.General.ApiUrl = serverURL + "/"
	config.General.ApiSecret = "test-secret"
	config.General.DefaultLanguage = "en"
	config.General.MinifyHtml = false
	return config
}

func serveStaticPageRequest(t *testing.T, config *types.Config, sitePath string, target string) *httptest.ResponseRecorder {
	t.Helper()
	router := chi.NewRouter()
	router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), types.ContextKeyConfig, config)
			ctx = context.WithValue(ctx, types.ContextKeyPath, sitePath)
			ctx = context.WithValue(ctx, types.ContextKeyHostName, config.Hostname)
			ctx = context.WithValue(ctx, types.ContextKeyLang, "en")
			ctx = context.WithValue(ctx, types.ContextKeyIp, "127.0.0.1")
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	})
	router.Get("/blog-page/{slug}", StaticPage.ServeHTTP)

	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Host = config.Hostname
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)
	return rr
}

func TestStaticPageHandlerSuccessBySlug(t *testing.T) {
	server, captured := newStaticPageAPI(t, `{"success":true,"value":{"id":42,"slug":"about-us","title":"About Us","type":"static-page"}}`)
	config := newStaticPageConfig(server.URL)
	sitePath := newStaticPageSite(t)

	rr := serveStaticPageRequest(t, config, sitePath, "/blog-page/about-us?nocache=1")

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, rr.Code, rr.Body.String())
	}
	if captured.path != "/v1/static-page" {
		t.Fatalf("expected Minion static-page URI, got %q", captured.path)
	}
	wantQuery := url.Values{"additional_languages": []string{"ru,de,tr"}, "lang": []string{"en"}, "slug": []string{"about-us"}}
	if !reflect.DeepEqual(captured.query, wantQuery) {
		t.Fatalf("unexpected query params: want %#v, got %#v", wantQuery, captured.query)
	}
	body := rr.Body.String()
	if !strings.Contains(body, "About Us|about-us|42") {
		t.Fatalf("template did not receive static_page context: %s", body)
	}
	if strings.Contains(body, "content-item-alias") {
		t.Fatalf("static page handler exposed forbidden content_item alias: %s", body)
	}
}

func TestStaticPageHandlerWrongType(t *testing.T) {
	server, _ := newStaticPageAPI(t, `{"success":true,"value":{"id":43,"slug":"video-page","title":"Video Page","type":"video"}}`)
	config := newStaticPageConfig(server.URL)
	sitePath := newStaticPageSite(t)

	rr := serveStaticPageRequest(t, config, sitePath, "/blog-page/video-page?nocache=1")

	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected status %d, got %d: %s", http.StatusNotFound, rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "static page not found") {
		t.Fatalf("expected static page not found body, got: %s", rr.Body.String())
	}
}

func TestStaticPageHandlerNotFound(t *testing.T) {
	server, _ := newStaticPageAPI(t, `{"success":true,"value":null}`)
	config := newStaticPageConfig(server.URL)
	sitePath := newStaticPageSite(t)

	rr := serveStaticPageRequest(t, config, sitePath, "/blog-page/missing?nocache=1")

	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected status %d, got %d: %s", http.StatusNotFound, rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "static page not found") {
		t.Fatalf("expected static page not found body, got: %s", rr.Body.String())
	}
}

func TestStaticPageHandlerSlugMismatchRedirect(t *testing.T) {
	server, _ := newStaticPageAPI(t, `{"success":true,"value":{"id":44,"slug":"new-about","title":"About Us","type":"static-page"}}`)
	config := newStaticPageConfig(server.URL)
	sitePath := newStaticPageSite(t)

	rr := serveStaticPageRequest(t, config, sitePath, "/blog-page/old-about?nocache=1")

	if rr.Code != http.StatusMovedPermanently {
		t.Fatalf("expected status %d, got %d: %s", http.StatusMovedPermanently, rr.Code, rr.Body.String())
	}
	if location := rr.Header().Get("Location"); location != "/blog-page/new-about" {
		t.Fatalf("expected redirect to /blog-page/new-about, got %q", location)
	}
}
