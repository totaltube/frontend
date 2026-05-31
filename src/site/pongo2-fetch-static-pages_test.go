package site

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flosch/pongo2/v6"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

var initPongo2FetchStaticPagesOnce sync.Once

func initPongo2FetchStaticPages(t *testing.T) {
	t.Helper()
	initPongo2FetchStaticPagesOnce.Do(InitPongo2)
}

func staticPagesFetchTestConfig(t *testing.T, handler http.HandlerFunc) *types.Config {
	t.Helper()

	server := httptest.NewServer(handler)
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

	return config
}

func TestFetchStaticPages(t *testing.T) {
	initPongo2FetchStaticPages(t)

	config := staticPagesFetchTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/static-pages" {
			t.Fatalf("expected /v1/static-pages path, got %q", r.URL.Path)
		}
		if got := r.URL.Query().Get("amount"); got != "2" {
			t.Fatalf("expected amount 2, got %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"value":{"total":2,"from":1,"to":2,"page":1,"pages":1,"items":[{"id":1,"slug":"about-us","title":"About us","type":"static-page"},{"id":2,"slug":"terms","title":"Terms","type":"static-page"}]}}`))
	})

	tpl, err := pongo2.FromString(`{% fetch "static_pages", amount=2 %}{% for item in static_pages.Items %}{{ item.Title }}|{% endfor %}{% endfetch %}`)
	if err != nil {
		t.Fatalf("parse template: %v", err)
	}

	out, err := tpl.Execute(pongo2.Context{
		"config":        config,
		"host":          "example.test",
		"lang":          &types.Language{Id: "en"},
		"nocache":       false,
		"country_group": types.CountryGroup{Id: 123},
	})
	if err != nil {
		t.Fatalf("execute template: %v", err)
	}
	if strings.TrimSpace(out) != "About us|Terms|" {
		t.Fatalf("unexpected template output: %q", out)
	}
}
