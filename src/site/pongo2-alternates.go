package site

import (
	"fmt"
	"strings"

	"github.com/flosch/pongo2/v6"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

type tagAlternatesNode struct {
}

func (node *tagAlternatesNode) Execute(ctx *pongo2.ExecutionContext, writer pongo2.TemplateWriter) *pongo2.Error {
	context := pongo2.NewChildExecutionContext(ctx)
	config := context.Public["config"].(*types.Config)
	hostName := context.Public["host"].(string)
	if !config.General.MultiLanguage {
		return nil
	}
	canonicalUrl := strings.TrimSuffix(config.General.CanonicalUrl, "/")
	defaultDomain, hasDefaultDomain := internal.GetDefaultLanguageDomainValue(config)
	if canonicalUrl == "" {
		if config.Hostname != "" {
			canonicalUrl = "https://" + config.Hostname
		} else {
			canonicalUrl = "https://" + hostName
		}
		if hasDefaultDomain {
			canonicalUrl = "https://" + defaultDomain
		}
	}
	//langId := context.Public["lang"].(*types.Language).Id
	languages := context.Public["languages"].([]types.Language)
	if pt, ok := context.Public["page_template"].(string); ok && pt == "search" {
		// For search page no alternates, because it can be in native language
		return nil
	}
	// let's handle custom page
	pageTemplate := context.Public["page_template"].(string)
	if strings.HasPrefix(pageTemplate, "custom/") {
		langInCustomRoute := false
		customTemplateName := strings.TrimPrefix(pageTemplate, "custom/")
		if r := config.Routes.Custom[customTemplateName]; strings.Contains(r, "{lang}") {
			langInCustomRoute = true
		}
		customMultilangTemplateExists := false
		if _, exists := config.Routes.Custom[customTemplateName+"_multilang"]; exists {
			customMultilangTemplateExists = true
		}
		if !langInCustomRoute && !customMultilangTemplateExists {
			// For custom page no alternates
			return nil
		}
	}
	var page int64 = 1
	if p, ok := context.Public["page"]; ok {
		page = p.(int64)
	}
	for _, l := range languages {
		canonical := canonicalUrl
		if d, ok := config.LanguageDomains[l.Id]; ok {
			if target, ok := internal.ParseLanguageDomainTarget(d); ok {
				canonical = "https://" + target.Host
			} else {
				canonical = "https://" + d
			}
		}
		includePagination := true
		if config.General.CanonicalNoPagination != nil && *config.General.CanonicalNoPagination {
			includePagination = false
		}
		_, err := fmt.Fprintf(writer,
			`<link rel="alternate" hreflang="%s" href="%s">`+"\n",
			l.Id, canonical+getAlternate(context.Public, l.Id, page, includePagination))
		if err != nil {
			return &pongo2.Error{Sender: "tag:alternates", OrigError: err}
		}
	}
	if d, ok := config.LanguageDomains[config.General.DefaultLanguage]; ok && d != "" {
		canonicalUrl = "https://" + d
	}
	includePagination := true
	if config.General.CanonicalNoPagination != nil && *config.General.CanonicalNoPagination {
		includePagination = false
	}
	_, err := fmt.Fprintf(writer, `<link rel="alternate" hreflang="x-default" href="%s">`+"\n",
		canonicalUrl+getAlternate(context.Public, config.General.DefaultLanguage, page, includePagination))
	if err != nil {
		return &pongo2.Error{Sender: "tag:alternates", OrigError: err}
	}
	return nil
}

func pongo2Alternates(_ *pongo2.Parser, _ *pongo2.Token, arguments *pongo2.Parser) (pongo2.INodeTag, *pongo2.Error) {
	tag := &tagAlternatesNode{}
	return tag, nil
}
