package internal

import (
	"testing"

	"sersh.com/totaltube/frontend/types"
)

func TestContentExcludeFor(t *testing.T) {
	previous := Config
	t.Cleanup(func() { Config = previous })

	global := &types.ContentExclude{Categories: []string{"gay"}}
	Config = &ConfigT{Exclude: types.ConfigExclude{TopContent: global, Popular: global}}
	siteConfig := types.NewConfig()
	siteConfig.Exclude.Popular = &types.ContentExclude{} // явное отключение
	siteConfig.Exclude.Category = &types.ContentExclude{Custom: []string{"no_index"}}

	if got := ContentExcludeFor(siteConfig, ExcludeTopContent); got != global {
		t.Fatalf("top_content must inherit global, got %+v", got)
	}
	if got := ContentExcludeFor(siteConfig, ExcludePopular); got != nil {
		t.Fatalf("empty site section must disable, got %+v", got)
	}
	if got := ContentExcludeFor(siteConfig, ExcludeCategory); got.Param() != `{"custom":["no_index"]}` {
		t.Fatalf("category param = %q", got.Param())
	}
	if got := ContentExcludeFor(siteConfig, ExcludeTopCategories); got != nil || got.CacheKey() != "" {
		t.Fatalf("unset must be nil, got %+v", got)
	}
}
