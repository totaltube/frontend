package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"sersh.com/totaltube/frontend/types"
)

func TestCollectConfigHostsStrictRejectsDuplicateLanguageDomains(t *testing.T) {
	cfg := types.NewConfig()
	cfg.LanguageDomains["en"] = "dup.example.com"
	cfg.LanguageDomains["ru"] = "https://dup.example.com:dedicated"

	_, err := collectConfigHosts(cfg, "/tmp/site-a", true)
	if err == nil {
		t.Fatalf("expected duplicate host error, got nil")
	}
}

func TestCollectConfigHostsStrictRejectsPrimaryDuplicate(t *testing.T) {
	cfg := types.NewConfig()
	cfg.LanguageDomains["en"] = "site-a"

	_, err := collectConfigHosts(cfg, "/srv/sites/site-a", true)
	if err == nil {
		t.Fatalf("expected duplicate host error with primary host, got nil")
	}
}

func TestCollectConfigHostsStrictAllowsDefaultLanguageDomainToMatchPrimary(t *testing.T) {
	cfg := types.NewConfig()
	cfg.LanguageDomains["default"] = "https://site-a"

	hosts, err := collectConfigHosts(cfg, "/srv/sites/site-a", true)
	if err != nil {
		t.Fatalf("expected default language domain to reuse primary host, got %v", err)
	}
	if len(hosts) != 1 || hosts[0] != "site-a" {
		t.Fatalf("expected single primary host site-a, got %#v", hosts)
	}
}

func TestCollectConfigHostsNonStrictDeduplicates(t *testing.T) {
	cfg := types.NewConfig()
	cfg.LanguageDomains["en"] = "dup.example.com"
	cfg.LanguageDomains["ru"] = "https://dup.example.com:dedicated"

	hosts, err := collectConfigHosts(cfg, "/tmp/site-a", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	seen := map[string]struct{}{}
	for _, h := range hosts {
		seen[h] = struct{}{}
	}
	if _, ok := seen["dup.example.com"]; !ok {
		t.Fatalf("expected deduplicated host dup.example.com in result")
	}
}

func TestIsOutRoutePath(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		outRoute string
		want     bool
	}{
		{name: "exact", path: "/c", outRoute: "/c", want: true},
		{name: "trailing slash", path: "/c/", outRoute: "/c", want: true},
		{name: "custom exact", path: "/count", outRoute: "/count", want: true},
		{name: "different path", path: "/content", outRoute: "/c", want: false},
		{name: "disabled", path: "/c", outRoute: "-", want: false},
		{name: "empty", path: "/c", outRoute: "", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isOutRoutePath(tt.path, tt.outRoute); got != tt.want {
				t.Fatalf("expected %v, got %v", tt.want, got)
			}
		})
	}
}

func TestListSiteConfigsIgnoresSymlinks(t *testing.T) {
	sitesDir := t.TempDir()

	realSiteDir := filepath.Join(sitesDir, "real-site")
	if err := os.Mkdir(realSiteDir, 0755); err != nil {
		t.Fatalf("mkdir real site: %v", err)
	}
	if err := os.WriteFile(filepath.Join(realSiteDir, "config.toml"), []byte("[general]\ndefault_language = \"en\"\n"), 0644); err != nil {
		t.Fatalf("write real config: %v", err)
	}

	linkSiteDir := filepath.Join(sitesDir, "alias-site")
	if err := os.Symlink(realSiteDir, linkSiteDir); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	otherSiteDir := filepath.Join(sitesDir, "other-site")
	if err := os.Mkdir(otherSiteDir, 0755); err != nil {
		t.Fatalf("mkdir other site: %v", err)
	}
	if err := os.WriteFile(filepath.Join(otherSiteDir, "config.toml"), []byte("[general]\ndefault_language = \"en\"\n"), 0644); err != nil {
		t.Fatalf("write other config: %v", err)
	}

	entries, err := listSiteConfigs(sitesDir)
	if err != nil {
		t.Fatalf("list site configs: %v", err)
	}

	if len(entries) != 2 {
		t.Fatalf("expected 2 real site configs, got %d", len(entries))
	}

	seen := make(map[string]string, len(entries))
	for _, entry := range entries {
		seen[filepath.Base(entry.sitePath)] = entry.configPath
	}

	if _, ok := seen["alias-site"]; ok {
		t.Fatalf("expected symlinked site to be ignored when real directory exists")
	}
	if got := seen["real-site"]; got != filepath.Join(realSiteDir, "config.toml") {
		t.Fatalf("expected real site config path, got %q", got)
	}
	if got := seen["other-site"]; got != filepath.Join(otherSiteDir, "config.toml") {
		t.Fatalf("expected other site config path, got %q", got)
	}
}

func TestListSiteSymlinkAliasesReturnsOnlySymlinksWithConfig(t *testing.T) {
	sitesDir := t.TempDir()

	realSiteDir := filepath.Join(sitesDir, "real-site")
	if err := os.Mkdir(realSiteDir, 0755); err != nil {
		t.Fatalf("mkdir real site: %v", err)
	}
	if err := os.WriteFile(filepath.Join(realSiteDir, "config.toml"), []byte("[general]\ndefault_language = \"en\"\n"), 0644); err != nil {
		t.Fatalf("write real config: %v", err)
	}

	linkSiteDir := filepath.Join(sitesDir, "alias-site.com")
	if err := os.Symlink(realSiteDir, linkSiteDir); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	aliases, err := listSiteSymlinkAliases(sitesDir)
	if err != nil {
		t.Fatalf("list site symlink aliases: %v", err)
	}

	if len(aliases) != 1 {
		t.Fatalf("expected 1 symlink alias, got %d", len(aliases))
	}
	if aliases[0].realPath != realSiteDir {
		t.Fatalf("expected real path %q, got %q", realSiteDir, aliases[0].realPath)
	}
	if aliases[0].host != "alias-site.com" {
		t.Fatalf("expected alias host %q, got %q", "alias-site.com", aliases[0].host)
	}
}

func TestWaitForPathQuietReturnsTrueForIdlePath(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(file, []byte("ok"), 0644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	ok := waitForPathQuiet(dir, 300*time.Millisecond, 2*time.Second)
	if !ok {
		t.Fatalf("expected path to become quiet")
	}
}

func TestWaitForPathQuietReturnsFalseWhenPathIsNoisy(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(file, []byte("init"), 0644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	stop := make(chan struct{})
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				_ = os.WriteFile(file, []byte(time.Now().String()), 0644)
			}
		}
	}()
	defer close(stop)

	ok := waitForPathQuiet(dir, 500*time.Millisecond, 1200*time.Millisecond)
	if ok {
		t.Fatalf("expected noisy path to fail quiet check")
	}
}

func TestIsConfigStableForHotAddRejectsFreshFile(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(configPath, []byte("[general]\ndefault_language = \"en\"\n"), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	stable, err := isConfigStableForHotAdd(configPath, 2*time.Second)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stable {
		t.Fatalf("expected fresh config to be unstable")
	}
}

func TestIsConfigStableForHotAddAcceptsOldFile(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(configPath, []byte("[general]\ndefault_language = \"en\"\n"), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	old := time.Now().Add(-5 * time.Second)
	if err := os.Chtimes(configPath, old, old); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	stable, err := isConfigStableForHotAdd(configPath, 2*time.Second)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !stable {
		t.Fatalf("expected old config to be stable")
	}
}
