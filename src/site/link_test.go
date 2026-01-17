package site

import (
	"testing"

	"sersh.com/totaltube/frontend/types"
)

func TestGetLinkDedicated(t *testing.T) {
	config := &types.Config{
		General: types.ConfigGeneral{
			MultiLanguage:   true,
			DefaultLanguage: "en",
		},
		Routes: types.ConfigRoutes{
			LanguageTemplate: "/{lang}{route}",
			ContentItem:      "/video/{id}",
			Category:         "/category/{slug}",
		},
	}

	// Test case 1: Dedicated domain (should have no prefix)
	linkDedicated := GetLink("content_item", config, "ru.example.com", "ru", false,
		"id", 123,
		"is_dedicated", true,
	)
	expectedDedicated := "/video/123"
	if linkDedicated != expectedDedicated {
		t.Errorf("GetLink dedicated failed. Got: %q, Expected: %q", linkDedicated, expectedDedicated)
	}

	// Test case 2: Shared domain (should have prefix)
	linkShared := GetLink("content_item", config, "example.com", "ru", true,
		"id", 123,
	)
	expectedShared := "/ru/video/123"
	if linkShared != expectedShared {
		t.Errorf("GetLink shared failed. Got: %q, Expected: %q", linkShared, expectedShared)
	}

	// Test case 3: Dedicated domain check stripping of {lang} if present in route
	config.Routes.ContentItem = "/{lang}/video/{id}"
	linkDedicatedClean := GetLink("content_item", config, "ru.example.com", "ru", false,
		"id", 456,
		"is_dedicated", true,
	)
	expectedDedicatedClean := "/video/456"
	if linkDedicatedClean != expectedDedicatedClean {
		t.Errorf("GetLink dedicated stripping failed. Got: %q, Expected: %q", linkDedicatedClean, expectedDedicatedClean)
	}
}
