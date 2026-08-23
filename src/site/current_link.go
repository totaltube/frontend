package site

import (
	"strings"

	"github.com/flosch/pongo2/v6"
)

func is404Template(ctx pongo2.Context) bool {
	pageTemplate, _ := ctx["page_template"].(string)
	return pageTemplate == "404"
}

func currentRequestURI(ctx pongo2.Context) string {
	if requestURI, _ := ctx["request_uri"].(string); requestURI != "" {
		return requestURI
	}

	uri, _ := ctx["uri"].(string)
	if uri == "" {
		uri = "/"
	} else if !strings.HasPrefix(uri, "/") {
		uri = "/" + uri
	}

	queryString, _ := ctx["querystring"].(string)
	if queryString != "" {
		return uri + "?" + queryString
	}
	return uri
}
