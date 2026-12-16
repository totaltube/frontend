package internal

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"sersh.com/totaltube/frontend/types"
)

func testCountryGroups(withLanguages bool) []types.CountryGroup {
	groups := []types.CountryGroup{
		{Id: 1, Name: "_all"},
		{Id: 2, Name: "india", Countries: []string{"IN"}},
		{Id: 3, Name: "china", Countries: []string{"CN"}},
		{Id: 4, Name: "bots", Countries: []string{"XX"}, Ignore: true},
		{Id: 5, Name: "us", Countries: []string{"US"}},
	}
	if withLanguages {
		groups[1].Languages = []string{"hi", "en-IN"}
		groups[2].Languages = []string{"zh"}
		groups[3].Languages = []string{"ru"}
	}
	return groups
}

// stubCountryLookup подменяет geoip: страна — последний октет IPv4 (1=US, 2=IN, 3=CN, 4=XX).
func stubCountryLookup(t *testing.T) {
	t.Helper()
	previous := countryLookup
	t.Cleanup(func() { countryLookup = previous })
	countryLookup = func(ip net.IP) (string, error) {
		if ip4 := ip.To4(); ip4 != nil {
			switch ip4[3] {
			case 1:
				return "US", nil
			case 2:
				return "IN", nil
			case 3:
				return "CN", nil
			case 4:
				return "XX", nil
			}
		}
		return "", nil
	}
}

func restoreCountryGroups(t *testing.T) {
	t.Helper()
	previous := countryGroups.Load()
	previousMinions := minionCountryGroups.Load()
	previousConfig := Config
	t.Cleanup(func() {
		countryGroups.Store(previous)
		minionCountryGroups.Store(previousMinions)
		Config = previousConfig
	})
}

func TestCountryGroupForAcceptLanguage(t *testing.T) {
	stubCountryLookup(t)
	withLanguages, err := buildCountryGroupsSnapshot(testCountryGroups(true))
	if err != nil {
		t.Fatal(err)
	}
	noLanguages, err := buildCountryGroupsSnapshot(testCountryGroups(false))
	if err != nil {
		t.Fatal(err)
	}
	us := net.ParseIP("10.0.0.1")
	bot := net.ParseIP("10.0.0.4")
	unknown := net.ParseIP("10.0.0.9")

	for _, test := range []struct {
		name     string
		snapshot *countryGroupsSnapshot
		ip       net.IP
		header   string
		expected string
	}{
		{name: "hi -> india", snapshot: withLanguages, ip: us, header: "hi", expected: "india"},
		{name: "en not in any group, then hi", snapshot: withLanguages, ip: us, header: "en-US,en;q=0.9,hi;q=0.8", expected: "india"},
		{name: "en-IN matches en-in", snapshot: withLanguages, ip: us, header: "en-IN", expected: "india"},
		{name: "en_in underscore matches en-in", snapshot: withLanguages, ip: us, header: "en_in", expected: "india"},
		{name: "hi-IN falls back to primary subtag", snapshot: withLanguages, ip: us, header: "hi-IN", expected: "india"},
		{name: "en only -> IP group", snapshot: withLanguages, ip: us, header: "en", expected: "us"},
		{name: "en only, unknown country -> _all", snapshot: withLanguages, ip: unknown, header: "en", expected: "_all"},
		{name: "q ordering", snapshot: withLanguages, ip: us, header: "hi;q=0.1, zh;q=0.9", expected: "china"},
		{name: "equal q keeps header order", snapshot: withLanguages, ip: us, header: "zh;q=0.5,hi;q=0.5", expected: "china"},
		{name: "q=0 skipped", snapshot: withLanguages, ip: us, header: "zh;q=0, hi;q=0.2", expected: "india"},
		{name: "only q=0 -> IP group", snapshot: withLanguages, ip: us, header: "zh;q=0.000", expected: "us"},
		{name: "invalid q counts as 1", snapshot: withLanguages, ip: us, header: "hi;q=0.5, zh;q=abc", expected: "china"},
		{name: "wildcard skipped", snapshot: withLanguages, ip: us, header: "*, hi;q=0.5", expected: "india"},
		{name: "case insensitive", snapshot: withLanguages, ip: us, header: "ZH-cn", expected: "china"},
		{name: "garbage -> IP group", snapshot: withLanguages, ip: us, header: ";;;,,=q;\x00\xff,é", expected: "us"},
		{name: "empty subtags -> IP group", snapshot: withLanguages, ip: us, header: "hi--IN, hi-, -hi, zh_", expected: "us"},
		{name: "very long header -> IP group", snapshot: withLanguages, ip: us, header: strings.Repeat("en-us;q=0.9,", 10000) + "hi", expected: "us"},
		{name: "hit beyond 16 ranges ignored", snapshot: withLanguages, ip: us, header: strings.Repeat("en,", 16) + "hi", expected: "us"},
		{name: "huge single tag -> IP group", snapshot: withLanguages, ip: us, header: strings.Repeat("a", 4096), expected: "us"},
		{name: "ignore group wins over language", snapshot: withLanguages, ip: bot, header: "hi", expected: "bots"},
		{name: "language of an ignore group is not used", snapshot: withLanguages, ip: us, header: "ru", expected: "us"},
		{name: "language of an ignore group skipped, next one matches", snapshot: withLanguages, ip: us, header: "ru,hi;q=0.5", expected: "india"},
		{name: "no languages configured -> IP group", snapshot: noLanguages, ip: us, header: "hi", expected: "us"},
		{name: "empty header -> IP group", snapshot: withLanguages, ip: us, header: "", expected: "us"},
		{name: "nil ip, matching language", snapshot: withLanguages, ip: nil, header: "zh", expected: "china"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := countryGroupFor(test.snapshot, test.ip, test.header)
			if got.Name != test.expected {
				t.Fatalf("expected %q, got %q", test.expected, got.Name)
			}
		})
	}
}

func TestRequestCountryGroup(t *testing.T) {
	stubCountryLookup(t)
	restoreCountryGroups(t)
	InitCountryGroups(testCountryGroups(true))

	r := httptest.NewRequest("GET", "/", nil)
	r = r.WithContext(context.WithValue(r.Context(), types.ContextKeyIp, "10.0.0.1"))
	if got := RequestCountryGroup(r).Name; got != "us" {
		t.Fatalf("no header: expected us, got %q", got)
	}
	r.Header.Set("Accept-Language", "hi-IN,hi;q=0.9")
	if got := RequestCountryGroup(r).Name; got != "india" {
		t.Fatalf("hi-IN: expected india, got %q", got)
	}
	// Без IP в контексте — не паникуем.
	r2 := httptest.NewRequest("GET", "/", nil)
	if got := RequestCountryGroup(r2).Name; got != "_all" {
		t.Fatalf("no ip: expected _all, got %q", got)
	}
	if got := DetectCountryGroup(net.ParseIP("10.0.0.2")).Name; got != "india" {
		t.Fatalf("DetectCountryGroup: expected india, got %q", got)
	}
	if got := GetCountryGroup("china").Id; got != 3 {
		t.Fatalf("GetCountryGroup: expected 3, got %d", got)
	}
	if got := GetCountryGroup("missing").Name; got != "_all" {
		t.Fatalf("GetCountryGroup missing: expected _all, got %q", got)
	}
}

func TestCountryGroupRefreshKeepsSnapshotOnError(t *testing.T) {
	stubCountryLookup(t)
	restoreCountryGroups(t)

	// До загрузки групп всё уходит в пустую _all.
	countryGroups.Store(nil)
	if got := DetectCountryGroup(net.ParseIP("10.0.0.2")); got.Name != "_all" || got.Id != 0 {
		t.Fatalf("before load: expected empty _all, got %+v", got)
	}
	// Первое успешное обновление чинит неудачную стартовую загрузку.
	if err := RefreshCountryGroups(testCountryGroups(true)); err != nil {
		t.Fatal(err)
	}
	if got := DetectCountryGroup(net.ParseIP("10.0.0.2")).Name; got != "india" {
		t.Fatalf("after refresh: expected india, got %q", got)
	}
	broken := []types.CountryGroup{{Id: 9, Name: "india", Countries: []string{"IN"}}}
	if err := RefreshCountryGroups(broken); err == nil {
		t.Fatal("expected error for group list without _all")
	}
	if err := RefreshCountryGroups(nil); err == nil {
		t.Fatal("expected error for empty group list")
	}
	if got := DetectCountryGroup(net.ParseIP("10.0.0.2")).Id; got != 2 {
		t.Fatalf("broken refresh replaced snapshot: expected id 2, got %d", got)
	}
	if got := GetCountryGroup("_all").Id; got != 1 {
		t.Fatalf("broken refresh replaced _all: expected id 1, got %d", got)
	}
}

func TestCountryGroupConcurrentReadAndSwap(t *testing.T) {
	stubCountryLookup(t)
	restoreCountryGroups(t)
	InitCountryGroups(testCountryGroups(true))

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest("GET", "/", nil)
			r = r.WithContext(context.WithValue(r.Context(), types.ContextKeyIp, "10.0.0.1"))
			r.Header.Set("Accept-Language", "en-US,hi;q=0.5")
			for {
				select {
				case <-stop:
					return
				default:
				}
				switch name := RequestCountryGroup(r).Name; name {
				case "india", "us":
				default:
					t.Errorf("unexpected group %q", name)
					return
				}
				_ = GetCountryGroup("china")
			}
		}()
	}
	for i := 0; i < 200; i++ {
		_ = RefreshCountryGroups(testCountryGroups(i%2 == 0))
	}
	close(stop)
	wg.Wait()
}

// hiInChina — те же группы, но язык hi перенесён в china.
func hiInChina() []types.CountryGroup {
	groups := testCountryGroups(true)
	groups[1].Languages = []string{"en-IN"}
	groups[2].Languages = []string{"zh", "hi"}
	return groups
}

func newMemoRequest(ip, acceptLanguage string) *http.Request {
	r := httptest.NewRequest("GET", "/", nil)
	r = r.WithContext(WithCountryGroupMemo(context.WithValue(r.Context(), types.ContextKeyIp, ip)))
	if acceptLanguage != "" {
		r.Header.Set("Accept-Language", acceptLanguage)
	}
	return r
}

func TestCountryGroupMemoSameRequest(t *testing.T) {
	stubCountryLookup(t)
	restoreCountryGroups(t)
	var lookups atomic.Int64
	stubbed := countryLookup
	countryLookup = func(ip net.IP) (string, error) {
		lookups.Add(1)
		return stubbed(ip)
	}
	InitCountryGroups(testCountryGroups(true))

	r := newMemoRequest("10.0.0.1", "hi")
	if got := RequestCountryGroup(r).Name; got != "india" {
		t.Fatalf("first call: expected india, got %q", got)
	}
	if err := RefreshCountryGroups(hiInChina()); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if got := RequestCountryGroup(r).Name; got != "india" {
			t.Fatalf("call %d after refresh: expected memoized india, got %q", i+2, got)
		}
	}
	if n := lookups.Load(); n != 1 {
		t.Fatalf("expected 1 geoip lookup, got %d", n)
	}
	if got := RequestCountryGroup(newMemoRequest("10.0.0.1", "hi")).Name; got != "china" {
		t.Fatalf("new request: expected china, got %q", got)
	}
}

func TestCountryGroupMemoSanitizedClone(t *testing.T) {
	stubCountryLookup(t)
	restoreCountryGroups(t)
	InitCountryGroups(testCountryGroups(true))

	r := newMemoRequest("10.0.0.1", "hi")
	if got := RequestCountryGroup(r).Name; got != "india" {
		t.Fatalf("original: expected india, got %q", got)
	}
	// Как sanitize404Request: другой IP, пустые заголовки, тот же memo в контексте.
	ctx := context.WithValue(r.Context(), types.ContextKeyIp, "10.0.0.3")
	clone := r.Clone(ctx)
	clone.Header = http.Header{}
	if got := RequestCountryGroup(clone).Name; got != "china" {
		t.Fatalf("sanitized clone: expected china (by IP), got %q", got)
	}
	// Тот же IP, но без заголовка — тоже считается отдельно.
	sameIp := r.Clone(r.Context())
	sameIp.Header = http.Header{}
	if got := RequestCountryGroup(sameIp).Name; got != "us" {
		t.Fatalf("clone without header: expected us, got %q", got)
	}
	if got := RequestCountryGroup(r).Name; got != "india" {
		t.Fatalf("original after clones: expected india, got %q", got)
	}
}

func TestCountryGroupWithoutMemo(t *testing.T) {
	stubCountryLookup(t)
	restoreCountryGroups(t)
	InitCountryGroups(testCountryGroups(true))

	r := httptest.NewRequest("GET", "/", nil)
	r = r.WithContext(context.WithValue(r.Context(), types.ContextKeyIp, "10.0.0.1"))
	r.Header.Set("Accept-Language", "hi")
	if got := RequestCountryGroup(r).Name; got != "india" {
		t.Fatalf("first call: expected india, got %q", got)
	}
	if err := RefreshCountryGroups(hiInChina()); err != nil {
		t.Fatal(err)
	}
	if got := RequestCountryGroup(r).Name; got != "china" {
		t.Fatalf("without memo: expected new snapshot (china), got %q", got)
	}
}

func TestCountryGroupMemoConcurrent(t *testing.T) {
	stubCountryLookup(t)
	restoreCountryGroups(t)
	InitCountryGroups(testCountryGroups(true))

	r := newMemoRequest("10.0.0.1", "hi")
	var wg sync.WaitGroup
	results := make([]string, 16)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i%2 == 0 {
				_ = RefreshCountryGroups(hiInChina())
			}
			results[i] = RequestCountryGroup(r).Name
		}()
	}
	wg.Wait()
	for i, name := range results {
		if name != results[0] {
			t.Fatalf("call %d: got %q, first got %q", i, name, results[0])
		}
	}
}

// otherMinionGroups — группы второго миньона: те же имена, другие id; hi в asia.
func otherMinionGroups() []types.CountryGroup {
	return []types.CountryGroup{
		{Id: 11, Name: "_all"},
		{Id: 12, Name: "asia", Countries: []string{"IN", "CN"}, Languages: []string{"hi"}},
		{Id: 13, Name: "us", Countries: []string{"US"}},
	}
}

func siteConfig(apiUrl string) *types.Config {
	cfg := types.NewConfig()
	cfg.General.ApiUrl = apiUrl
	return cfg
}

// setupMinions: миньон по умолчанию http://m1/ с testCountryGroups(true), второй
// миньон http://m2/ с otherMinionGroups.
func setupMinions(t *testing.T) {
	t.Helper()
	stubCountryLookup(t)
	restoreCountryGroups(t)
	Config = &ConfigT{}
	Config.General.ApiUrl = "http://m1/"
	minionCountryGroups.Store(nil)
	InitCountryGroups(testCountryGroups(true))
	if err := SetSiteCountryGroups(siteConfig("http://m2/"), otherMinionGroups()); err != nil {
		t.Fatal(err)
	}
}

func requestWith(ip, acceptLanguage string, cfg *types.Config, memo bool) *http.Request {
	r := httptest.NewRequest("GET", "/", nil)
	ctx := context.WithValue(r.Context(), types.ContextKeyIp, ip)
	if memo {
		ctx = WithCountryGroupMemo(ctx)
	}
	if cfg != nil {
		ctx = context.WithValue(ctx, types.ContextKeyConfig, cfg)
	}
	r = r.WithContext(ctx)
	if acceptLanguage != "" {
		r.Header.Set("Accept-Language", acceptLanguage)
	}
	return r
}

func TestCountryGroupPerSiteMinion(t *testing.T) {
	setupMinions(t)

	for _, test := range []struct {
		name   string
		cfg    *types.Config
		ip     string
		header string
		id     int64
	}{
		{name: "own minion, language", cfg: siteConfig("http://m2/"), ip: "10.0.0.1", header: "hi", id: 12},
		{name: "own minion, ip", cfg: siteConfig("http://m2/"), ip: "10.0.0.3", id: 12},
		{name: "own minion, us", cfg: siteConfig("http://m2/"), ip: "10.0.0.1", id: 13},
		{name: "own minion, _all", cfg: siteConfig("http://m2/"), ip: "10.0.0.9", id: 11},
		{name: "site without api_url -> default", cfg: siteConfig(""), ip: "10.0.0.1", header: "hi", id: 2},
		{name: "site with default api_url -> default", cfg: siteConfig("http://m1/"), ip: "10.0.0.1", header: "hi", id: 2},
		{name: "no config -> default", cfg: nil, ip: "10.0.0.3", id: 3},
		// У m3 снимка нет. id 2 миньона по умолчанию (india) у m3 мог бы значить другую
		// группу, поэтому чужие id не берём: без групп, id 0.
		{name: "minion without snapshot -> no group, language", cfg: siteConfig("http://m3/"), ip: "10.0.0.1", header: "hi", id: 0},
		{name: "minion without snapshot -> no group, ip", cfg: siteConfig("http://m3/"), ip: "10.0.0.3", id: 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, memo := range []bool{false, true} {
				if got := RequestCountryGroup(requestWith(test.ip, test.header, test.cfg, memo)).Id; got != test.id {
					t.Fatalf("memo=%v: expected id %d, got %d", memo, test.id, got)
				}
			}
		})
	}
}

func TestCountryGroupSiteMinionInvalidKeepsSnapshot(t *testing.T) {
	setupMinions(t)
	cfg := siteConfig("http://m2/")

	if err := SetSiteCountryGroups(cfg, []types.CountryGroup{{Id: 99, Name: "asia"}}); err == nil {
		t.Fatal("expected error for list without _all")
	}
	if err := SetSiteCountryGroups(cfg, nil); err == nil {
		t.Fatal("expected error for empty list")
	}
	if got := RequestCountryGroup(requestWith("10.0.0.1", "hi", cfg, false)).Id; got != 12 {
		t.Fatalf("invalid list replaced snapshot: expected 12, got %d", got)
	}
	// Ошибка одного миньона не трогает миньон по умолчанию.
	if got := RequestCountryGroup(requestWith("10.0.0.1", "hi", nil, false)).Id; got != 2 {
		t.Fatalf("default minion: expected 2, got %d", got)
	}
}

func TestCountryGroupMemoKeysOnMinion(t *testing.T) {
	setupMinions(t)

	r := requestWith("10.0.0.1", "hi", nil, true)
	if got := RequestCountryGroup(r).Id; got != 2 {
		t.Fatalf("before site config: expected default 2, got %d", got)
	}
	// Как middleware сайта: тот же memo, в контексте появился конфиг другого миньона.
	withSite := r.WithContext(context.WithValue(r.Context(), types.ContextKeyConfig, siteConfig("http://m2/")))
	if got := RequestCountryGroup(withSite).Id; got != 12 {
		t.Fatalf("with site config: expected 12, got %d", got)
	}
	if got := RequestCountryGroup(r).Id; got != 2 {
		t.Fatalf("original after site call: expected memoized 2, got %d", got)
	}
}

func TestCountryGroupSiteMinionConcurrentSwap(t *testing.T) {
	setupMinions(t)
	cfg := siteConfig("http://m2/")
	altered := otherMinionGroups()
	altered[1].Id = 22

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				switch id := RequestCountryGroup(requestWith("10.0.0.1", "hi", cfg, i%2 == 0)).Id; id {
				case 12, 22:
				default:
					t.Errorf("unexpected group id %d", id)
					return
				}
			}
		}()
	}
	for i := 0; i < 200; i++ {
		if i%2 == 0 {
			_ = SetSiteCountryGroups(cfg, altered)
		} else {
			_ = SetSiteCountryGroups(cfg, otherMinionGroups())
		}
		_ = SetSiteCountryGroups(siteConfig("http://m4/"), otherMinionGroups())
	}
	close(stop)
	wg.Wait()
}
