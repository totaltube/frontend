package site

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/flosch/pongo2/v6"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

func TestTaxonomyNofollowThresholds(t *testing.T) {
	previous := internal.Config
	internal.Config = &internal.ConfigT{}
	t.Cleanup(func() { internal.Config = previous })
	catMin, chMin := 5, 0
	config := types.NewConfig()
	config.General.CategoriesMinContent = &catMin
	config.General.ChannelsMinContent = &chMin
	var item types.CategoryResult
	if err := json.Unmarshal([]byte(`{"title":"C","total":3,"site_total":3}`), &item); err != nil {
		t.Fatal(err)
	}
	ctx := generateContext("category", "", pongo2.Context{"config": config, "item": &item})
	tpl, err := pongo2.FromString(`{% if category_nofollow(item.SiteTotal) %}c{% endif %}|{% if channel_nofollow(item.SiteTotal) %}ch{% endif %}`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := tpl.Execute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != "c|" {
		t.Fatalf("got %q, want %q (category below 5, channels disabled)", got, "c|")
	}
}

func TestModelNofollowRenderedLinks(t *testing.T) {
	previous := internal.Config
	internal.Config = &internal.ConfigT{}
	t.Cleanup(func() { internal.Config = previous })
	for _, tc := range []struct {
		name      string
		siteTotal string
		total     int
		minimum   int
		want      string
	}{
		{"unknown uses minion total", "null", 120, 5, `<a href="/model/">Model</a><span>120</span>`},
		{"known zero", "0", 0, 5, `<a href="/model/" rel="nofollow">Model</a><span>0</span>`},
		{"below", "3", 3, 5, `<a href="/model/" rel="nofollow">Model</a><span>3</span>`},
		{"boundary", "5", 5, 5, `<a href="/model/">Model</a><span>5</span>`},
		{"disabled", "0", 0, 0, `<a href="/model/">Model</a><span>0</span>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var item types.ModelResult
			if err := json.Unmarshal([]byte(fmt.Sprintf(`{"title":"Model","total":%d,"site_total":%s}`, tc.total, tc.siteTotal)), &item); err != nil {
				t.Fatal(err)
			}
			config := types.NewConfig()
			config.General.ModelsMinContent = &tc.minimum
			ctx := generateContext("model", "", pongo2.Context{"config": config, "item": &item})
			tpl, err := pongo2.FromString(`<a href="/model/"{% if model_nofollow(item.SiteTotal) %} rel="nofollow"{% endif %}>{{ item.Title }}</a><span>{{ item.Total }}</span>`)
			if err != nil {
				t.Fatal(err)
			}
			got, err := tpl.Execute(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("HTML=%q want %q", got, tc.want)
			}
		})
	}
}
