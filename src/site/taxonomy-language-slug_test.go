package site

import (
	"github.com/flosch/pongo2/v6"
	"net/url"
	"sersh.com/totaltube/frontend/types"
	"testing"
)

func TestTaxonomyLanguageObjectLinks(t *testing.T) {
	config := &types.Config{General: types.ConfigGeneral{MultiLanguage: true, DefaultLanguage: "en", NoRedirectDefaultLanguage: true}, Routes: types.ConfigRoutes{Category: "/categories/{slug}/", Model: "/models/{slug}/", Channel: "/channels/{slug}/", LanguageTemplate: "/{lang}{route}"}}
	languages := map[string]string{"ru": "russian"}
	short := types.TaxonomyResult{Id: 7, Slug: "russian", BaseSlug: "common", LanguageSlugs: languages}
	model := types.ModelResult{Id: 7, Slug: "russian", BaseSlug: "common", LanguageSlugs: languages}
	channel := types.ChannelResult{Id: 7, Slug: "russian", BaseSlug: "common", LanguageSlugs: languages}
	for _, tc := range []struct {
		route, path string
		object      any
	}{{"category", "categories", short}, {"category", "categories", &short}, {"model", "models", model}, {"model", "models", &model}, {"channel", "channels", channel}, {"channel", "channels", &channel}} {
		if got := GetLink(tc.route, config, "example.com", "en", false, tc.route, tc.object); got != "/"+tc.path+"/common/" {
			t.Fatalf("%s: %s", tc.route, got)
		}
		if got := GetLink(tc.route, config, "example.com", "ru", false, tc.route, tc.object); got != "/ru/"+tc.path+"/russian/" {
			t.Fatalf("%s: %s", tc.route, got)
		}
	}
	for _, tc := range []struct {
		route, path string
		object      any
	}{{"model", "models", &model}, {"channel", "channels", &channel}} {
		ctx := pongo2.Context{"config": config, "route": "/" + tc.path + "/{slug}/", "params": map[string]string{"slug": "russian"}, "canonical_query": url.Values{}, tc.route: tc.object, "lang": &types.Language{Id: "ru"}, "host": "example.com", "page_template": tc.route}
		if got := getAlternate(ctx, "en", 1, false); got != "/"+tc.path+"/common/" {
			t.Fatal(got)
		}
		if got := getCanonical(ctx, 1); got != "https://example.com/ru/"+tc.path+"/russian/" {
			t.Fatal(got)
		}
		initPongo2ForTest(t)
		tpl, err := pongo2.FromString(`{% link "current", lang="en" %}`)
		if err != nil {
			t.Fatal(err)
		}
		out, err := tpl.Execute(ctx)
		if err != nil || out != "/en/"+tc.path+"/common/" {
			t.Fatalf("rendered=%s err=%v", out, err)
		}
		generated := generateContext(tc.route, "", ctx)
		if got := generated["link"].(func(string, ...any) string)("current", "lang", "en"); got != "/en/"+tc.path+"/common/" {
			t.Fatal(got)
		}
	}
}
