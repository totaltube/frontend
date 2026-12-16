package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"sersh.com/totaltube/frontend/types"
)

func serveContentGoneRequest(config *types.Config, sitePath, target string, handler http.Handler) *httptest.ResponseRecorder {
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
	router.Handle("/content/{slug}", handler)
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Host = config.Hostname
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)
	return rr
}

func TestContentGoneHandlers(t *testing.T) {
	for _, entrypoint := range []struct {
		name    string
		handler http.Handler
		embed   bool
	}{
		{"content", ContentItem, false},
		{"fake-player", FakePlayer, false},
		{"embed", VideoEmbed, true},
		{"redirect", RedirectToContentItem, false},
	} {
		t.Run(entrypoint.name, func(t *testing.T) {
			for _, test := range []struct {
				name string
				body string
				code int
			}{
				{"gone", `{"success":false,"value":"content not found","deleted":{"site_id":1,"content_id":42,"slug":"removed","reason":"manual","tags":[]}}`, http.StatusGone},
				{"unknown", `{"success":false,"value":"content not found"}`, http.StatusNotFound},
				{"failure", `{"success":false,"value":"database unavailable"}`, http.StatusInternalServerError},
			} {
				t.Run(test.name, func(t *testing.T) {
					server, captured := newStaticPageAPI(t, test.body)
					config := newStaticPageConfig(server.URL)
					config.Hostname = entrypoint.name + "-" + test.name + ".test"
					sitePath := newStaticPageSite(t)
					for attempt := range 2 {
						rr := serveContentGoneRequest(config, sitePath, "/content/removed?slug=removed", entrypoint.handler)
						if rr.Code != test.code {
							t.Fatalf("attempt %d: got status %d, want %d: %s", attempt, rr.Code, test.code, rr.Body.String())
						}
						if test.code == http.StatusGone || (test.code == http.StatusNotFound && !entrypoint.embed) {
							if !strings.Contains(rr.Body.String(), "404 Page not found") {
								t.Fatalf("expected existing 404.twig body, got %q", rr.Body.String())
							}
						} else if test.code == http.StatusNotFound && rr.Body.String() != "content not found" {
							t.Fatalf("unknown embed fallback changed: %q", rr.Body.String())
						}
					}
					if captured.path != "/v1/content-item" || captured.calls != 2 {
						t.Fatalf("unexpected upstream requests: path=%q calls=%d", captured.path, captured.calls)
					}
				})
			}
		})
	}
}
