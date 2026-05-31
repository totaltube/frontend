package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sersh.com/totaltube/frontend/types"
)

func TestRobotsTxt(t *testing.T) {
	// Setup temporary directory for site
	tmpDir, err := os.MkdirTemp("", "site_test")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	publicDir := filepath.Join(tmpDir, "public")
	err = os.MkdirAll(publicDir, 0755)
	if err != nil {
		t.Fatal(err)
	}

	// Create sample robots.txt
	robotsContent := `User-agent: *
Disallow: /admin
Sitemap: https://default.com/sitemap.xml
Sitemap: https://other.com/sitemap.xml
`
	err = os.WriteFile(filepath.Join(publicDir, "robots.txt"), []byte(robotsContent), 0644)
	if err != nil {
		t.Fatal(err)
	}

	// Setup Config
	config := types.NewConfig()
	config.Hostname = "default.com"
	config.Sitemap.Route = "/sitemap.xml"
	// Use default language settings

	// Test Case 1: Request from Default Domain (No change expected)
	req1, _ := http.NewRequest("GET", "/robots.txt", nil)
	ctx1 := context.WithValue(req1.Context(), types.ContextKeyConfig, config)
	ctx1 = context.WithValue(ctx1, types.ContextKeyPath, tmpDir)
	ctx1 = context.WithValue(ctx1, types.ContextKeyHostName, "default.com")
	req1 = req1.WithContext(ctx1)

	rr1 := httptest.NewRecorder()
	RobotsTxt.ServeHTTP(rr1, req1)

	if rr1.Code != http.StatusOK {
		t.Errorf("handler returned wrong status code: got %v want %v", rr1.Code, http.StatusOK)
	}
	body1 := rr1.Body.String()
	if !strings.Contains(body1, "Sitemap: https://default.com/sitemap.xml") {
		t.Errorf("Body should contain original sitemap link for default domain.\nGot: %s", body1)
	}

	// Test Case 2: Request from Alternate Domain (Replacement Expected)
	req2, _ := http.NewRequest("GET", "/robots.txt", nil)
	ctx2 := context.WithValue(req2.Context(), types.ContextKeyConfig, config)
	ctx2 = context.WithValue(ctx2, types.ContextKeyPath, tmpDir)
	ctx2 = context.WithValue(ctx2, types.ContextKeyHostName, "mirror.com")
	req2 = req2.WithContext(ctx2)

	rr2 := httptest.NewRecorder()
	RobotsTxt.ServeHTTP(rr2, req2)

	if rr2.Code != http.StatusOK {
		t.Errorf("handler returned wrong status code: got %v want %v", rr2.Code, http.StatusOK)
	}
	body2 := rr2.Body.String()

	// Should replace default.com with mirror.com
	if !strings.Contains(body2, "Sitemap: https://mirror.com/sitemap.xml") {
		t.Errorf("Body should contain replaced sitemap link for mirror domain.\nGot: %s", body2)
	}
	// Should NOT replace other domains
	if !strings.Contains(body2, "Sitemap: https://other.com/sitemap.xml") {
		t.Errorf("Body should preserve other sitemap links.\nGot: %s", body2)
	}

	// Test Case 3: With Custom Default Domain in LanguageDomains
	configCustom := types.NewConfig()
	configCustom.Hostname = "default.com"
	configCustom.Sitemap.Route = "/sitemap.xml"
	configCustom.LanguageDomains = map[string]string{
		"default": "custom-default.com",
	}

	// Rewrite robots.txt to use custom default
	robotsContentCustom := `User-agent: *
Sitemap: https://custom-default.com/sitemap.xml`
	err = os.WriteFile(filepath.Join(publicDir, "robots.txt"), []byte(robotsContentCustom), 0644)
	if err != nil {
		t.Fatal(err)
	}

	req3, _ := http.NewRequest("GET", "/robots.txt", nil)
	ctx3 := context.WithValue(req3.Context(), types.ContextKeyConfig, configCustom)
	ctx3 = context.WithValue(ctx3, types.ContextKeyPath, tmpDir)
	ctx3 = context.WithValue(ctx3, types.ContextKeyHostName, "mirror.com")
	req3 = req3.WithContext(ctx3)

	rr3 := httptest.NewRecorder()
	RobotsTxt.ServeHTTP(rr3, req3)

	body3 := rr3.Body.String()
	// Should replace custom-default.com with mirror.com
	if !strings.Contains(body3, "Sitemap: https://mirror.com/sitemap.xml") {
		t.Errorf("Body should contain replaced sitemap link (from custom default).\nGot: %s", body3)
	}

	// Test Case 4: Multiple matching directives
	robotsMultiple := `User-agent: *
Sitemap: https://default.com/sitemap.xml
Sitemap: https://default.com/sitemap.xml?page=2
Sitemap: https://other.com/sitemap.xml`
	err = os.WriteFile(filepath.Join(publicDir, "robots.txt"), []byte(robotsMultiple), 0644)
	if err != nil {
		t.Fatal(err)
	}

	req4, _ := http.NewRequest("GET", "/robots.txt", nil)
	ctx4 := context.WithValue(req4.Context(), types.ContextKeyConfig, config)
	ctx4 = context.WithValue(ctx4, types.ContextKeyPath, tmpDir)
	ctx4 = context.WithValue(ctx4, types.ContextKeyHostName, "mirror.com")
	req4 = req4.WithContext(ctx4)

	rr4 := httptest.NewRecorder()
	RobotsTxt.ServeHTTP(rr4, req4)

	body4 := rr4.Body.String()

	// First directive replaced
	if !strings.Contains(body4, "Sitemap: https://mirror.com/sitemap.xml\n") {
		t.Errorf("Body should contain first replaced sitemap link.\nGot: %s", body4)
	}
	// Second directive replaced
	if !strings.Contains(body4, "Sitemap: https://mirror.com/sitemap.xml?page=2") {
		t.Errorf("Body should contain second replaced sitemap link.\nGot: %s", body4)
	}
	// Other domain NOT replaced
	if !strings.Contains(body4, "Sitemap: https://other.com/sitemap.xml") {
		t.Errorf("Body should contain other domain sitemap link unmodified.\nGot: %s", body4)
	}

	// Test Case 5: Relative Sitemap Path
	robotsRelative := `User-agent: *
Sitemap: /sitemap.xml`
	err = os.WriteFile(filepath.Join(publicDir, "robots.txt"), []byte(robotsRelative), 0644)
	if err != nil {
		t.Fatal(err)
	}

	req5, _ := http.NewRequest("GET", "/robots.txt", nil)
	ctx5 := context.WithValue(req5.Context(), types.ContextKeyConfig, config)
	ctx5 = context.WithValue(ctx5, types.ContextKeyPath, tmpDir)
	ctx5 = context.WithValue(ctx5, types.ContextKeyHostName, "any-host.com")
	req5 = req5.WithContext(ctx5)

	rr5 := httptest.NewRecorder()
	RobotsTxt.ServeHTTP(rr5, req5)

	body5 := rr5.Body.String()

	// Relative path should be rewritten to absolute with current host
	if !strings.Contains(body5, "Sitemap: https://any-host.com/sitemap.xml") {
		t.Errorf("Body should contain absolute sitemap link from relative path.\nGot: %s", body5)
	}
}
