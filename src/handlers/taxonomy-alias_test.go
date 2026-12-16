package handlers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

func TestTaxonomyGlobalAliasRedirectWithLanguageMetadata(t *testing.T) {
	oldTimeout := internal.Config.General.ApiTimeout
	internal.Config.General.ApiTimeout = types.Duration(10 * time.Second)
	defer func() { internal.Config.General.ApiTimeout = oldTimeout }()
	for _, override := range []struct{ name, slug, base string }{{"unaffected-language", "canonical", "canonical"}, {"common-override", "site", "site"}, {"language-override", "russian", "site"}} {
		t.Run(override.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"success":true,"value":{"id":7,"slug":%q,"base_slug":%q,"language_slugs":{"ru":"russian"}}}`, override.slug, override.base)
			}))
			defer upstream.Close()
			config := &types.Config{General: types.ConfigGeneral{ApiUrl: upstream.URL + "/"}, Routes: types.ConfigRoutes{Category: "/categories/{slug}/", Model: "/models/{slug}/", Channel: "/channels/{slug}/"}, Params: types.ConfigParams{CategorySlug: "category_slug", ModelSlug: "model_slug", ChannelSlug: "channel_slug"}}
			for _, tc := range []struct {
				name, param, path string
				handler           http.Handler
			}{{"category", "category_slug", "categories", Category}, {"model", "model_slug", "models", Model}, {"channel", "channel_slug", "channels", Channel}} {
				t.Run(tc.name, func(t *testing.T) {
					req := httptest.NewRequest(http.MethodGet, "http://example.com/?"+tc.param+"=legacy", nil)
					ctx := context.WithValue(req.Context(), types.ContextKeyPath, "")
					ctx = context.WithValue(ctx, types.ContextKeyConfig, config)
					ctx = context.WithValue(ctx, types.ContextKeyHostName, "example.com")
					ctx = context.WithValue(ctx, types.ContextKeyLang, "en")
					ctx = context.WithValue(ctx, types.ContextKeyIp, "127.0.0.1")
					rec := httptest.NewRecorder()
					tc.handler.ServeHTTP(rec, req.WithContext(ctx))
					want := "/" + tc.path + "/" + override.slug + "/"
					if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != want {
						t.Fatalf("status=%d location=%q want=%q", rec.Code, rec.Header().Get("Location"), want)
					}
				})
			}
		})
	}
}
