package site

import (
	"net/url"
	"sync"
	"testing"

	"github.com/flosch/pongo2/v6"

	"sersh.com/totaltube/frontend/types"
)

var initPongo2TestOnce sync.Once

func initPongo2ForTest(t *testing.T) {
	t.Helper()
	initPongo2TestOnce.Do(InitPongo2)
}

func TestGetLinkDedicated(t *testing.T) {
	config := &types.Config{
		General: types.ConfigGeneral{
			MultiLanguage:   true,
			DefaultLanguage: "en",
		},
		Routes: types.ConfigRoutes{
			LanguageTemplate: "/{lang}{route}",
			ContentItem:      "/video/{id}",
			Category:         "/category/{slug}",
		},
	}

	// Test case 1: Dedicated domain (should have no prefix)
	linkDedicated := GetLink("content_item", config, "ru.example.com", "ru", false,
		"id", 123,
		"is_dedicated", true,
	)
	expectedDedicated := "/video/123"
	if linkDedicated != expectedDedicated {
		t.Errorf("GetLink dedicated failed. Got: %q, Expected: %q", linkDedicated, expectedDedicated)
	}

	// Test case 2: Shared domain (should have prefix)
	linkShared := GetLink("content_item", config, "example.com", "ru", true,
		"id", 123,
	)
	expectedShared := "/ru/video/123"
	if linkShared != expectedShared {
		t.Errorf("GetLink shared failed. Got: %q, Expected: %q", linkShared, expectedShared)
	}

	// Test case 3: Dedicated domain check stripping of {lang} if present in route
	config.Routes.ContentItem = "/{lang}/video/{id}"
	linkDedicatedClean := GetLink("content_item", config, "ru.example.com", "ru", false,
		"id", 456,
		"is_dedicated", true,
	)
	expectedDedicatedClean := "/video/456"
	if linkDedicatedClean != expectedDedicatedClean {
		t.Errorf("GetLink dedicated stripping failed. Got: %q, Expected: %q", linkDedicatedClean, expectedDedicatedClean)
	}
}

func TestCurrentLinkOn404UsesRequestURI(t *testing.T) {
	ctx := pongo2.Context{
		"config": &types.Config{
			General: types.ConfigGeneral{
				MultiLanguage:   true,
				DefaultLanguage: "en",
			},
			Routes: types.ConfigRoutes{
				LanguageTemplate: "/{lang}{route}",
			},
		},
		"host":            "example.com",
		"lang":            &types.Language{Id: "en"},
		"page_template":   "404",
		"route":           "404",
		"params":          map[string]string{},
		"canonical_query": url.Values{},
		"uri":             "/missing/video",
		"querystring":     "q=one&x=2",
		"request_uri":     "/missing/video?q=one&x=2",
	}

	generated := generateContext("404", "", ctx)
	linkFunc := generated["link"].(func(string, ...any) string)
	if got := linkFunc("current", "lang", "ru"); got != "/missing/video?q=one&x=2" {
		t.Fatalf("link function returned %q", got)
	}

	initPongo2ForTest(t)
	tpl, err := pongo2.FromString(`{% link "current", lang="ru" %}`)
	if err != nil {
		t.Fatal(err)
	}
	out, err := tpl.Execute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if out != "/missing/video?q=one&amp;x=2" {
		t.Fatalf("link tag returned %q", out)
	}
}
