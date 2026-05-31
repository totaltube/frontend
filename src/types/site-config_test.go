package types

import "testing"

func TestNewConfigStaticPageDefaults(t *testing.T) {
	config := NewConfig()

	if config.Routes.StaticPage != "/blog-page/{slug}" {
		t.Fatalf("expected static page route /blog-page/{slug}, got %q", config.Routes.StaticPage)
	}
	if config.Routes.StaticPages != "/blog-pages" {
		t.Fatalf("expected static pages route /blog-pages, got %q", config.Routes.StaticPages)
	}
	if config.Routes.StaticPagesPagination != "/blog-pages/{page}" {
		t.Fatalf("expected static pages pagination route /blog-pages/{page}, got %q", config.Routes.StaticPagesPagination)
	}
	if config.Sitemap.StaticPagesAmount != 0 {
		t.Fatalf("expected static pages sitemap amount 0, got %d", config.Sitemap.StaticPagesAmount)
	}
}
