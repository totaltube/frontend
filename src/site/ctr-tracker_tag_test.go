package site

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flosch/pongo2/v6"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

// Тег {% ctr_tracker %} стоит один раз в layout: в закэшированном HTML он
// оставляет только подписанный маркер, а токен страницы и подключение скрипта
// подставляются на каждый запрос. Проверяем обе половины.
func TestCtrTrackerTagIsDynamic(t *testing.T) {
	config := ctrTrackerTestConfig(t)
	initPongo2ForTest(t)

	tpl, err := pongo2.FromString(`<head>{% ctr_tracker %}</head>`)
	if err != nil {
		t.Fatalf("template must parse: %v", err)
	}
	rendered, err := tpl.ExecuteBytes(pongo2.Context{"config": config, "page_template": "category"})
	if err != nil {
		t.Fatalf("template must render: %v", err)
	}
	// В закэшированном виде токена нет: он на каждый запрос.
	if strings.Contains(string(rendered), `id="_ct"`) {
		t.Fatalf("cached HTML must not contain the token, got %q", rendered)
	}
	if !strings.Contains(string(rendered), `class="_dynamic"`) {
		t.Fatalf("cached HTML must contain a dynamic marker, got %q", rendered)
	}

	// При отдаче маркер раскрывается в токен и подключение скрипта.
	req := httptest.NewRequest("GET", "http://x/category/movie/", nil)
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyIp, "89.23.44.10"))
	out, err := ProcessCachedHTML(rendered, "category", "/tmp/nonexistent", config,
		pongo2.Context{"config": config, "page_template": "category", "page": int64(1), "count": true}, false, httptest.NewRecorder(), req)
	if err != nil {
		t.Fatalf("cached HTML must be processed: %v", err)
	}
	served := string(out)
	if !strings.Contains(served, `id="_ct" type="application/json"`) {
		t.Fatalf("served HTML must contain the token block, got %q", served)
	}
	// Адрес скрипта несёт метку версии (после выкладки кэш CDN не мешает), но
	// не саму версию бинарника.
	if !strings.Contains(served, `src="`+types.NewConfig().Routes.CtrScript+`?v=`) || strings.Contains(served, "v="+internal.Version) {
		t.Fatalf("served HTML must load the tracker script, got %q", served)
	}

	// Выключенный трекер не оставляет в странице ничего.
	disabled := types.NewConfig()
	disabled.SiteId = 7
	disabled.Routes.CtrApi = "-"
	out, err = ProcessCachedHTML(rendered, "category", "/tmp/nonexistent", disabled,
		pongo2.Context{"config": disabled, "page_template": "category", "page": int64(1), "count": true}, false, httptest.NewRecorder(), req)
	if err != nil {
		t.Fatalf("cached HTML must be processed: %v", err)
	}
	if strings.Contains(string(out), `id="_ct"`) {
		t.Fatalf("disabled tracker must render nothing, got %q", out)
	}
}

// Кастомная страница сама называет раскладку: тип и id списка едут в
// подписанном маркере и попадают в токен при отдаче.
func TestCtrTrackerTagExplicitList(t *testing.T) {
	config := ctrTrackerTestConfig(t)
	initPongo2ForTest(t)

	for _, bad := range []string{`{% ctr_tracker category %}`, `{% ctr_tracker search %}`, `{% ctr_tracker top_content=1 %}`} {
		if _, err := pongo2.FromString(bad); err == nil {
			t.Fatalf("%s must not parse", bad)
		}
	}
	tpl, err := pongo2.FromString(`{% ctr_tracker category=cat.id %}`)
	if err != nil {
		t.Fatalf("template must parse: %v", err)
	}
	ctx := pongo2.Context{"config": config, "page_template": "custom/niche", "page": int64(1), "cat": map[string]any{"id": 42}}
	rendered, err := tpl.ExecuteBytes(ctx)
	if err != nil {
		t.Fatalf("template must render: %v", err)
	}
	ctx["ctr_tracker"] = CtrTrackerTag(ctx, "1.2.3.4")
	served := string(InsertDynamic(rendered, "/tmp/nonexistent", ctx))

	// Два тега на странице (общий в layout и явный): скрипт один, в каком бы
	// порядке они ни стояли; общий тег после явного не пишет ничего.
	for _, both := range []struct {
		tpl    string
		blocks int
	}{
		{`{% ctr_tracker %}{% ctr_tracker category=cat.id %}`, 2},
		{`{% ctr_tracker category=cat.id %}{% ctr_tracker %}`, 1},
	} {
		tpl2, err := pongo2.FromString(both.tpl)
		if err != nil {
			t.Fatalf("template must parse: %v", err)
		}
		raw, err := tpl2.ExecuteBytes(ctx)
		if err != nil {
			t.Fatalf("template must render: %v", err)
		}
		ctx["ctr_tracker"] = CtrTrackerTag(ctx, "1.2.3.4")
		out := string(InsertDynamic(raw, "/tmp/nonexistent", ctx))
		if n := strings.Count(out, `<script defer`); n != 1 {
			t.Fatalf("%s: script must be included once, got %d in %q", both.tpl, n, out)
		}
		if n := strings.Count(out, `type="application/json"`); n != both.blocks || !strings.Contains(out, `id="_ctl"`) {
			t.Fatalf("%s: want %d token blocks with _ctl, got %q", both.tpl, both.blocks, out)
		}
	}
	start := strings.Index(served, `"token":"`)
	if start < 0 {
		t.Fatalf("served HTML must contain the token, got %q", served)
	}
	token := served[start+len(`"token":"`):]
	token = token[:strings.Index(token, `"`)]
	if p := ctrTrackerTokenPayload(t, token); p.P != "category" || p.L != 42 {
		t.Fatalf("token must be category/42, got %+v", p)
	}
	// Свой id, чтобы скрипт предпочёл этот токен общему тегу из layout.
	if !strings.Contains(served, `id="_ctl" type="application/json"`) || strings.Contains(served, `id="_ct"`) {
		t.Fatalf("explicit tag must use id _ctl, got %q", served)
	}
	// В отдаваемом скрипте поиск явного блока идёт раньше общего.
	script := string(CtrTrackerScriptBytes())
	explicit, common := strings.Index(script, `_ctl`), strings.Index(script, `getElementById("_ct")`)
	if common < 0 {
		common = strings.Index(script, `getElementById('_ct')`)
	}
	if explicit < 0 || common < 0 || explicit > common {
		t.Fatalf("script must look for _ctl before _ct, got %d and %d", explicit, common)
	}
}

// Проверяет ctr(item) на реальных объектах из обработчика: pongo2 передаёт
// аргументы по-разному в зависимости от типа, а метка нужна подписанная и
// стабильная, иначе шаблон отрендерит пустой data-ct.
func TestCtrTrackerLabelInTemplate(t *testing.T) {
	config := ctrTrackerTestConfig(t)

	tpl, err := pongo2.FromString(`{% for item in items %}[{{ ctr(item) }}]{% endfor %}`)
	if err != nil {
		t.Fatalf("template must parse: %v", err)
	}
	items := []*types.CategoryResult{{Id: 101}, {Id: 202}}
	// ctr() живёт в контексте шаблона, который строит сайт (generateContext),
	// поэтому проверяем именно через него, а не через голый pongo2.Context.
	ctx := generateContext("category", "/tmp/nonexistent", pongo2.Context{
		"config": config,
		"lang":   &types.Language{Id: "en"},
		"host":   "x",
	})
	ctx["items"] = items
	out, err := tpl.ExecuteBytes(ctx)
	if err != nil {
		t.Fatalf("template must render: %v", err)
	}
	want := "[" + CtrTrackerLabel(config, 101) + "][" + CtrTrackerLabel(config, 202) + "]"
	if string(out) != want {
		t.Fatalf("ctr(item) должен давать подписанную метку:\n%q\n!=\n%q", out, want)
	}

	// Тумбы видео в списках (content.Items) — *types.ContentResult.
	ctx["items"] = []*types.ContentResult{{Id: 303}, {Id: 404}}
	out, err = tpl.ExecuteBytes(ctx)
	if err != nil {
		t.Fatalf("template must render: %v", err)
	}
	want = "[" + CtrTrackerLabel(config, 303) + "][" + CtrTrackerLabel(config, 404) + "]"
	if string(out) != want {
		t.Fatalf("ctr(item) для видео должен давать подписанную метку:\n%q\n!=\n%q", out, want)
	}
}
