package internal

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sersh.com/totaltube/frontend/types"
)

func writeSiteConfig(t *testing.T, content string) string {
	t.Helper()

	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(configPath, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return configPath
}

// Снятый на горячую сайт не попадает в список для обновления групп стран, но
// остаётся доступен по пути; возвращённый сайт снова в списке.
func TestLoadedConfigsSkipsRetired(t *testing.T) {
	const kept, removed = "/test-retired/kept/config.toml", "/test-retired/removed/config.toml"
	configsMutex.Lock()
	configsMap[kept] = &types.Config{Hostname: "kept"}
	configsMap[removed] = &types.Config{Hostname: "removed"}
	configsMutex.Unlock()
	t.Cleanup(func() {
		configsMutex.Lock()
		delete(configsMap, kept)
		delete(configsMap, removed)
		delete(retiredConfigs, removed)
		configsMutex.Unlock()
	})
	hosts := func() string {
		var names []string
		for _, config := range LoadedConfigs() {
			if config.Hostname == "kept" || config.Hostname == "removed" {
				names = append(names, config.Hostname)
			}
		}
		slices.Sort(names)
		return strings.Join(names, ",")
	}

	SetConfigRetired(removed, true)
	if got := hosts(); got != "kept" {
		t.Fatalf("after retire: %q, want kept", got)
	}
	if config := GetConfig(removed, nil); config == nil || config.Hostname != "removed" {
		t.Fatalf("retired config must stay readable by path, got %v", config)
	}
	SetConfigRetired(removed, false)
	if got := hosts(); got != "kept,removed" {
		t.Fatalf("after return: %q, want kept,removed", got)
	}
}

// Id от миньона получают только обслуживаемые сайты этого миньона без id;
// опубликованный конфиг не меняется, на его место кладётся копия.
func TestSetSiteIds(t *testing.T) {
	const (
		fresh   = "/test-site-ids/fresh/config.toml"
		moved   = "/test-site-ids/moved/config.toml"
		known   = "/test-site-ids/known/config.toml"
		retired = "/test-site-ids/retired/config.toml"
	)
	site := func(host, apiUrl string, id int32) *types.Config {
		c := &types.Config{Hostname: host, SiteId: id}
		c.General.ApiUrl = apiUrl
		return c
	}
	freshCfg := site("a.video", "http://sid-m1/", 0)
	configsMutex.Lock()
	configsMap[fresh] = freshCfg
	configsMap[moved] = site("b.video", "http://sid-m2/", 0)
	configsMap[known] = site("c.video", "http://sid-m1/", 5)
	configsMap[retired] = site("d.video", "http://sid-m1/", 0)
	retiredConfigs[retired] = true
	configsMutex.Unlock()
	t.Cleanup(func() {
		configsMutex.Lock()
		for _, p := range []string{fresh, moved, known, retired} {
			delete(configsMap, p)
		}
		delete(retiredConfigs, retired)
		configsMutex.Unlock()
	})

	SetSiteIds("http://sid-m1/", map[string]int32{"a.video": 46, "b.video": 2, "c.video": 9, "d.video": 3})
	for path, want := range map[string]int32{fresh: 46, moved: 0, known: 5, retired: 0} {
		if got := GetConfig(path, nil).SiteId; got != want {
			t.Fatalf("%s: SiteId %d, want %d", path, got, want)
		}
	}
	if freshCfg.SiteId != 0 || GetConfig(fresh, nil) == freshCfg {
		t.Fatal("published config must be replaced by a copy, not edited")
	}
}

func TestReadConfigInheritsToplistThumbFormats(t *testing.T) {
	old := Config
	defer func() { Config = old }()
	Config = &ConfigT{General: General{ToplistThumbFormats: []string{"n", "m"}}}

	config, _, err := readConfig(writeSiteConfig(t, "[general]\n"))
	if err != nil {
		t.Fatal(err)
	}

	if got := strings.Join(config.General.ToplistThumbFormats, ","); got != "n,m" {
		t.Fatalf("toplist thumb formats = %q, want n,m", got)
	}
}

func TestReadConfigKeepsSiteToplistThumbFormats(t *testing.T) {
	old := Config
	defer func() { Config = old }()
	Config = &ConfigT{General: General{ToplistThumbFormats: []string{"n", "m"}}}

	config, _, err := readConfig(writeSiteConfig(t, "[general]\ntoplist_thumb_formats = [\"o\"]\n"))
	if err != nil {
		t.Fatal(err)
	}

	if got := strings.Join(config.General.ToplistThumbFormats, ","); got != "o" {
		t.Fatalf("toplist thumb formats = %q, want o", got)
	}
}
