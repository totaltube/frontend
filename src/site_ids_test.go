package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

// Сайты одного фронта на разных миньонах: id берётся у миньона сайта, один
// запрос на миньон; домен, который есть на обоих, получает id своего миньона.
func TestSiteIdResolverPerMinion(t *testing.T) {
	previous := internal.Config
	t.Cleanup(func() { internal.Config = previous })
	internal.Config = &internal.ConfigT{}
	internal.Config.General.ApiUrl = "http://m1/api/"

	minions := map[string][]api.SiteInfo{
		"http://m1/api/": {{Id: 46, Domains: []string{"ixxx.video"}}, {Id: 96, Domains: []string{"you-porn.video"}}},
		"http://m2/api/": {{Id: 2, Domains: []string{"freeprn.video"}}, {Id: 22, Domains: []string{"you-porn.video"}}},
	}
	calls := map[string]int{}
	r := newSiteIdResolver()
	r.fetch = func(cfg *types.Config) ([]api.SiteInfo, error) {
		key := siteMinionKey(cfg)
		calls[key]++
		if key == "http://down/api/" {
			return nil, errors.New("down")
		}
		return minions[key], nil
	}
	site := func(host, apiUrl string) *types.Config {
		c := types.NewConfig()
		c.Hostname = host
		c.General.ApiUrl = apiUrl
		return c
	}

	cases := []struct {
		cfg  *types.Config
		want int32
	}{
		{site("ixxx.video", ""), 46},
		{site("you-porn.video", ""), 96},
		{site("freeprn.video", "http://m2/api/"), 2},
		{site("you-porn.video", "http://m2/api/"), 22},
		{site("unknown.video", "http://m2/api/"), 0},
		{site("freeprn.video", ""), 0},
		{site("a.video", "http://down/api/"), 0},
		{site("b.video", "http://down/api/"), 0},
	}
	for _, c := range cases {
		if got := r.resolve(c.cfg); got != c.want {
			t.Fatalf("%s via %q: id = %d, want %d", c.cfg.Hostname, c.cfg.General.ApiUrl, got, c.want)
		}
	}
	for key, n := range calls {
		if n != 1 {
			t.Fatalf("minion %s asked %d times, want 1", key, n)
		}
	}
}

// Мёртвый миньон сайта не держит старт и не задерживает живой: загрузка идёт в
// фоне, по одной на миньон; повторный запрос во время загрузки выполняется
// один раз после неё; после ошибки следующий проход восстанавливает id и
// группы. Один домен на двух миньонах получает id своего миньона.
func TestSiteMinionLoaderDeadMinion(t *testing.T) {
	previous := internal.Config
	t.Cleanup(func() { internal.Config = previous })
	internal.Config = &internal.ConfigT{}
	const def, live, dead = "http://ld-default/api/", "http://ld-live/api/", "http://ld-dead/api/"
	internal.Config.General.ApiUrl = def

	var mu sync.Mutex
	store := map[string]*types.Config{}
	site := func(name, host, apiUrl string, id int32) {
		c := types.NewConfig()
		c.Hostname, c.General.ApiUrl, c.SiteId = host, apiUrl, id
		store[name] = c
	}
	site("default", "def.video", "", 1)
	site("live", "you-porn.video", live, 0)
	site("dead", "you-porn.video", dead, 0)
	get := func(name string) *types.Config {
		mu.Lock()
		defer mu.Unlock()
		return store[name]
	}

	release := make(chan struct{})
	entered := make(chan struct{}, 10)
	calls := map[string]int{}
	l := newSiteMinionLoader()
	l.configs = func() []*types.Config {
		mu.Lock()
		defer mu.Unlock()
		out := make([]*types.Config, 0, len(store))
		for _, c := range store {
			out = append(out, c)
		}
		return out
	}
	l.publishIds = func(key string, ids map[string]int32) {
		mu.Lock()
		defer mu.Unlock()
		for name, c := range store {
			if c.SiteId == 0 && siteMinionKey(c) == key && ids[c.Hostname] > 0 {
				withId := *c
				withId.SiteId = ids[c.Hostname]
				store[name] = &withId
			}
		}
	}
	l.fetchSites = func(cfg *types.Config) ([]api.SiteInfo, error) {
		key := siteMinionKey(cfg)
		mu.Lock()
		calls["sites "+key]++
		first := calls["sites "+key] == 1
		mu.Unlock()
		switch key {
		case live:
			return []api.SiteInfo{{Id: 22, Domains: []string{"you-porn.video"}}}, nil
		case dead:
			if first {
				entered <- struct{}{}
				<-release
				return nil, errors.New("timeout")
			}
			return []api.SiteInfo{{Id: 96, Domains: []string{"you-porn.video"}}}, nil
		}
		return nil, errors.New("unexpected minion " + key)
	}
	l.fetchGroups = func(cfg *types.Config) ([]types.CountryGroup, error) {
		key := siteMinionKey(cfg)
		mu.Lock()
		calls["groups "+key]++
		mu.Unlock()
		switch key {
		case live:
			return []types.CountryGroup{{Id: 20, Name: "_all"}, {Id: 21, Name: "india", Languages: []string{"hi"}}}, nil
		case dead:
			return []types.CountryGroup{{Id: 90, Name: "_all"}, {Id: 91, Name: "india", Languages: []string{"hi"}}}, nil
		}
		return nil, errors.New("unexpected minion " + key)
	}
	var releaseOnce sync.Once
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		l.wg.Wait()
	})
	groupId := func(cfg *types.Config) int64 {
		r := httptest.NewRequest("GET", "/", nil)
		ctx := context.WithValue(r.Context(), types.ContextKeyIp, "127.0.0.1")
		r = r.WithContext(context.WithValue(ctx, types.ContextKeyConfig, cfg))
		r.Header.Set("Accept-Language", "hi")
		return internal.RequestCountryGroup(r).Id
	}
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatalf("timeout waiting for %s", what)
			}
			time.Sleep(time.Millisecond)
		}
	}

	// Старт: refreshAll возвращается, пока мёртвый миньон висит.
	returned := make(chan struct{})
	go func() { l.refreshAll(); close(returned) }()
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("refreshAll must not wait for minions")
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("dead minion fetch never started")
	}

	// Живой миньон загружается, пока мёртвый заблокирован.
	waitFor("live minion", func() bool { return get("live").SiteId == 22 && groupId(get("live")) == 21 })
	if get("dead").SiteId != 0 || groupId(get("dead")) != 0 {
		t.Fatal("dead minion must stay unknown while blocked")
	}

	// Повторные запросы во время загрузки дают один проход после неё.
	l.refresh(dead)
	l.refreshAll()
	releaseOnce.Do(func() { close(release) })
	l.wg.Wait()
	if got := get("dead").SiteId; got != 96 {
		t.Fatalf("dead minion after recovery: SiteId %d, want 96", got)
	}
	if got := groupId(get("dead")); got != 91 {
		t.Fatalf("dead minion after recovery: group %d, want 91", got)
	}
	if got := get("live").SiteId; got != 22 {
		t.Fatalf("live site id changed to %d", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls["sites "+dead] != 2 {
		t.Fatalf("dead minion sites asked %d times, want 2 (%v)", calls["sites "+dead], calls)
	}
	// Миньон по умолчанию с известным id не опрашивается: его id ставит старт,
	// группы — initCountryGroups/refreshCountryGroups.
	if calls["sites "+def] != 0 || calls["groups "+def] != 0 {
		t.Fatalf("default minion must not be asked: %v", calls)
	}
}
