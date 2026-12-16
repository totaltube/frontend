package handlers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"sersh.com/totaltube/frontend/types"
)

type modelNoindexAPIProbe struct {
	modelCalls   int
	contentCalls int
	contentQuery url.Values
}

func newModelNoindexAPI(t *testing.T, modelBody, contentBody string) (*httptest.Server, *modelNoindexAPIProbe) {
	t.Helper()
	probe := &modelNoindexAPIProbe{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/model":
			probe.modelCalls++
			_, _ = w.Write([]byte(modelBody))
		case "/v1/content":
			probe.contentCalls++
			probe.contentQuery = r.URL.Query()
			_, _ = w.Write([]byte(contentBody))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server, probe
}

func newModelNoindexSite(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	templatesDir := filepath.Join(dir, "templates")
	if err := os.MkdirAll(templatesDir, 0755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"model.twig": `{{ model.Title }}|{{ content.Total }}`,
		"404.twig":   `404 {{ error }}`,
		"500.twig":   `500 {{ error }}`,
	} {
		if err := os.WriteFile(filepath.Join(templatesDir, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func modelNoindexConfig(t *testing.T, serverURL, hostname string, minContent *int) *types.Config {
	t.Helper()
	config := newStaticPageConfig(serverURL)
	config.Hostname = hostname
	config.General.DefaultLanguage = "en"
	config.General.ModelResultsPerPage = 10
	config.General.ModelsMinContent = minContent
	return config
}

func modelInfoBody(slug string) string {
	return fmt.Sprintf(`{"success":true,"value":{"id":1,"slug":%q,"title":"Model","total":999}}`, slug)
}

func modelContentBody(modelTotal *int64, filteredTotal int64) string {
	if modelTotal == nil {
		return fmt.Sprintf(`{"success":true,"value":{"total":%d,"items":[]}}`, filteredTotal)
	}
	return fmt.Sprintf(`{"success":true,"value":{"total":%d,"model_total":%d,"items":[]}}`, filteredTotal, *modelTotal)
}

func serveModelNoindexRequest(t *testing.T, config *types.Config, sitePath, target string, existingRobots ...string) *httptest.ResponseRecorder {
	t.Helper()
	router := chi.NewRouter()
	router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, value := range existingRobots {
				w.Header().Add("X-Robots-Tag", value)
			}
			ctx := context.WithValue(r.Context(), types.ContextKeyConfig, config)
			ctx = context.WithValue(ctx, types.ContextKeyPath, sitePath)
			ctx = context.WithValue(ctx, types.ContextKeyHostName, config.Hostname)
			ctx = context.WithValue(ctx, types.ContextKeyLang, "en")
			ctx = context.WithValue(ctx, types.ContextKeyIp, "127.0.0.1")
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	})
	router.Get("/model/{slug}", Model.ServeHTTP)

	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Host = config.Hostname
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)
	return rr
}

func TestModelNoindexUsesUnfilteredModelTotal(t *testing.T) {
	intPtr := func(v int) *int { return &v }
	int64Ptr := func(v int64) *int64 { return &v }

	for i, test := range []struct {
		name          string
		minContent    int
		modelTotal    *int64
		filteredTotal int64
		targetQuery   string
		wantNoindex   bool
	}{
		{
			name:          "known below threshold",
			minContent:    10,
			modelTotal:    int64Ptr(5),
			filteredTotal: 500,
			wantNoindex:   true,
		},
		{
			name:          "known equal to threshold",
			minContent:    10,
			modelTotal:    int64Ptr(10),
			filteredTotal: 1,
		},
		{
			name:          "known above threshold",
			minContent:    10,
			modelTotal:    int64Ptr(11),
			filteredTotal: 1,
		},
		{
			name:          "unknown count is indexable",
			minContent:    10,
			modelTotal:    nil,
			filteredTotal: 1,
		},
		{
			name:          "disabled threshold is indexable",
			minContent:    0,
			modelTotal:    int64Ptr(0),
			filteredTotal: 1,
		},
		{
			name:          "filtered total below threshold does not trigger",
			minContent:    10,
			modelTotal:    int64Ptr(50),
			filteredTotal: 1,
		},
		{
			name:          "filtered total above threshold does not mask",
			minContent:    10,
			modelTotal:    int64Ptr(5),
			filteredTotal: 1000,
			targetQuery:   "?category=action&duration_from=120",
			wantNoindex:   true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			slug := fmt.Sprintf("noindex-model-%d", i)
			server, probe := newModelNoindexAPI(t, modelInfoBody(slug), modelContentBody(test.modelTotal, test.filteredTotal))
			config := modelNoindexConfig(t, server.URL, fmt.Sprintf("noindex-%d.test", i), intPtr(test.minContent))
			sitePath := newModelNoindexSite(t)

			target := "/model/" + slug + "?nocache=1"
			if test.targetQuery != "" {
				target = "/model/" + slug + test.targetQuery + "&nocache=1"
			}
			rr := serveModelNoindexRequest(t, config, sitePath, target)
			if rr.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", rr.Code, rr.Body.String())
			}
			gotRobots := rr.Header().Get("X-Robots-Tag")
			if test.wantNoindex && gotRobots != "noindex, follow" {
				t.Fatalf("X-Robots-Tag = %q, want noindex, follow", gotRobots)
			}
			if !test.wantNoindex && gotRobots != "" {
				t.Fatalf("X-Robots-Tag = %q, want empty", gotRobots)
			}
			if test.targetQuery != "" {
				if got := probe.contentQuery.Get("category_slug"); got != "action" {
					t.Fatalf("content request lost category filter: %q", probe.contentQuery.Encode())
				}
				if got := probe.contentQuery.Get("duration_gte"); got != "120" {
					t.Fatalf("content request lost duration filter: %q", probe.contentQuery.Encode())
				}
			}
		})
	}
}

func robotsDirectives(values []string) map[string]int {
	directives := make(map[string]int)
	for _, value := range values {
		for _, directive := range strings.Split(value, ",") {
			directive = strings.ToLower(strings.TrimSpace(directive))
			if directive != "" {
				directives[directive]++
			}
		}
	}
	return directives
}

func TestModelNoindexPreservesExistingRobotsDirectives(t *testing.T) {
	intPtr := func(v int) *int { return &v }

	for i, test := range []struct {
		name     string
		existing []string
		want     []string
	}{
		{
			name:     "combined nofollow and noarchive",
			existing: []string{"nofollow, noarchive"},
			want:     []string{"nofollow", "noarchive", "noindex"},
		},
		{
			name:     "multiple header values",
			existing: []string{"nofollow", "noarchive"},
			want:     []string{"nofollow", "noarchive", "noindex"},
		},
		{
			name:     "existing noindex is not duplicated",
			existing: []string{"noindex", "nofollow"},
			want:     []string{"nofollow", "noindex"},
		},
		{
			name:     "scoped noindex does not cover other crawlers",
			existing: []string{"googlebot: noindex"},
			want:     []string{"googlebot: noindex", "noindex"},
		},
		{
			name:     "scoped directives are preserved alongside unscoped noindex",
			existing: []string{"googlebot: nofollow"},
			want:     []string{"googlebot: nofollow", "noindex"},
		},
		{
			name:     "scoped noarchive does not hide unscoped noindex",
			existing: []string{"googlebot: noarchive"},
			want:     []string{"googlebot: noarchive", "noindex"},
		},
		{
			name:     "unscoped noindex in mixed value is not duplicated",
			existing: []string{"noindex, googlebot: noarchive"},
			want:     []string{"noindex", "googlebot: noarchive"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			slug := fmt.Sprintf("existing-robots-%d", i)
			modelTotal := int64(5)
			server, _ := newModelNoindexAPI(t, modelInfoBody(slug), modelContentBody(&modelTotal, 500))
			config := modelNoindexConfig(t, server.URL, fmt.Sprintf("existing-robots-%d.test", i), intPtr(10))
			sitePath := newModelNoindexSite(t)

			rr := serveModelNoindexRequest(t, config, sitePath, "/model/"+slug+"?nocache=1", test.existing...)
			if rr.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", rr.Code, rr.Body.String())
			}
			directives := robotsDirectives(rr.Header().Values("X-Robots-Tag"))
			for _, want := range test.want {
				if directives[want] == 0 {
					t.Fatalf("X-Robots-Tag directives = %v, missing %q", directives, want)
				}
			}
			if directives["follow"] != 0 {
				t.Fatalf("X-Robots-Tag directives = %v, must not inject follow", directives)
			}
			if directives["noindex"] != 1 {
				t.Fatalf("X-Robots-Tag directives = %v, want exactly one noindex", directives)
			}
		})
	}
}

func TestModelNoindexRunsOnCachedHTMLHits(t *testing.T) {
	minContent := 10
	modelTotal := int64(5)
	slug := "cached-noindex-model"
	server, probe := newModelNoindexAPI(t, modelInfoBody(slug), modelContentBody(&modelTotal, 500))
	config := modelNoindexConfig(t, server.URL, "noindex-cache.test", &minContent)
	cacheTtl := types.Duration(time.Minute)
	config.CacheTimeouts.Model = &cacheTtl
	sitePath := newModelNoindexSite(t)

	first := serveModelNoindexRequest(t, config, sitePath, "/model/"+slug)
	if first.Code != http.StatusOK {
		t.Fatalf("first request status = %d, want 200: %s", first.Code, first.Body.String())
	}
	if got := first.Header().Get("X-Robots-Tag"); got != "noindex, follow" {
		t.Fatalf("first request X-Robots-Tag = %q, want noindex, follow", got)
	}
	if probe.contentCalls != 1 {
		t.Fatalf("first request content API calls = %d, want 1", probe.contentCalls)
	}

	second := serveModelNoindexRequest(t, config, sitePath, "/model/"+slug)
	if second.Code != http.StatusOK {
		t.Fatalf("second request status = %d, want 200: %s", second.Code, second.Body.String())
	}
	if got := second.Header().Get("X-Robots-Tag"); got != "noindex, follow" {
		t.Fatalf("cached request X-Robots-Tag = %q, want noindex, follow", got)
	}
	if probe.contentCalls != 1 {
		t.Fatalf("cached request called content API again: calls = %d, want 1", probe.contentCalls)
	}
}

func TestModelTemplateUsesRepairedSiteTotal(t *testing.T) {
	minimum := 5
	total := int64(0)
	server, _ := newModelNoindexAPI(t, modelInfoBody("repaired"), modelContentBody(&total, 42))
	config := modelNoindexConfig(t, server.URL, "model-repaired-total.test", &minimum)
	path := newModelNoindexSite(t)
	if err := os.WriteFile(filepath.Join(path, "templates", "model.twig"), []byte(`{{ model.Total }}|{% if model_nofollow(model.SiteTotal) %}nofollow{% endif %}|{{ content.Total }}`), 0644); err != nil {
		t.Fatal(err)
	}
	response := serveModelNoindexRequest(t, config, path, "http://model-repaired-total.test/model/repaired?nocache=true")
	if response.Code != http.StatusOK || response.Body.String() != "0|nofollow|42" {
		t.Fatalf("status=%d body=%q", response.Code, response.Body.String())
	}
}
