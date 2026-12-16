package handlers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flosch/pongo2/v6"

	"sersh.com/totaltube/frontend/site"
	"sersh.com/totaltube/frontend/types"
)

type modelFooterProbe struct {
	mu        sync.Mutex
	minTotals []string
}

func (p *modelFooterProbe) add(minTotal string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.minTotals = append(p.minTotals, minTotal)
}

func (p *modelFooterProbe) values() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.minTotals...)
}

// A rendered page embeds the footer models fetch. The effective model
// threshold is part of the rendered HTML cache key, so a site config reload
// (including a change to zero) must not serve a page rendered under the old
// threshold. The same test also proves the models fetch data cache is
// threshold-versioned.
func TestParseTemplateModelFooterCacheHonorsThresholdReload(t *testing.T) {
	initStaticPageTemplatePongo()

	oldBody := `{"success":true,"value":{"total":1,"from":1,"to":1,"page":1,"pages":1,"items":[{"id":1,"slug":"old-model","title":"Old Model"}]}}`
	newBody := `{"success":true,"value":{"total":1,"from":1,"to":1,"page":1,"pages":1,"items":[{"id":2,"slug":"new-model","title":"New Model"}]}}`
	probe := &modelFooterProbe{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models-list" {
			http.NotFound(w, r)
			return
		}
		minTotal := r.URL.Query().Get("min_total")
		probe.add(minTotal)
		w.Header().Set("Content-Type", "application/json")
		if minTotal == "" {
			_, _ = w.Write([]byte(newBody))
			return
		}
		_, _ = w.Write([]byte(oldBody))
	}))
	t.Cleanup(server.Close)

	config := newStaticPageConfig(server.URL)
	config.Hostname = peekerHost("model-footer-cache") + ".test"
	threshold := 30
	config.General.ModelsMinContent = &threshold

	sitePath := t.TempDir()
	templatesDir := filepath.Join(sitePath, "templates")
	if err := os.MkdirAll(templatesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	template := `{% fetch "models", amount=5, page=1, sort="popular", cache=300 %}{% for item in models.Items %}{{ item.Title }}|{% endfor %}{% endfetch %}`
	if err := os.WriteFile(filepath.Join(templatesDir, "category.twig"), []byte(template), 0o644); err != nil {
		t.Fatal(err)
	}

	customContext := pongo2.Context{
		"config":        config,
		"host":          config.Hostname,
		"lang":          &types.Language{Id: "en"},
		"nocache":       false,
		"country_group": types.CountryGroup{},
	}
	req := httptest.NewRequest(http.MethodGet, "http://"+config.Hostname+"/category", nil)
	ctx := context.WithValue(req.Context(), types.ContextKeyConfig, config)
	ctx = context.WithValue(ctx, types.ContextKeyPath, sitePath)
	ctx = context.WithValue(ctx, types.ContextKeyHostName, config.Hostname)
	ctx = context.WithValue(ctx, types.ContextKeyLang, "en")
	ctx = context.WithValue(ctx, types.ContextKeyIp, "127.0.0.1")
	req = req.WithContext(ctx)

	cacheKey := "category:" + config.Hostname + ":page:1"
	render := func() string {
		t.Helper()
		rr := httptest.NewRecorder()
		parsed, err := site.ParseTemplate("category", sitePath, config, customContext, false, cacheKey, time.Hour,
			func() (pongo2.Context, error) {
				return pongo2.Context{"page_title": fmt.Sprintf("threshold-%d", threshold)}, nil
			}, rr, req)
		if err != nil {
			t.Fatalf("render: %v", err)
		}
		return string(parsed)
	}

	first := render()
	if !strings.Contains(first, "Old Model") || strings.Contains(first, "New Model") {
		t.Fatalf("first render must use the thresholded model list, got %q", first)
	}
	if got := probe.values(); len(got) != 1 || got[0] != "30" {
		t.Fatalf("first render min_total calls = %#v, want [30]", got)
	}

	// Warm HTML and fetch caches: same threshold must not touch the API.
	second := render()
	if !strings.Contains(second, "Old Model") || strings.Contains(second, "New Model") {
		t.Fatalf("warm render must reuse the thresholded footer, got %q", second)
	}
	if got := probe.values(); len(got) != 1 {
		t.Fatalf("warm render called the API again: %#v", got)
	}

	// Simulate a hot-reloaded site config: explicit 0 disables the threshold.
	threshold = 0
	third := render()
	if !strings.Contains(third, "New Model") || strings.Contains(third, "Old Model") {
		t.Fatalf("render after threshold reload must refetch models, got %q", third)
	}
	if got := probe.values(); len(got) != 2 || got[1] != "" {
		t.Fatalf("after threshold reload min_total calls = %#v, want [30 ]", got)
	}

	fourth := render()
	if !strings.Contains(fourth, "New Model") || strings.Contains(fourth, "Old Model") {
		t.Fatalf("warm render after reload must reuse the unthresholded footer, got %q", fourth)
	}
	if got := probe.values(); len(got) != 2 {
		t.Fatalf("warm render after reload called the API again: %#v", got)
	}
}
