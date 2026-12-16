package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// ?nocache=1 must not only bypass the cache read but also replace the stored
// page, so the next request without nocache gets the fresh render.
func TestNocacheRefreshesStoredPage(t *testing.T) {
	var title atomic.Value
	title.Store("Old Title")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"value":{"id":7,"slug":"refresh","title":"` + title.Load().(string) + `","type":"static-page"}}`))
	}))
	t.Cleanup(server.Close)
	config := newStaticPageConfig(server.URL)
	config.Hostname = peekerHost("nocache-refresh")
	sitePath := newStaticPageSite(t)

	body := func(target string) string {
		t.Helper()
		rr := serveStaticPageRequest(t, config, sitePath, target)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", target, rr.Code, rr.Body.String())
		}
		return rr.Body.String()
	}

	if b := body("/blog-page/refresh"); !strings.Contains(b, "Old Title") {
		t.Fatalf("warm: %s", b)
	}
	if err := drainCacheStore(); err != nil {
		t.Fatal(err)
	}
	title.Store("New Title")
	if b := body("/blog-page/refresh"); !strings.Contains(b, "Old Title") {
		t.Fatalf("cached request must still serve old page: %s", b)
	}
	if b := body("/blog-page/refresh?nocache=1"); !strings.Contains(b, "New Title") {
		t.Fatalf("nocache: %s", b)
	}
	if b := body("/blog-page/refresh"); !strings.Contains(b, "New Title") {
		t.Fatalf("right after nocache: %s", b)
	}
	if err := drainCacheStore(); err != nil {
		t.Fatal(err)
	}
	if b := body("/blog-page/refresh"); !strings.Contains(b, "New Title") {
		t.Fatalf("after store flush: %s", b)
	}
}
