package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

// Группы стран миньонов сайтов: один запрос на каждый миньон, кроме миньона по
// умолчанию; упавший миньон не мешает остальным и сохраняет прежний снимок.
func TestRefreshSiteCountryGroupsPerMinion(t *testing.T) {
	previous := internal.Config
	t.Cleanup(func() { internal.Config = previous })
	internal.Config = &internal.ConfigT{}
	internal.Config.General.ApiUrl = "http://cg-default/api/"

	site := func(apiUrl string) *types.Config {
		c := types.NewConfig()
		c.General.ApiUrl = apiUrl
		return c
	}
	groups := func(id int64) []types.CountryGroup {
		return []types.CountryGroup{
			{Id: id, Name: "_all"},
			{Id: id + 1, Name: "india", Languages: []string{"hi"}},
		}
	}
	configs := []*types.Config{
		site(""),
		site("http://cg-default/api/"),
		site("http://cg-m2/api/"),
		site("http://cg-m3/api/"),
		site("http://cg-m2/api/"),
		site("http://cg-m4/api/"),
		site("http://cg-m3/api/"),
	}
	down := map[string]bool{}
	calls := map[string]int{}
	fetch := func(cfg *types.Config) ([]types.CountryGroup, error) {
		key := siteMinionKey(cfg)
		calls[key]++
		if down[key] {
			return nil, errors.New("down")
		}
		switch key {
		case "http://cg-m2/api/":
			return groups(20), nil
		case "http://cg-m3/api/":
			return groups(30), nil
		case "http://cg-m4/api/":
			return groups(40), nil
		}
		return nil, errors.New("unexpected minion " + key)
	}
	groupId := func(apiUrl string) int64 {
		r := httptest.NewRequest("GET", "/", nil)
		ctx := context.WithValue(r.Context(), types.ContextKeyIp, "127.0.0.1")
		ctx = context.WithValue(ctx, types.ContextKeyConfig, site(apiUrl))
		r = r.WithContext(ctx)
		r.Header.Set("Accept-Language", "hi")
		return internal.RequestCountryGroup(r).Id
	}

	refreshSiteCountryGroups(configs, fetch)
	want := map[string]int{"http://cg-m2/api/": 1, "http://cg-m3/api/": 1, "http://cg-m4/api/": 1}
	if len(calls) != len(want) {
		t.Fatalf("minions asked: %v, want %v", calls, want)
	}
	for key, n := range want {
		if calls[key] != n {
			t.Fatalf("minion %s asked %d times, want %d (all: %v)", key, calls[key], n, calls)
		}
	}
	for apiUrl, id := range map[string]int64{"http://cg-m2/api/": 21, "http://cg-m3/api/": 31, "http://cg-m4/api/": 41} {
		if got := groupId(apiUrl); got != id {
			t.Fatalf("%s: group id %d, want %d", apiUrl, got, id)
		}
	}

	// Второй проход: m3 недоступен, m4 (идёт в списке после m3) всё равно
	// обновляется, у m3 остаётся прежний снимок.
	down["http://cg-m3/api/"] = true
	clear(calls)
	fetchV2 := func(cfg *types.Config) ([]types.CountryGroup, error) {
		g, err := fetch(cfg)
		if err == nil && siteMinionKey(cfg) == "http://cg-m4/api/" {
			g = groups(400)
		}
		return g, err
	}
	refreshSiteCountryGroups(configs, fetchV2)
	if calls["http://cg-m4/api/"] != 1 || calls["http://cg-m3/api/"] != 1 {
		t.Fatalf("second pass asked: %v", calls)
	}
	if got := groupId("http://cg-m3/api/"); got != 31 {
		t.Fatalf("failed minion lost its snapshot: group id %d, want 31", got)
	}
	if got := groupId("http://cg-m4/api/"); got != 401 {
		t.Fatalf("minion after the failed one not refreshed: group id %d, want 401", got)
	}
}
