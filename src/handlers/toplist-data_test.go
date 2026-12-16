package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

func toplistTestItem(formats ...types.ThumbFormat) *types.ContentResult {
	best := int16(0)
	return &types.ContentResult{
		ThumbsServer: "https://thumbs.example.test",
		ThumbsPath:   "/thumbs/1/2/3",
		BestThumb:    &best,
		ThumbFormats: formats,
	}
}

func TestToplistThumbsPicksConfiguredFormat(t *testing.T) {
	item := toplistTestItem(
		types.ThumbFormat{Name: "s", Type: "jpg", Amount: 5},
		types.ThumbFormat{Name: "o", Type: "webp", Amount: 5},
		types.ThumbFormat{Name: "n", Type: "jpg", Amount: 5, Retina: true},
		types.ThumbFormat{Name: "m", Type: "webp", Amount: 5, Retina: true},
	)

	thumb, hiresThumb := toplistThumbs(item, []string{"n", "m"})

	if want := "https://thumbs.example.test/thumbs/1/2/3/thumb-n.0.jpg"; thumb != want {
		t.Fatalf("thumb = %q, want %q", thumb, want)
	}
	if want := "https://thumbs.example.test/thumbs/1/2/3/thumb-n.0@2x.jpg"; hiresThumb != want {
		t.Fatalf("hires thumb = %q, want %q", hiresThumb, want)
	}
}

func TestToplistThumbsFallsBackToNextConfiguredFormat(t *testing.T) {
	item := toplistTestItem(
		types.ThumbFormat{Name: "o", Type: "webp", Amount: 3},
		types.ThumbFormat{Name: "m", Type: "webp", Amount: 3, Retina: true},
	)

	thumb, hiresThumb := toplistThumbs(item, []string{"n", "m"})

	if want := "https://thumbs.example.test/thumbs/1/2/3/thumb-m.0.webp"; thumb != want {
		t.Fatalf("thumb = %q, want %q", thumb, want)
	}
	if want := "https://thumbs.example.test/thumbs/1/2/3/thumb-m.0@2x.webp"; hiresThumb != want {
		t.Fatalf("hires thumb = %q, want %q", hiresThumb, want)
	}
}

func TestToplistThumbsWithoutConfiguredFormatsUsesFirstItemFormat(t *testing.T) {
	item := toplistTestItem(types.ThumbFormat{Name: "o", Type: "webp", Amount: 2})

	thumb, hiresThumb := toplistThumbs(item, nil)

	if want := "https://thumbs.example.test/thumbs/1/2/3/thumb-o.0.webp"; thumb != want {
		t.Fatalf("thumb = %q, want %q", thumb, want)
	}
	if hiresThumb != "" {
		t.Fatalf("hires thumb = %q, want empty for non retina format", hiresThumb)
	}
}

func TestToplistThumbsWithoutMatchingFormatUsesFirstItemFormat(t *testing.T) {
	item := toplistTestItem(
		types.ThumbFormat{Name: "s", Type: "jpg", Amount: 4},
		types.ThumbFormat{Name: "n", Type: "jpg", Amount: 4},
	)

	thumb, _ := toplistThumbs(item, []string{"q", "z"})

	if want := "https://thumbs.example.test/thumbs/1/2/3/thumb-s.0.jpg"; thumb != want {
		t.Fatalf("thumb = %q, want %q", thumb, want)
	}
}

// toplistTestConfig serves a minion api stub with one content item that has the
// formats s, o, n and m, so format selection is observable end to end. When an
// observedLang pointer is passed, the stub records the lang query param it receives.
func toplistTestConfig(t *testing.T, host string, formats []string, observedLang ...*string) *types.Config {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(observedLang) > 0 && observedLang[0] != nil {
			*observedLang[0] = r.URL.Query().Get("lang")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"value":{"total":1,"items":[{"id":123,"slug":"some-slug","title":"Some title",
			"thumbs_server":"https://thumbs.example.test","thumbs_path":"/thumbs/1/2/3","best_thumb":0,
			"thumb_formats":[
				{"name":"s","type":"jpg","amount":4,"width":160,"height":90},
				{"name":"o","type":"webp","amount":4,"width":160,"height":90},
				{"name":"n","type":"jpg","amount":4,"width":320,"height":180,"retina":true},
				{"name":"m","type":"webp","amount":4,"width":320,"height":180,"retina":true}
			]}]}}`))
	}))
	t.Cleanup(server.Close)

	config := types.NewConfig()
	config.Hostname = host
	config.General.ApiUrl = server.URL + "/"
	config.General.ApiSecret = "test-secret"
	config.General.ToplistThumbFormats = formats
	return config
}

func serveToplistData(t *testing.T, config *types.Config, rawQuery ...string) types.ToplistResults {
	t.Helper()

	query := "nocache=true"
	if len(rawQuery) > 0 && rawQuery[0] != "" {
		query = rawQuery[0]
	}
	req := httptest.NewRequest(http.MethodGet, config.General.ToplistDataUrl+"?"+query, nil)
	ctx := context.WithValue(req.Context(), types.ContextKeyConfig, config)
	ctx = context.WithValue(ctx, types.ContextKeyHostName, config.Hostname)
	ctx = context.WithValue(ctx, types.ContextKeyIp, "127.0.0.1")

	recorder := httptest.NewRecorder()
	ToplistData.ServeHTTP(recorder, req.WithContext(ctx))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	var results types.ToplistResults
	if err := json.Unmarshal(recorder.Body.Bytes(), &results); err != nil {
		t.Fatalf("decode toplist data: %v, body %s", err, recorder.Body.String())
	}
	if len(results.Items) != 1 {
		t.Fatalf("items = %d, want 1, body %s", len(results.Items), recorder.Body.String())
	}
	return results
}

func TestToplistDataPublishesConfiguredFormat(t *testing.T) {
	config := toplistTestConfig(t, "toplist-formats.example.test", []string{"n", "m"})

	item := serveToplistData(t, config).Items[0]

	if want := "https://thumbs.example.test/thumbs/1/2/3/thumb-n.0.jpg"; item.Thumb != want {
		t.Fatalf("thumb = %q, want %q", item.Thumb, want)
	}
	if want := "https://thumbs.example.test/thumbs/1/2/3/thumb-n.0@2x.jpg"; item.HiresThumb != want {
		t.Fatalf("hires thumb = %q, want %q", item.HiresThumb, want)
	}
}

func TestToplistDataWithoutConfiguredFormatsPublishesFirstItemFormat(t *testing.T) {
	config := toplistTestConfig(t, "toplist-default.example.test", nil)

	item := serveToplistData(t, config).Items[0]

	if want := "https://thumbs.example.test/thumbs/1/2/3/thumb-s.0.jpg"; item.Thumb != want {
		t.Fatalf("thumb = %q, want %q", item.Thumb, want)
	}
	if item.HiresThumb != "" {
		t.Fatalf("hires thumb = %q, want empty for non retina format", item.HiresThumb)
	}
}

func TestToplistDataPublishesAllThumbSizes(t *testing.T) {
	config := toplistTestConfig(t, "toplist-sizes.example.test", []string{"n"})
	item := serveToplistData(t, config).Items[0]
	want := []types.ToplistThumb{
		{Url: "https://thumbs.example.test/thumbs/1/2/3/thumb-s.0.jpg", Width: 160, Height: 90},
		{Url: "https://thumbs.example.test/thumbs/1/2/3/thumb-o.0.webp", Width: 160, Height: 90},
		{Url: "https://thumbs.example.test/thumbs/1/2/3/thumb-n.0.jpg", Width: 320, Height: 180},
		{Url: "https://thumbs.example.test/thumbs/1/2/3/thumb-n.0@2x.jpg", Width: 640, Height: 360},
		{Url: "https://thumbs.example.test/thumbs/1/2/3/thumb-m.0.webp", Width: 320, Height: 180},
		{Url: "https://thumbs.example.test/thumbs/1/2/3/thumb-m.0@2x.webp", Width: 640, Height: 360},
	}
	if !reflect.DeepEqual(item.Thumbs, want) {
		t.Fatalf("thumbs = %#v, want %#v", item.Thumbs, want)
	}
}

func TestToplistThumbVariantsUseSelectedFrame(t *testing.T) {
	item := toplistTestItem(types.ThumbFormat{Name: "n", Type: "jpg", Width: 320, Height: 180, Amount: 4, Retina: true})
	best := int16(2)
	item.BestThumb = &best
	want := []types.ToplistThumb{
		{Url: "https://thumbs.example.test/thumbs/1/2/3/thumb-n.2.jpg", Width: 320, Height: 180},
		{Url: "https://thumbs.example.test/thumbs/1/2/3/thumb-n.2@2x.jpg", Width: 640, Height: 360},
	}
	if got := toplistThumbVariants(item); !reflect.DeepEqual(got, want) {
		t.Fatalf("thumbs = %#v, want %#v", got, want)
	}
}

func TestToplistThumbVariantsWithoutFormats(t *testing.T) {
	thumbs := toplistThumbVariants(toplistTestItem())
	data, err := json.Marshal(thumbs)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "[]" {
		t.Fatalf("thumbs JSON = %s, want []", data)
	}
}

func TestToplistDataFallsBackToDefaultLanguageForUnavailableRequest(t *testing.T) {
	var backendLang string
	config := toplistTestConfig(t, "toplist-lang-unavailable.example.test", nil, &backendLang)
	config.General.MultiLanguage = true
	config.General.DefaultLanguage = "en"
	config.General.LanguagesAvailable = []string{"en"}

	item := serveToplistData(t, config, "lang=ru&nocache=true").Items[0]

	t.Logf("content_data.url = %q, backend lang = %q", item.ContentData.Url, backendLang)
	if want := "https://toplist-lang-unavailable.example.test/en/content/default/some-slug"; item.ContentData.Url != want {
		t.Fatalf("url = %q, want %q", item.ContentData.Url, want)
	}
	if backendLang != "en" {
		t.Fatalf("backend lang = %q, want %q", backendLang, "en")
	}
}

func TestToplistDataKeepsSupportedLanguage(t *testing.T) {
	var backendLang string
	config := toplistTestConfig(t, "toplist-lang-supported.example.test", nil, &backendLang)
	config.General.MultiLanguage = true
	config.General.DefaultLanguage = "en"
	config.General.LanguagesAvailable = []string{"en", "ru"}

	item := serveToplistData(t, config, "lang=ru&nocache=true").Items[0]

	t.Logf("content_data.url = %q, backend lang = %q", item.ContentData.Url, backendLang)
	if want := "https://toplist-lang-supported.example.test/ru/content/default/some-slug"; item.ContentData.Url != want {
		t.Fatalf("url = %q, want %q", item.ContentData.Url, want)
	}
	if backendLang != "ru" {
		t.Fatalf("backend lang = %q, want %q", backendLang, "ru")
	}
}

func TestToplistDataIgnoresLanguageWhenNotMultilingual(t *testing.T) {
	var backendLang string
	config := toplistTestConfig(t, "toplist-lang-monolingual.example.test", nil, &backendLang)
	config.General.MultiLanguage = false
	config.General.DefaultLanguage = "en"
	config.General.LanguagesAvailable = []string{"en", "ru"}

	item := serveToplistData(t, config, "lang=ru&nocache=true").Items[0]

	t.Logf("content_data.url = %q, backend lang = %q", item.ContentData.Url, backendLang)
	if want := "https://toplist-lang-monolingual.example.test/content/default/some-slug"; item.ContentData.Url != want {
		t.Fatalf("url = %q, want %q", item.ContentData.Url, want)
	}
	if backendLang != "en" {
		t.Fatalf("backend lang = %q, want %q", backendLang, "en")
	}
}

func TestToplistDataUsesDefaultLanguageWhenLangMissing(t *testing.T) {
	var backendLang string
	config := toplistTestConfig(t, "toplist-lang-default.example.test", nil, &backendLang)
	config.General.MultiLanguage = true
	config.General.DefaultLanguage = "en"
	config.General.LanguagesAvailable = []string{"en", "ru"}

	item := serveToplistData(t, config).Items[0]

	t.Logf("content_data.url = %q, backend lang = %q", item.ContentData.Url, backendLang)
	if want := "https://toplist-lang-default.example.test/en/content/default/some-slug"; item.ContentData.Url != want {
		t.Fatalf("url = %q, want %q", item.ContentData.Url, want)
	}
	if backendLang != "en" {
		t.Fatalf("backend lang = %q, want %q", backendLang, "en")
	}
}

func TestToplistDataNormalizesChineseLanguage(t *testing.T) {
	previous := internal.GetLanguages(nil)
	internal.InitLanguages(append(append([]types.Language{}, previous...),
		types.Language{Id: "zh-Hans", Name: "Chinese", Locale: "zh_Hans"}))
	t.Cleanup(func() { internal.InitLanguages(previous) })

	var backendLang string
	config := toplistTestConfig(t, "toplist-lang-chinese.example.test", nil, &backendLang)
	config.General.MultiLanguage = true
	config.General.DefaultLanguage = "en"
	config.General.LanguagesAvailable = []string{"en", "zh-Hans"}

	item := serveToplistData(t, config, "lang=zh&nocache=true").Items[0]

	t.Logf("content_data.url = %q, backend lang = %q", item.ContentData.Url, backendLang)
	if want := "https://toplist-lang-chinese.example.test/zh-Hans/content/default/some-slug"; item.ContentData.Url != want {
		t.Fatalf("url = %q, want %q", item.ContentData.Url, want)
	}
	if backendLang != "zh-Hans" {
		t.Fatalf("backend lang = %q, want %q", backendLang, "zh-Hans")
	}
}

func TestToplistDataUsesLanguageDomain(t *testing.T) {
	for _, tc := range []struct {
		name, host, lang, domain, want, backendLang string
	}{
		{"main_to_ru", "pornhat.example.test", "ru", "ru.pornhat.example.test:dedicated", "https://ru.pornhat.example.test/video/some-slug", "ru"},
		{"ru_to_en", "ru.pornhat.example.test", "en", "ru.pornhat.example.test:dedicated", "https://pornhat.example.test/video/some-slug", "en"},
		{"ru_to_de", "ru.pornhat.example.test", "de", "ru.pornhat.example.test:dedicated", "https://de.pornhat.example.test/video/some-slug", "de"},
		{"alias", "pornhat.example.test", "ru", "ru.pornhat.example.test", "https://ru.pornhat.example.test/ru/video/some-slug", "ru"},
		{"no_language_domain", "ru.pornhat.example.test", "de", "ru.pornhat.example.test:dedicated", "https://pornhat.example.test/de/video/some-slug", "de"},
		{"unsupported_language", "ru.pornhat.example.test", "fr", "ru.pornhat.example.test:dedicated", "https://pornhat.example.test/video/some-slug", "en"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var backendLang string
			config := toplistTestConfig(t, tc.host, nil, &backendLang)
			config.General.MultiLanguage = true
			config.General.DefaultLanguage = "en"
			config.General.NoRedirectDefaultLanguage = true
			config.General.LanguagesAvailable = []string{"en", "ru", "de"}
			config.Routes.ContentItem = "/video/{slug}"
			config.LanguageDomains = map[string]string{"default": "pornhat.example.test", "ru": tc.domain}
			if tc.name == "ru_to_de" {
				config.LanguageDomains["de"] = "de.pornhat.example.test:dedicated"
			}
			item := serveToplistData(t, config, "lang="+tc.lang+"&nocache=true").Items[0]
			t.Logf("request host = %q, content_data.url = %q, backend lang = %q", tc.host, item.ContentData.Url, backendLang)
			if item.ContentData.Url != tc.want {
				t.Errorf("url = %q, want %q", item.ContentData.Url, tc.want)
			}
			if backendLang != tc.backendLang {
				t.Errorf("backend lang = %q, want %q", backendLang, tc.backendLang)
			}
		})
	}
}
