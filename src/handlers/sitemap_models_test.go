package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"sersh.com/totaltube/frontend/types"
)

type sitemapModelsProbe struct {
	query url.Values
	calls int
}

type sitemapModelItem struct {
	Id    int    `json:"id"`
	Slug  string `json:"slug"`
	Title string `json:"title"`
}

type sitemapModelsPayload struct {
	Total int                `json:"total"`
	From  int                `json:"from"`
	To    int                `json:"to"`
	Page  int                `json:"page"`
	Pages int                `json:"pages"`
	Items []sitemapModelItem `json:"items"`
}

func newSitemapModelsAPI(t *testing.T, models int) (*httptest.Server, *sitemapModelsProbe) {
	t.Helper()
	probe := &sitemapModelsProbe{}
	items := make([]sitemapModelItem, models)
	for i := range items {
		items[i] = sitemapModelItem{Id: i + 1, Slug: fmt.Sprintf("model-%d", i), Title: fmt.Sprintf("Model %d", i)}
	}
	body, err := json.Marshal(map[string]any{
		"success": true,
		"value": sitemapModelsPayload{
			Total: models,
			From:  0,
			To:    models - 1,
			Page:  1,
			Pages: 1,
			Items: items,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models-list" {
			t.Errorf("unexpected API path %q", r.URL.Path)
		}
		probe.calls++
		probe.query = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	return server, probe
}

func sitemapModelsTestConfig(serverURL, hostname string, siteMinContent *int) *types.Config {
	config := types.NewConfig()
	config.Hostname = hostname
	config.General.ApiUrl = serverURL + "/"
	config.General.ApiSecret = "test-secret"
	config.General.DefaultLanguage = "en"
	config.General.ModelsMinContent = siteMinContent
	config.Sitemap.MaxLinks = 100
	config.Sitemap.ModelsAmount = 300
	config.Sitemap.CategoriesAmount = 0
	config.Sitemap.ChannelsAmount = 0
	config.Sitemap.SearchesAmount = 0
	config.Sitemap.LastVideosAmount = 0
	config.Sitemap.StaticPagesAmount = 0
	config.Routes.Model = "/model/{slug}"
	return config
}

func TestSitemapModelsUsesFilteredCounts(t *testing.T) {
	minContent := 10
	server, probe := newSitemapModelsAPI(t, 120)
	config := sitemapModelsTestConfig(server.URL, "sitemap-filtered.test", &minContent)

	index := performSitemapRequest(t, config, "/sitemap.xml", config.Hostname)
	if got := strings.Count(index, "type=models"); got != 2 {
		t.Fatalf("sitemap index models entries = %d, want 2: %s", got, index)
	}
	if strings.Contains(index, "type=models&page=3") {
		t.Fatalf("sitemap index advertises empty page 3: %s", index)
	}
	if got := probe.query.Get("min_total"); got != "10" {
		t.Fatalf("models-list min_total = %q, want 10", got)
	}

	first := performSitemapRequest(t, config, "/sitemap.xml?type=models&page=1", config.Hostname)
	if got := strings.Count(first, "<loc>"); got != 100 {
		t.Fatalf("first models sitemap locs = %d, want 100", got)
	}
	second := performSitemapRequest(t, config, "/sitemap.xml?type=models&page=2", config.Hostname)
	if got := strings.Count(second, "<loc>"); got != 20 {
		t.Fatalf("second models sitemap locs = %d, want 20", got)
	}
	third := performSitemapRequest(t, config, "/sitemap.xml?type=models&page=3", config.Hostname)
	if got := strings.Count(third, "<loc>"); got != 0 {
		t.Fatalf("empty tail sitemap page 3 locs = %d, want 0", got)
	}
	if probe.calls != 1 {
		t.Fatalf("models-list API calls = %d, want 1 (cached filtered list)", probe.calls)
	}
}

func TestSitemapModelsExplicitZeroPreservesConfiguredPages(t *testing.T) {
	minContent := 0
	server, probe := newSitemapModelsAPI(t, 120)
	config := sitemapModelsTestConfig(server.URL, "sitemap-disabled.test", &minContent)

	index := performSitemapRequest(t, config, "/sitemap.xml", config.Hostname)
	if got := strings.Count(index, "type=models"); got != 3 {
		t.Fatalf("sitemap index models entries = %d, want 3 with threshold disabled: %s", got, index)
	}
	if probe.calls != 0 {
		t.Fatalf("sitemap index called models-list API %d times with threshold disabled, want 0", probe.calls)
	}
	if got := probe.query.Get("min_total"); got != "" {
		t.Fatalf("models-list min_total = %q, want omitted", got)
	}
}
