package site

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flosch/pongo2/v6"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

func initPongo2FetchStaticPages(t *testing.T) {
	t.Helper()
	initPongo2ForTest(t)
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

// Группа стран доходит до миньона и когда country_group в контексте — значение
// (обычная часть страницы), и когда функция ({% dynamic %}, кастомные маршруты).
func TestFetchCountryGroup(t *testing.T) {
	initPongo2FetchStaticPages(t)

	var gotGroup string
	config := staticPagesFetchTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		gotGroup = r.URL.Query().Get("group_id")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"value":{"total":0,"items":[]}}`))
	})
	tpl, err := pongo2.FromString(`{% fetch "static_pages", amount=2 %}{% endfetch %}`)
	if err != nil {
		t.Fatalf("parse template: %v", err)
	}
	for name, group := range map[string]any{
		"value":    types.CountryGroup{Id: 123},
		"function": func() types.CountryGroup { return types.CountryGroup{Id: 123} },
	} {
		gotGroup = ""
		if _, err = tpl.Execute(pongo2.Context{
			"config":        config,
			"host":          "example.test",
			"lang":          &types.Language{Id: "en"},
			"nocache":       false,
			"country_group": group,
		}); err != nil {
			t.Fatalf("%s: execute template: %v", name, err)
		}
		if gotGroup != "123" {
			t.Fatalf("%s: group_id = %q, want 123", name, gotGroup)
		}
	}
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
