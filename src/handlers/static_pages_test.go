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

	"github.com/go-chi/chi/v5"

	"sersh.com/totaltube/frontend/types"
)

func newStaticPagesSite(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	templatesDir := filepath.Join(dir, "templates")
	if err := os.MkdirAll(templatesDir, 0755); err != nil {
		t.Fatal(err)
	}
	staticPagesTemplate := `{{ static_pages.Total }}|{{ total }}|{{ from }}|{{ to }}|{{ page }}|{{ pages }}{% for item in static_pages.Items %}|{{ item.Title }}{% endfor %}{% if content_item %}|content-item-alias{% endif %}{% if fetched_content %}|fetched-content-alias{% endif %}`
	if err := os.WriteFile(filepath.Join(templatesDir, "static-pages.twig"), []byte(staticPagesTemplate), 0644); err != nil {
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

func serveStaticPagesRequest(t *testing.T, config *types.Config, sitePath string, target string) *httptest.ResponseRecorder {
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
	router.Get("/blog-pages", StaticPages.ServeHTTP)
	router.Get("/blog-pages/{page}", StaticPages.ServeHTTP)

	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Host = config.Hostname
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)
	return rr
}

func TestStaticPagesHandlerPageOne(t *testing.T) {
	server, captured := newStaticPageAPI(t, `{"success":true,"value":{"total":1,"from":1,"to":1,"page":1,"pages":1,"items":[{"id":42,"slug":"about-us","title":"About Us","type":"static-page"}]}}`)
	config := newStaticPageConfig(server.URL)
	sitePath := newStaticPagesSite(t)

	rr := serveStaticPagesRequest(t, config, sitePath, "/blog-pages?nocache=1")

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, rr.Code, rr.Body.String())
	}
	if captured.path != "/v1/static-pages" {
		t.Fatalf("expected Minion static-pages URI, got %q", captured.path)
	}
	wantQuery := url.Values{"amount": []string{"20"}, "lang": []string{"en"}, "page": []string{"1"}, "sort": []string{"dated"}}
	if !reflect.DeepEqual(captured.query, wantQuery) {
		t.Fatalf("unexpected query params: want %#v, got %#v", wantQuery, captured.query)
	}
	body := rr.Body.String()
	if !strings.Contains(body, "1|1|1|1|1|1|About Us") {
		t.Fatalf("template did not receive static_pages context from static-pages template: %s", body)
	}
	if strings.Contains(body, "content-item-alias") || strings.Contains(body, "fetched-content-alias") {
		t.Fatalf("static pages handler exposed forbidden aliases: %s", body)
	}
}

func TestStaticPagesHandlerPageTwo(t *testing.T) {
	server, captured := newStaticPageAPI(t, `{"success":true,"value":{"total":3,"from":3,"to":3,"page":2,"pages":2,"items":[{"id":43,"slug":"terms","title":"Terms","type":"static-page"}]}}`)
	config := newStaticPageConfig(server.URL)
	sitePath := newStaticPagesSite(t)

	rr := serveStaticPagesRequest(t, config, sitePath, "/blog-pages/2?nocache=1")

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, rr.Code, rr.Body.String())
	}
	if gotPage := captured.query.Get("page"); gotPage != "2" {
		t.Fatalf("expected API page=2, got %q in %#v", gotPage, captured.query)
	}
	if !strings.Contains(rr.Body.String(), "3|3|3|3|2|2|Terms") {
		t.Fatalf("template did not receive page 2 pagination context: %s", rr.Body.String())
	}
}

func TestStaticPagesHandlerQueryParams(t *testing.T) {
	server, captured := newStaticPageAPI(t, `{"success":true,"value":{"total":1,"from":1,"to":1,"page":1,"pages":1,"items":[{"id":44,"slug":"about","title":"About","type":"static-page"}]}}`)
	config := newStaticPageConfig(server.URL)
	sitePath := newStaticPagesSite(t)

	rr := serveStaticPagesRequest(t, config, sitePath, "/blog-pages?q=about&sort=dated&nocache=1")

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, rr.Code, rr.Body.String())
	}
	wantQuery := url.Values{"amount": []string{"20"}, "lang": []string{"en"}, "page": []string{"1"}, "search_query": []string{"about"}, "sort": []string{"dated"}}
	if !reflect.DeepEqual(captured.query, wantQuery) {
		t.Fatalf("unexpected query params: want %#v, got %#v", wantQuery, captured.query)
	}
}

func TestStaticPagesHandlerEmptyPageRedirectsToPageOne(t *testing.T) {
	server, _ := newStaticPageAPI(t, `{"success":true,"value":{"total":0,"from":0,"to":0,"page":2,"pages":0,"items":[]}}`)
	config := newStaticPageConfig(server.URL)
	sitePath := newStaticPagesSite(t)

	rr := serveStaticPagesRequest(t, config, sitePath, "/blog-pages/2?nocache=1")

	if rr.Code != http.StatusMovedPermanently {
		t.Fatalf("expected status %d, got %d: %s", http.StatusMovedPermanently, rr.Code, rr.Body.String())
	}
	if location := rr.Header().Get("Location"); location != "/blog-pages" {
		t.Fatalf("expected redirect to /blog-pages, got %q", location)
	}
}
