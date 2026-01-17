package site

import (
	"net/url"
	"testing"

	"github.com/flosch/pongo2/v6"
	"sersh.com/totaltube/frontend/types"
)

func TestGetCanonicalDedicated(t *testing.T) {
	config := &types.Config{
		General: types.ConfigGeneral{
			MultiLanguage:   true,
			DefaultLanguage: "en",
			CanonicalUrl:    "https://example.com",
		},
		Routes: types.ConfigRoutes{
			LanguageTemplate: "/{lang}{route}",
			ContentItem:      "/video/{id}",
		},
		LanguageDomains: map[string]string{
			"ru": "ru.example.com:dedicated",
		},
	}

	// Mock Context
	ctx := pongo2.Context{
		"config": config,
		"lang":   &types.Language{Id: "ru"},
		"host":   "ru.example.com",
		"route":  "/{lang}/video/{id}",
		"params": map[string]string{
			"id": "1",
		},
		"canonical_query": url.Values{},
	}

	// Expected: https://ru.example.com/video/1
	// Current logic should strip {lang} and use ru.example.com

	canonical := getCanonical(ctx, 1)
	expected := "https://ru.example.com/video/1"

	if canonical != expected {
		t.Errorf("Canonical mismatch. Got: %q, Expected: %q", canonical, expected)
	}

	// Test Case 2: Shared Domain
	ctx["lang"] = &types.Language{Id: "fr"} // Not configured
	ctx["host"] = "example.com"

	// Should fallback to CanonicalUrl (example.com) + /fr/video/1
	canonicalFr := getCanonical(ctx, 1)
	expectedFr := "https://example.com/fr/video/1"

	if canonicalFr != expectedFr {
		t.Errorf("Canonical mismatch FR. Got: %q, Expected: %q", canonicalFr, expectedFr)
	}
}
