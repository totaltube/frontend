package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

func setupDedicatedLanguageRedirectTest(t *testing.T) *types.Config {
	t.Helper()
	previousConfig := internal.Config
	previousLangCookie := ""
	if previousConfig != nil {
		previousLangCookie = previousConfig.General.LangCookie
		previousConfig.General.LangCookie = "lang"
	} else {
		internal.Config = &internal.ConfigT{General: internal.General{LangCookie: "lang"}}
	}
	internal.InitLanguages([]types.Language{
		{Id: "en", Name: "English", Locale: "en_US"},
		{Id: "ru", Name: "Russian", Locale: "ru_RU"},
		{Id: "de", Name: "German", Locale: "de_DE"},
		{Id: "tr", Name: "Turkish", Locale: "tr_TR"},
	})
	t.Cleanup(func() {
		if previousConfig != nil {
			previousConfig.General.LangCookie = previousLangCookie
		}
		internal.Config = previousConfig
		internal.InitLanguages([]types.Language{
			{Id: "en", Name: "English", Locale: "en_US"},
			{Id: "ru", Name: "Russian", Locale: "ru_RU"},
			{Id: "de", Name: "German", Locale: "de_DE"},
			{Id: "tr", Name: "Turkish", Locale: "tr_TR"},
		})
	})

	config := types.NewConfig()
	config.General.MultiLanguage = true
	config.General.DefaultLanguage = "en"
	config.LanguageDomains = map[string]string{
		"default": "https://example.com",
		"tr":      "https://tr.example.com:dedicated",
	}
	return config
}

func TestLangHandlersRedirectsDedicatedLanguageToRoot(t *testing.T) {
	config := setupDedicatedLanguageRedirectTest(t)

	router := chi.NewRouter()
	router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r = r.WithContext(context.WithValue(r.Context(), types.ContextKeyConfig, config))
			next.ServeHTTP(w, r)
		})
	})
	LangHandlers(router, config.Routes.TopCategories, config, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "https://example.com/tr", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMovedPermanently)
	}
	if location := rec.Header().Get("Location"); location != "https://tr.example.com/" {
		t.Fatalf("Location = %q, want %q", location, "https://tr.example.com/")
	}
}

func TestLangHandlersRedirectsDedicatedLanguageSubpathWithoutPrefix(t *testing.T) {
	config := setupDedicatedLanguageRedirectTest(t)

	router := chi.NewRouter()
	router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r = r.WithContext(context.WithValue(r.Context(), types.ContextKeyConfig, config))
			next.ServeHTTP(w, r)
		})
	})
	LangHandlers(router, config.Routes.Popular, config, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "https://example.com/tr/best?page=2", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMovedPermanently)
	}
	if location := rec.Header().Get("Location"); location != "https://tr.example.com/best?page=2" {
		t.Fatalf("Location = %q, want %q", location, "https://tr.example.com/best?page=2")
	}
}

func TestLangHandlersExplicitLanguageBeatsCookie(t *testing.T) {
	config := setupDedicatedLanguageRedirectTest(t)

	router := chi.NewRouter()
	router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r = r.WithContext(context.WithValue(r.Context(), types.ContextKeyConfig, config))
			next.ServeHTTP(w, r)
		})
	})
	LangHandlers(router, config.Routes.TopCategories, config, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "https://example.com/tr", nil)
	req.AddCookie(&http.Cookie{Name: "lang", Value: "en"})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMovedPermanently)
	}
	if location := rec.Header().Get("Location"); location != "https://tr.example.com/" {
		t.Fatalf("Location = %q, want %q", location, "https://tr.example.com/")
	}
}

func TestLangHandlersDedicatedRedirectUsesRequestConfig(t *testing.T) {
	staleConfig := setupDedicatedLanguageRedirectTest(t)
	staleConfig.LanguageDomains["tr"] = "https://old-tr.example.com:dedicated"

	requestConfig := types.NewConfig()
	requestConfig.General.MultiLanguage = true
	requestConfig.General.DefaultLanguage = "en"
	requestConfig.LanguageDomains = map[string]string{
		"default": "https://example.com",
		"tr":      "https://tr.example.com:dedicated",
	}

	router := chi.NewRouter()
	router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r = r.WithContext(context.WithValue(r.Context(), types.ContextKeyConfig, requestConfig))
			next.ServeHTTP(w, r)
		})
	})
	LangHandlers(router, staleConfig.Routes.TopCategories, staleConfig, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "https://example.com/tr", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMovedPermanently)
	}
	if location := rec.Header().Get("Location"); location != "https://tr.example.com/" {
		t.Fatalf("Location = %q, want %q", location, "https://tr.example.com/")
	}
}

func TestLangHandlersCustomMultilangRouteTemplateDoesNotRedirectDirectRoute(t *testing.T) {
	config := setupDedicatedLanguageRedirectTest(t)
	config.Routes.Custom = map[string]string{
		"video":           "/vid-vc9xtwtlw/{path}/{file}",
		"video_multilang": "{route}",
	}

	router := chi.NewRouter()
	router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r = r.WithContext(context.WithValue(r.Context(), types.ContextKeyConfig, config))
			next.ServeHTTP(w, r)
		})
	})
	LangHandlers(router, config.Routes.Custom["video"], config, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if lang, _ := r.Context().Value(types.ContextKeyLang).(string); lang != "ru" {
			t.Fatalf("lang = %q, want %q", lang, "ru")
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	req := httptest.NewRequest(http.MethodGet, "https://example.com/vid-vc9xtwtlw/path/file.mp4", nil)
	req.Header.Set("Accept-Language", "ru")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; Location = %q", rec.Code, http.StatusNoContent, rec.Header().Get("Location"))
	}
}
