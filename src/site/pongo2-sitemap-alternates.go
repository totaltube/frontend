package site

import (
	"fmt"

	"github.com/flosch/pongo2/v6"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

type tagSitemapAlternatesNode struct{}

func (node *tagSitemapAlternatesNode) Execute(ctx *pongo2.ExecutionContext, writer pongo2.TemplateWriter) *pongo2.Error {
	context := pongo2.NewChildExecutionContext(ctx)
	config := context.Public["config"].(*types.Config)
	if !config.General.MultiLanguage {
		return nil
	}

	hostName := context.Public["host"].(string)
	if d, ok := internal.GetDefaultLanguageDomainValue(config); ok && d != "" {
		hostName = d
	}

	// content_item required in sitemap-video template
	var contentItem *types.ContentResult
	if c, ok := context.Public["content_item"].(*types.ContentResult); ok {
		contentItem = c
	} else if c, ok := context.Public["content_item"].(types.ContentResult); ok {
		contentItem = &c
	}
	if contentItem == nil {
		// Nothing to render if no content
		return nil
	}

	// Build default language link (self + x-default)
	// We use configured default domain or config.Hostname for x-default (the redirecting root)
	defaultHost := config.Hostname
	if target, ok := internal.GetDefaultLanguageDomainTarget(config); ok {
		defaultHost = target.Host
	}

	xDefaultHref := GetLink(
		"content_item",
		config,
		defaultHost,
		config.General.DefaultLanguage,
		false,
		"slug", contentItem.Slug,
		"id", contentItem.Id,
		"categories", contentItem.Categories,
		"full_url", true,
	)
	if xDefaultHref != "" {
		if _, err := fmt.Fprintf(writer, "\n\t<xhtml:link rel=\"alternate\" hreflang=\"x-default\" href=\"%s\" />", xDefaultHref); err != nil {
			return &pongo2.Error{Sender: "tag:sitemap_alternates", OrigError: err}
		}
	}

	// Render alternates for ALL languages available in sitemap
	for _, lang := range internal.GetLanguagesAvailableInSitemap(config) {
		// Prefer language-specific domain if configured
		langHost := defaultHost // base for alternate falls back to default host (or main hostname) if dedicated not found
		isDedicated := false
		if d, ok := config.LanguageDomains[lang.Id]; ok && d != "" {
			if target, ok := internal.ParseLanguageDomainTarget(d); ok {
				langHost = target.Host
				isDedicated = target.IsDedicated
			} else {
				langHost = d
			}
		} else {
			// Fallback: if we are on a dedicated subdomain (hostName != config.Hostname),
			// and this language has no specific domain, point to main config.Hostname.
			// Similar to pongo2-alternates.go logic.
			if config.Hostname != "" && hostName != config.Hostname && langHost == hostName {
				langHost = config.Hostname
			}
		}

		args := []any{
			"slug", contentItem.Slug,
			"id", contentItem.Id,
			"categories", contentItem.Categories,
			"full_url", true,
		}
		if isDedicated {
			args = append(args, "is_dedicated", true)
		}
		href := GetLink(
			"content_item",
			config,
			langHost,
			lang.Id,
			false,
			args...,
		)
		if href == "" {
			continue
		}
		if _, err := fmt.Fprintf(writer, "\n\t<xhtml:link rel=\"alternate\" hreflang=\"%s\" href=\"%s\" />", lang.Id, href); err != nil {
			return &pongo2.Error{Sender: "tag:sitemap_alternates", OrigError: err}
		}
	}
	return nil
}

func pongo2SitemapAlternates(_ *pongo2.Parser, _ *pongo2.Token, _ *pongo2.Parser) (pongo2.INodeTag, *pongo2.Error) {
	return &tagSitemapAlternatesNode{}, nil
}
