package handlers

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/flosch/pongo2/v6"

	"sersh.com/totaltube/frontend/site"
	"sersh.com/totaltube/frontend/types"
)

var initStaticPageTemplatePongoOnce sync.Once

func initStaticPageTemplatePongo() {
	initStaticPageTemplatePongoOnce.Do(site.InitPongo2)
}

func exampleSitePath(parts ...string) string {
	base := []string{"..", "..", "example", "sites", "commonsite.dev"}
	return filepath.Join(append(base, parts...)...)
}

func readExampleTemplate(t *testing.T, name string) string {
	t.Helper()
	bytes, err := os.ReadFile(exampleSitePath("templates", name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(bytes)
}

func standaloneTemplate(src string) string {
	replacements := map[string]string{
		`{% extends "common/layout.twig" %}`: "",
		"{% block head %}":                    "",
		"{% block body %}":                    "",
		"{% endblock %}":                      "",
	}
	for old, newValue := range replacements {
		src = strings.ReplaceAll(src, old, newValue)
	}
	return src
}

func assertNoStaticPageVideoCalls(t *testing.T, name string, body string) {
	t.Helper()
	for _, forbidden := range []string{"Thumb", "HiresThumb", "fake-player", "fake_player", "comments", "preview", "gallery"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("%s contains video-only token %q", name, forbidden)
		}
	}
}

func TestStaticPageTemplateConfig(t *testing.T) {
	var config types.Config
	if _, err := toml.DecodeFile(exampleSitePath("config.toml"), &config); err != nil {
		t.Fatalf("decode example config: %v", err)
	}

	if config.Routes.StaticPage != "/blog-page/{slug}" {
		t.Fatalf("expected static_page route, got %q", config.Routes.StaticPage)
	}
	if config.Routes.StaticPages != "/blog-pages" {
		t.Fatalf("expected static_pages route, got %q", config.Routes.StaticPages)
	}
	if config.Routes.StaticPagesPagination != "/blog-pages/{page}" {
		t.Fatalf("expected static_pages_pagination route, got %q", config.Routes.StaticPagesPagination)
	}
	if config.Sitemap.StaticPagesAmount != 100 {
		t.Fatalf("expected sitemap static pages amount 100, got %d", config.Sitemap.StaticPagesAmount)
	}
}

func TestStaticPageTemplateRender(t *testing.T) {
	body := readExampleTemplate(t, "static-page.twig")
	assertNoStaticPageVideoCalls(t, "static-page.twig", body)

	tpl, err := pongo2.FromString(standaloneTemplate(body))
	if err != nil {
		t.Fatalf("parse static page template: %v", err)
	}
	out, err := tpl.Execute(pongo2.Context{
		"static_page": map[string]any{
			"Title":    "About Us",
			"Content":  "<p>Static body</p>",
			"CoverURL": "/cover.jpg",
			"Attachments": []map[string]string{
				{"FileName": "terms.pdf", "SourceURL": "/files/terms.pdf"},
				{"FileName": "hidden.pdf"},
			},
		},
	})
	if err != nil {
		t.Fatalf("execute static page template: %v", err)
	}

	for _, expected := range []string{"About Us", "<p>Static body</p>", "/cover.jpg", "/files/terms.pdf", "terms.pdf"} {
		if !strings.Contains(out, expected) {
			t.Fatalf("expected rendered static page template to contain %q, got %q", expected, out)
		}
	}
	if strings.Contains(out, "hidden.pdf") {
		t.Fatalf("attachment without SourceURL should not render a link: %q", out)
	}
}

func TestStaticPagesTemplateRender(t *testing.T) {
	initStaticPageTemplatePongo()
	body := readExampleTemplate(t, "static-pages.twig")
	assertNoStaticPageVideoCalls(t, "static-pages.twig", body)

	for _, expected := range []string{`{% link "static_page", slug = item.Slug, id = item.Id %}`, "pagination()", "{% page_link item.Page %}"} {
		if !strings.Contains(body, expected) {
			t.Fatalf("expected static-pages.twig to contain %q", expected)
		}
	}

	tpl, err := pongo2.FromString(standaloneTemplate(body))
	if err != nil {
		t.Fatalf("parse static pages template: %v", err)
	}
	out, err := tpl.Execute(pongo2.Context{
		"static_pages": map[string]any{"Items": []map[string]any{}},
		"config":       types.NewConfig(),
		"pagination":   func() []map[string]any { return nil },
		"translate":    func(value string) string { return value },
	})
	if err != nil {
		t.Fatalf("execute static pages template: %v", err)
	}
	if !strings.Contains(out, "Static pages") {
		t.Fatalf("expected rendered static pages template title, got %q", out)
	}
}

func TestStaticPagesTemplateEmpty(t *testing.T) {
	TestStaticPagesTemplateRender(t)
}
