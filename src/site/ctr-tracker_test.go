package site

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

// ctrTrackerTestConfig подменяет глобальный конфиг на время теста и
// возвращает его обратно: соседние тесты ходят через тот же internal.Config.
func ctrTrackerTestConfig(t *testing.T) *types.Config {
	t.Helper()
	previous := internal.Config
	t.Cleanup(func() { internal.Config = previous })
	internal.Config = &internal.ConfigT{}
	internal.Config.General.ApiSecret = "test-secret"
	config := types.NewConfig()
	config.SiteId = 7
	config.General.ApiSecret = "test-secret"
	return config
}

// ctrTrackerTokenPayload достаёт тело токена без проверки подписи.
func ctrTrackerTokenPayload(t *testing.T, token string) ctrTrackerTokenT {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[0])
	if err != nil {
		t.Fatalf("тело токена должно быть base64url: %v", err)
	}
	var p ctrTrackerTokenT
	if err = json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("тело токена должно быть JSON: %v", err)
	}
	return p
}

// Проверяет, что фронт и миньон сходятся в формате метки тумбы и токена
// страницы: метка — base64url("i<id>") плюс подпись с привязкой к сайту, токен
// — base64url(json) плюс подпись тем же секретом.
func TestCtrTrackerLabelsAndTokens(t *testing.T) {
	config := ctrTrackerTestConfig(t)

	// Эталон посчитан вручную (общая фикстура с миньоном):
	// HMAC-SHA256("test-secret", "ctr-label:7:aTEyMzQ1").
	const wantLabel = "aTEyMzQ1.F_jGF6BtUmYInJQxhi0cPCHtPp3nAcapiyJlQY090oo"
	if got := CtrTrackerLabel(config, 12345); got != wantLabel {
		t.Fatalf("метка тумбы не совпала с эталоном:\n%q\n!=\n%q", got, wantLabel)
	}
	// Тот же id на другом сайте даёт другую метку.
	other := types.NewConfig()
	other.SiteId = 8
	other.General.ApiSecret = "test-secret"
	if CtrTrackerLabel(other, 12345) == wantLabel {
		t.Fatal("метка должна быть привязана к сайту")
	}

	token := CtrTrackerToken(config, "category", 42, 3, "1.2.3.4")
	if token == "" {
		t.Fatal("токен должен собираться")
	}
	p := ctrTrackerTokenPayload(t, token)
	if p.V != 1 || p.S != 7 || p.P != "category" || p.L != 42 || p.G != 3 {
		t.Fatalf("неверное тело токена: %+v", p)
	}
	if time.Since(time.Unix(p.T, 0)) > time.Minute {
		t.Fatal("метка времени токена — секунды, не мс")
	}

	// "-" в любом адресе или пустой секрет выключают трекер целиком.
	for name, mutate := range map[string]func(*types.Config){
		"ctr_api":    func(c *types.Config) { c.Routes.CtrApi = "-" },
		"ctr_script": func(c *types.Config) { c.Routes.CtrScript = "-" },
		"secret": func(c *types.Config) {
			c.General.ApiSecret = ""
			internal.Config.General.ApiSecret = ""
		},
	} {
		disabled := types.NewConfig()
		disabled.SiteId = 7
		disabled.General.ApiSecret = "test-secret"
		mutate(disabled)
		if got := CtrTrackerToken(disabled, "category", 42, 3, "1.2.3.4"); got != "" {
			t.Fatalf("%s: токен не должен собираться, got %q", name, got)
		}
		if got := CtrTrackerLabel(disabled, 1); got != "" {
			t.Fatalf("%s: метка не должна собираться, got %q", name, got)
		}
		if got := CtrTrackerTokenHTML(map[string]any{"page_template": "category", "page": int64(1), "count": true}, disabled, "1.2.3.4"); got != "" {
			t.Fatalf("%s: вставка не должна рендериться, got %q", name, got)
		}
		internal.Config.General.ApiSecret = "test-secret"
	}
}

// Проверка токена из браузера — только «годен / не годен»: подпись, версия,
// сайт, тип страницы и возраст. Адрес запроса в проверке не участвует.
func TestCtrTrackerCheckToken(t *testing.T) {
	config := ctrTrackerTestConfig(t)
	// Токен с произвольным телом, подписанный секретом сайта.
	sign := func(p ctrTrackerTokenT) string {
		raw, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		return ctrTrackerSign(config, base64.RawURLEncoding.EncodeToString(raw))
	}
	at := func(age time.Duration) ctrTrackerTokenT {
		return ctrTrackerTokenT{V: ctrTrackerTokenVersion, S: 7, P: "category", L: 42, G: 3,
			T: time.Now().Add(-age).Unix(), N: "0011223344556677", I: "x"}
	}
	with := func(mutate func(*ctrTrackerTokenT)) string {
		p := at(0)
		mutate(&p)
		return sign(p)
	}
	limit := ctrTrackerTokenTTL - ctrTrackerTokenMargin

	issued := CtrTrackerToken(config, "category", 42, 3, "1.2.3.4")
	// Хэш адреса страницы по-прежнему лежит в токене: это ключ бюджета миньона.
	if got := ctrTrackerTokenPayload(t, issued).I; got != ctrTrackerIpHash(config, "1.2.3.4") {
		t.Fatalf("в токене должен быть хэш адреса страницы, got %q", got)
	}
	body, sig, _ := strings.Cut(issued, ".")
	otherSecret := types.NewConfig()
	otherSecret.SiteId = 7
	otherSecret.General.ApiSecret = "other-secret"

	cases := []struct {
		name  string
		token string
		want  bool
	}{
		{"только что выдан", issued, true},
		// Проверке всё равно, с какого адреса пришёл запрос: токен, выданный
		// другому адресу, годен так же.
		{"выдан другому адресу", CtrTrackerToken(config, "top_content", 0, 1, "9.9.9.9"), true},
		{"top_categories", with(func(p *ctrTrackerTokenT) { p.P = "top_categories" }), true},
		{"почти у границы срока", sign(at(limit - 10*time.Second)), true},
		{"за границей срока с запасом", sign(at(limit + 10*time.Second)), false},
		{"старше срока жизни", sign(at(ctrTrackerTokenTTL + time.Minute)), false},
		{"давно просрочен", sign(at(2 * time.Hour)), false},
		{"чуть из будущего (часы)", sign(at(-30 * time.Second)), true},
		{"из будущего", sign(at(-2 * time.Minute)), false},
		{"без времени", with(func(p *ctrTrackerTokenT) { p.T = 0 }), false},
		{"другой сайт", with(func(p *ctrTrackerTokenT) { p.S = 8 }), false},
		{"другая версия", with(func(p *ctrTrackerTokenT) { p.V = 2 }), false},
		{"тип страницы custom", with(func(p *ctrTrackerTokenT) { p.P = "custom" }), true},
		{"тип страницы models", with(func(p *ctrTrackerTokenT) { p.P = "models" }), false},
		{"тип страницы category_x", with(func(p *ctrTrackerTokenT) { p.P = "category_x" }), false},
		{"пустой тип страницы", with(func(p *ctrTrackerTokenT) { p.P = "" }), false},
		{"чужой секрет", CtrTrackerToken(otherSecret, "category", 42, 3, "1.2.3.4"), false},
		{"испорченная подпись", body + "." + strings.Repeat("A", len(sig)), false},
		{"подменённое тело", sign(at(0))[:4] + "." + sig, false},
		{"без подписи", body, false},
		{"пустой", "", false},
		{"мусор", "not.a.token", false},
		{"слишком длинный", strings.Repeat("a", 2000) + "." + sig, false},
	}
	for _, tc := range cases {
		if got := CtrTrackerCheckToken(config, tc.token); got != tc.want {
			t.Fatalf("%s: CtrTrackerCheckToken = %v, want %v", tc.name, got, tc.want)
		}
	}

	// Выключенный трекер токены не принимает.
	disabled := types.NewConfig()
	disabled.SiteId = 7
	disabled.General.ApiSecret = "test-secret"
	disabled.Routes.CtrApi = "-"
	if CtrTrackerCheckToken(disabled, issued) {
		t.Fatal("выключенный трекер не должен принимать токен")
	}
}

// IPv6 сводится к подсети /64, иначе предел токенов на адрес обходится
// перебором адресов своей подсети. Эталоны общие с миньоном:
// первые 8 байт HMAC-SHA256("test-secret", "ctr-ip:<адрес>").
func TestCtrTrackerIpHash(t *testing.T) {
	config := ctrTrackerTestConfig(t)
	const v6 = "4d5d0322bc3fee3f" // ctr-ip:2001:db8:1:2::
	const v4 = "f4bd8471333f6d48" // ctr-ip:1.2.3.4
	for ip, want := range map[string]string{
		"2001:db8:1:2:3:4:5:6": v6,
		"2001:db8:1:2::1":      v6,
		"2001:db8:1:2:ffff::9": v6,
		"1.2.3.4":              v4,
		"::ffff:1.2.3.4":       v4,
	} {
		if got := ctrTrackerIpHash(config, ip); got != want {
			t.Fatalf("%s: хэш адреса %q, want %q", ip, got, want)
		}
	}
	if ctrTrackerIpHash(config, "2001:db8:1:3::1") == v6 {
		t.Fatal("другая подсеть /64 должна давать другой хэш")
	}
	if got := ctrTrackerNormalizeIp("garbage"); got != "garbage" {
		t.Fatalf("неразобранный адрес остаётся как есть, got %q", got)
	}
}

// Листинги без раскладки считаются на всех страницах одним типом.
// У category (нефильтрованной), top-content и top-categories страницы 2+
// считаются отдельным типом *_next, в том числе по явному тегу.
func TestCtrTrackerListingPageType(t *testing.T) {
	config := ctrTrackerTestConfig(t)
	cases := []struct {
		name string
		ctx  map[string]any
		want string // пусто — трекер на странице выключен
	}{
		{"category first", map[string]any{"page_template": "category", "page": int64(1), "count": true}, "category"},
		{"category page 2", map[string]any{"page_template": "category", "page": int64(2), "count": true}, "category_next"},
		{"category filtered", map[string]any{"page_template": "category", "page": int64(1)}, ""},
		{"category filtered page 2", map[string]any{"page_template": "category", "page": int64(2)}, ""},
		{"top content first", map[string]any{"page_template": "top-content", "page": int64(1), "count": true}, "top_content"},
		{"top content page 2", map[string]any{"page_template": "top-content", "page": int64(2)}, "top_content_next"},
		{"top categories first", map[string]any{"page_template": "top-categories", "page": int64(1)}, "top_categories"},
		{"top categories page 3", map[string]any{"page_template": "top-categories", "page": int64(3)}, "top_categories_next"},
		// Страницы без раскладки идут в оценку тумбы по сайту.
		{"model", map[string]any{"page_template": "model", "page": int64(1)}, "model"},
		{"channel", map[string]any{"page_template": "channel", "page": int64(1)}, "channel"},
		{"new", map[string]any{"page_template": "new", "page": int64(1)}, "new"},
		{"popular", map[string]any{"page_template": "popular", "page": int64(1)}, "popular"},
		{"long", map[string]any{"page_template": "long", "page": int64(1)}, "long"},
		{"new page 2", map[string]any{"page_template": "new", "page": int64(2)}, "new"},
		{"models list", map[string]any{"page_template": "models", "page": int64(1)}, ""},
		{"search first", map[string]any{"page_template": "search", "page": int64(1)}, "search"},
		{"search page 2", map[string]any{"page_template": "search", "page": int64(2)}, "search"},
		{"content item", map[string]any{"page_template": "content-item", "page": int64(1)}, "related"},
		{"custom", map[string]any{"page_template": "custom/lesbian", "page": int64(1)}, "custom"},
		{"custom page 2", map[string]any{"page_template": "custom/lesbian", "page": int64(2)}, "custom"},
		{"bad template", map[string]any{"page_template": "Weird Name"}, ""},
		// Шаблон сам называет раскладку, которую выводит.
		{"explicit category", map[string]any{"page_template": "custom/lesbian", "page": int64(1), "args": []any{"category", 42}}, "category"},
		{"explicit category page 2", map[string]any{"page_template": "custom/lesbian", "page": int64(2), "args": []any{"category", 42}}, "category_next"},
		{"explicit top content page 3", map[string]any{"page_template": "custom/x", "page": int64(3), "args": []any{"top_content"}}, "top_content_next"},
		{"explicit category without id", map[string]any{"page_template": "custom/lesbian", "page": int64(1), "args": []any{"category", 0}}, ""},
		{"explicit top content", map[string]any{"page_template": "custom/x", "page": int64(1), "args": []any{"top_content"}}, "top_content"},
		{"explicit unknown", map[string]any{"page_template": "custom/x", "page": int64(1), "args": []any{"search"}}, ""},
	}
	for _, tc := range cases {
		args, _ := tc.ctx["args"].([]any)
		html := CtrTrackerTokenHTML(tc.ctx, config, "1.2.3.4", args...)
		if tc.want == "" {
			if html != "" {
				t.Fatalf("%s: трекер не должен включаться, got %q", tc.name, html)
			}
			continue
		}
		start := strings.Index(html, ">") + 1
		end := strings.Index(html, "</script>")
		var cfg struct {
			Token string `json:"token"`
			Api   string `json:"api"`
			Ttl   int64  `json:"ttl"`
		}
		if err := json.Unmarshal([]byte(html[start:end]), &cfg); err != nil {
			t.Fatalf("%s: конфиг скрипта должен быть JSON: %v (%q)", tc.name, err, html)
		}
		if cfg.Api != types.NewConfig().Routes.CtrApi || cfg.Ttl != 1800 {
			t.Fatalf("%s: конфиг должен быть {token, api, ttl}: %q", tc.name, html)
		}
		p := ctrTrackerTokenPayload(t, cfg.Token)
		if p.P != tc.want {
			t.Fatalf("%s: тип страницы %q, want %q", tc.name, p.P, tc.want)
		}
		// id категории остаётся в токене и на страницах 2+.
		if wantList := int32(len(args)-1) * 42; len(args) > 0 && p.L != wantList {
			t.Fatalf("%s: id списка %d, want %d", tc.name, p.L, wantList)
		}
		// Номер страницы пишется только для страниц 2+.
		wantPage := int32(tc.ctx["page"].(int64))
		if wantPage < 2 {
			wantPage = 0
		}
		if p.Pg != wantPage {
			t.Fatalf("%s: номер страницы %d, want %d", tc.name, p.Pg, wantPage)
		}
	}
}
