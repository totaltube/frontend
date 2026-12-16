package site

import (
	"strings"
	"testing"
)

// Пока id сайта на миньоне неизвестен (миньон сайта не ответил на старте),
// трекер не выдаёт токенов и меток с нулевым id — миньон их отвергает, — а
// страница кэшируется под отдельным временным ключом и не занимает место
// готовой страницы. Когда id загружен, ключ прежний.
func TestCtrTrackerUnknownSiteId(t *testing.T) {
	config := ctrTrackerTestConfig(t)
	config.SiteId = 0

	if got := CtrTrackerToken(config, "category", 42, 3, "1.2.3.4"); got != "" {
		t.Fatalf("token without site id: %q", got)
	}
	if got := CtrTrackerLabel(config, 12345); got != "" {
		t.Fatalf("label without site id: %q", got)
	}
	if got := CtrTrackerTokenHTML(map[string]any{"page_template": "category", "page": int64(1), "count": true}, config, "1.2.3.4"); got != "" {
		t.Fatalf("tracker block without site id: %q", got)
	}
	pending := HTMLCacheKey("page:x", config)
	if !strings.HasSuffix(pending, ":ctr_no_site_id") {
		t.Fatalf("key without site id = %q", pending)
	}

	config.SiteId = 7
	ready := HTMLCacheKey("page:x", config)
	if ready == pending || ready != "page:x"+MinContentCacheSuffix(config) {
		t.Fatalf("key with site id = %q (pending %q)", ready, pending)
	}
	if CtrTrackerLabel(config, 12345) == "" || CtrTrackerToken(config, "category", 42, 3, "1.2.3.4") == "" {
		t.Fatal("tracker must work once the site id is known")
	}

	// Выключенный трекер ключ не меняет и без id.
	config.SiteId = 0
	config.Routes.CtrApi = "-"
	if got := HTMLCacheKey("page:x", config); got != "page:x"+MinContentCacheSuffix(config) {
		t.Fatalf("disabled tracker key = %q", got)
	}
}
