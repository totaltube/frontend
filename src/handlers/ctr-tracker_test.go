package handlers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/site"
	"sersh.com/totaltube/frontend/types"
)

// ctrTrackerTestRequest собирает запрос с тем контекстом, который хендлеры
// ожидают от роутера (страница 404/500 без него паникует).
func ctrTrackerTestRequest(method, url, body string, config *types.Config) *http.Request {
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, url, strings.NewReader(body))
	} else {
		r = httptest.NewRequest(method, url, nil)
	}
	ctx := r.Context()
	ctx = context.WithValue(ctx, types.ContextKeyConfig, config)
	ctx = context.WithValue(ctx, types.ContextKeyIp, "1.2.3.4")
	ctx = context.WithValue(ctx, types.ContextKeyHostName, "x")
	ctx = context.WithValue(ctx, types.ContextKeyLang, "en")
	ctx = context.WithValue(ctx, types.ContextKeyPath, "/tmp/nonexistent")
	ctx = context.WithValue(ctx, chi.RouteCtxKey, chi.NewRouteContext())
	return r.WithContext(ctx)
}

// ctrTrackerHandToken собирает токен вручную по формату провода: так тест
// заодно проверяет, что фронт принимает именно этот формат.
func ctrTrackerHandToken(secret string, payload map[string]any) string {
	raw, _ := json.Marshal(payload)
	body := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return body + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

type ctrTrackerFakeMinion struct {
	mu     sync.Mutex
	status int
	stop   bool // миньон отвечает 200 с "stop": страницу в учёт не взял
	calls  int
	body   string
	auth   string
}

func TestCtrTrackerApi(t *testing.T) {
	fake := &ctrTrackerFakeMinion{status: http.StatusOK}
	minion := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/ctr-tracker/event" {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		fake.mu.Lock()
		fake.calls++
		fake.body = string(body)
		fake.auth = r.Header.Get("Authorization")
		status, stop := fake.status, fake.stop
		fake.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if stop {
			// Миньон не взял страницу в учёт.
			_, _ = w.Write([]byte(`{"success":true,"value":0,"stop":true}`))
		} else if status == http.StatusOK {
			_, _ = w.Write([]byte(`{"success":true,"value":1}`))
		} else {
			_, _ = w.Write([]byte(`{"success":false,"value":"x"}`))
		}
	}))
	defer minion.Close()

	// Подменяем глобальный конфиг только на время теста: соседние тесты
	// в пакете ходят через тот же internal.Config.
	previousConfig := internal.Config
	t.Cleanup(func() { internal.Config = previousConfig })
	internal.Config = &internal.ConfigT{}
	internal.Config.General.ApiUrl = minion.URL + "/"
	internal.Config.General.ApiSecret = "test-secret"
	internal.Config.General.ApiTimeout = types.Duration(10 * time.Second)
	config := types.NewConfig()
	config.SiteId = 7
	config.General.ApiSecret = "test-secret"

	label := site.CtrTrackerLabel(config, 11)
	events := `[{"ct":"` + label + `","pos":0,"v":1,"c":1}]`
	// Ни один ответ не несёт ни токена, ни просьбы повторить пачку: токен
	// выдаётся только вместе со страницей.
	post := func(body string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		CtrTrackerApi(w, ctrTrackerTestRequest("POST", "http://x/_s/v", body, config))
		if got := w.Body.String(); strings.Contains(got, "token") || strings.Contains(got, "resend") {
			t.Fatalf("response must never carry token/resend, got %d %q", w.Code, got)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("API responses must be no-store")
		}
		return w
	}
	calls := func() int {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return fake.calls
	}
	setStatus := func(s int) {
		fake.mu.Lock()
		fake.status = s
		fake.mu.Unlock()
	}

	// Публичной выдачи токена больше нет: GET отвергается.
	w := httptest.NewRecorder()
	CtrTrackerApi(w, ctrTrackerTestRequest("GET", "http://x/_s/v?page_type=category&list_id=42&group_id=3", "", config))
	if w.Code != http.StatusMethodNotAllowed || strings.Contains(w.Body.String(), "token") {
		t.Fatalf("GET must be rejected, got %d %q", w.Code, w.Body.String())
	}

	// Чужая подпись — 400, в миньон ничего не уходит.
	forged := ctrTrackerHandToken("other-secret", map[string]any{"v": 1, "s": 7, "p": "category", "l": 42, "g": 3, "t": time.Now().Unix(), "n": "0011223344556677", "i": "x"})
	if w = post(`{"token":"` + forged + `","events":` + events + `}`); w.Code != http.StatusBadRequest {
		t.Fatalf("forged token must be 400, got %d %q", w.Code, w.Body.String())
	}
	// Токен другого сайта — тоже 400.
	foreign := ctrTrackerHandToken("test-secret", map[string]any{"v": 1, "s": 8, "p": "category", "l": 42, "g": 3, "t": time.Now().Unix(), "n": "0011223344556677", "i": "x"})
	if w = post(`{"token":"` + foreign + `","events":` + events + `}`); w.Code != http.StatusBadRequest {
		t.Fatalf("foreign site token must be 400, got %d", w.Code)
	}
	// Мусор вместо JSON — 400.
	if w = post(`not json`); w.Code != http.StatusBadRequest {
		t.Fatalf("malformed body must be 400, got %d", w.Code)
	}
	// Слишком большое тело — 413.
	if w = post(`{"token":"` + strings.Repeat("a", 130*1024) + `"}`); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("huge body must be 413, got %d", w.Code)
	}
	if calls() != 0 {
		t.Fatalf("invalid requests must not be forwarded, got %d calls", calls())
	}

	// Токен страницы, которую трекер не считает (в том числе старый "_x"),
	// не принимается.
	for _, p := range []string{"category_x", "models", "index"} {
		unranked := ctrTrackerHandToken("test-secret", map[string]any{"v": 1, "s": 7, "p": p, "l": 42, "g": 3, "t": time.Now().Unix(), "n": "0011223344556677", "i": "x"})
		if w = post(`{"token":"` + unranked + `","events":` + events + `}`); w.Code != http.StatusBadRequest || calls() != 0 {
			t.Fatalf("page type %q must be 400 without forwarding, got %d calls=%d", p, w.Code, calls())
		}
	}

	// Просроченный токен (старше срока жизни, на самой границе срока или из
	// будущего) — 400: его не обменять ни так, ни с refresh от старого скрипта.
	for name, issued := range map[string]time.Time{
		"older than ttl":    time.Now().Add(-31 * time.Minute),
		"inside the margin": time.Now().Add(-29*time.Minute - 30*time.Second),
		"much older":        time.Now().Add(-2 * time.Hour),
		"from the future":   time.Now().Add(2 * time.Minute),
	} {
		expired := ctrTrackerHandToken("test-secret", map[string]any{"v": 1, "s": 7, "p": "top_content", "l": 42, "g": 3, "t": issued.Unix(), "n": "0011223344556677", "i": "x"})
		for _, body := range []string{
			`{"token":"` + expired + `","events":` + events + `}`,
			`{"token":"` + expired + `","refresh":true,"events":` + events + `}`,
			`{"token":"` + expired + `","refresh":true,"events":[]}`,
		} {
			if w = post(body); w.Code != http.StatusBadRequest || w.Body.String() != `{"success":false}` {
				t.Fatalf("%s: token must be 400, got %d %q", name, w.Code, w.Body.String())
			}
		}
	}
	if calls() != 0 {
		t.Fatalf("expired tokens must not be forwarded, got %d calls", calls())
	}

	// Живой токен: пачка уходит один раз, байт в байт и с авторизацией.
	forwarded := func(body string) {
		t.Helper()
		before := calls()
		if w = post(body); w.Code != http.StatusOK || w.Body.String() != `{"success":true}` {
			t.Fatalf("valid POST must succeed, got %d %q", w.Code, w.Body.String())
		}
		fake.mu.Lock()
		gotBody, gotAuth := fake.body, fake.auth
		fake.mu.Unlock()
		if calls() != before+1 || gotBody != body || gotAuth != "Bearer test-secret" {
			t.Fatalf("minion must get the body as is with auth: calls=%d auth=%q\n%s\n!=\n%s", calls()-before, gotAuth, gotBody, body)
		}
	}
	token := site.CtrTrackerToken(config, "category", 42, 3, "1.2.3.4")
	body := `{"token":"` + token + `","events":` + events + `}`
	forwarded(body)
	// Токен, выданный другому адресу (запрос теста идёт с 1.2.3.4), остаётся
	// действительным: клиент мог сменить сеть, не уходя со страницы.
	forwarded(`{"token":"` + site.CtrTrackerToken(config, "category", 42, 3, "9.9.9.9") + `","events":` + events + `}`)
	// refresh от старого скрипта из кэша — обычный запрос: пачка пересылается,
	// токена в ответе нет.
	forwarded(`{"token":"` + token + `","refresh":true,"events":` + events + `}`)
	// Без событий пересылать нечего: 200 без обращения к миньону.
	before := calls()
	for _, empty := range []string{
		`{"token":"` + token + `","events":[]}`,
		`{"token":"` + token + `"}`,
		`{"token":"` + token + `","refresh":true,"events":[]}`,
	} {
		if w = post(empty); w.Code != http.StatusOK || w.Body.String() != `{"success":true}` || calls() != before {
			t.Fatalf("empty events must be 200 without forwarding, got %d %q calls=%d (%s)", w.Code, w.Body.String(), calls()-before, empty)
		}
	}

	// Ответы миньона: 5xx — можно повторить (503), 4xx — окончательно (400).
	setStatus(http.StatusInternalServerError)
	if w = post(body); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("upstream 500 must be 503, got %d", w.Code)
	}
	setStatus(http.StatusBadRequest)
	if w = post(body); w.Code != http.StatusBadRequest {
		t.Fatalf("upstream 400 must be 400, got %d", w.Code)
	}
	// Миньон не взял страницу в учёт: браузер получает отказ и замолкает.
	setStatus(http.StatusOK)
	fake.mu.Lock()
	fake.stop = true
	fake.mu.Unlock()
	if w = post(body); w.Code != http.StatusBadRequest {
		t.Fatalf("minion stop must be 400 for the browser, got %d", w.Code)
	}
}

// Скрипт отдаётся только на GET/HEAD.
func TestCtrTrackerScriptMethods(t *testing.T) {
	w := httptest.NewRecorder()
	CtrTrackerScript(w, httptest.NewRequest("POST", "http://x/_s/v.js", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST to the script must be rejected, got %d", w.Code)
	}
	w = httptest.NewRecorder()
	CtrTrackerScript(w, httptest.NewRequest("GET", "http://x/_s/v.js", nil))
	if w.Code != http.StatusOK || w.Body.Len() == 0 {
		t.Fatalf("GET must return the script, got %d", w.Code)
	}
}
