package site

import (
	"github.com/flosch/pongo2/v6"
	"net/url"
	"sersh.com/totaltube/frontend/types"
	"testing"
)

func TestCategoryLanguageLinks(t *testing.T) {
	config := &types.Config{General: types.ConfigGeneral{MultiLanguage: true, DefaultLanguage: "en", NoRedirectDefaultLanguage: true}, Routes: types.ConfigRoutes{Category: "/categories/{slug}/", LanguageTemplate: "/{lang}{route}", ContentItem: "/video/{category}/{slug}/"}}
	category := &types.CategoryResult{Id: 7, Slug: "russian", BaseSlug: "site", LanguageSlugs: map[string]string{"ru": "russian"}}
	for _, tc := range []struct{ lang, want string }{{"ru", "/ru/categories/russian/"}, {"en", "/categories/site/"}, {"de", "/de/categories/site/"}} {
		if got := GetLink("category", config, "example.com", tc.lang, false, "category", category); got != tc.want {
			t.Fatalf("%s: %s, want %s", tc.lang, got, tc.want)
		}
	}
	if got := GetLink("category", config, "example.com", "en", false, "slug", "legacy", "id", 7); got != "/categories/legacy/" {
		t.Fatal(got)
	}
	legacy := &types.CategoryResult{Id: 7, Slug: "legacy"}
	if got := GetLink("category", config, "example.com", "ru", false, "category", legacy); got != "/ru/categories/legacy/" {
		t.Fatal(got)
	}
	ctx := pongo2.Context{"config": config, "route": config.Routes.Category, "params": map[string]string{"slug": "russian"}, "canonical_query": url.Values{}, "category": category, "lang": &types.Language{Id: "ru"}}
	if got := getAlternate(ctx, "en", 1, false); got != "/categories/site/" {
		t.Fatal(got)
	}
	ctx["host"] = "example.com"
	ctx["page_template"] = "category"
	if got := getCanonical(ctx, 1); got != "https://example.com/ru/categories/russian/" {
		t.Fatal(got)
	}
	initPongo2ForTest(t)
	tpl, err := pongo2.FromString(`{% link "current", lang="en" %}`)
	if err != nil {
		t.Fatal(err)
	}
	out, err := tpl.Execute(ctx)
	if err != nil || out != "/en/categories/site/" {
		t.Fatalf("rendered=%s err=%v", out, err)
	}
	generated := generateContext("category", "", ctx)
	if got := generated["link"].(func(string, ...any) string)("current", "lang", "en"); got != "/en/categories/site/" {
		t.Fatal(got)
	}
	categories := types.TaxonomyResults{{Id: 7, Slug: "russian", BaseSlug: "site", LanguageSlugs: map[string]string{"ru": "russian"}}}
	if got := GetLink("content_item", config, "example.com", "en", false, "slug", "movie", "categories", categories); got != "/video/site/movie/" {
		t.Fatal(got)
	}
	delete(ctx, "category")
	ctx["content_item"] = &types.ContentItemResult{Slug: "movie", Categories: categories}
	ctx["route"] = config.Routes.ContentItem
	ctx["page_template"] = "content_item"
	ctx["params"] = map[string]string{"slug": "movie", "category": "russian"}
	if got := getAlternate(ctx, "en", 1, false); got != "/video/site/movie/" {
		t.Fatal(got)
	}
	out, err = tpl.Execute(ctx)
	if err != nil || out != "/en/video/site/movie/" {
		t.Fatalf("content rendered=%s err=%v", out, err)
	}
	generated = generateContext("content_item", "", ctx)
	if got := generated["link"].(func(string, ...any) string)("current", "lang", "en"); got != "/en/video/site/movie/" {
		t.Fatal(got)
	}
}
