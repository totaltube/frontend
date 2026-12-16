package handlers

import (
	"context"
	"net/http/httptest"
	"testing"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

// Копия запроса для страницы 404 не должна занимать память группы настоящего запроса.
func TestSanitize404RequestOwnCountryGroupMemo(t *testing.T) {
	r := httptest.NewRequest("GET", "/missing?x=1", nil)
	r.Header.Set("Accept-Language", "hi")
	ctx := context.WithValue(r.Context(), types.ContextKeyIp, "10.0.0.1")
	r = r.WithContext(internal.WithCountryGroupMemo(ctx))

	safe := sanitize404Request(r)
	own := r.Context().Value(types.ContextKeyCountryGroupMemo)
	cloned := safe.Context().Value(types.ContextKeyCountryGroupMemo)
	if own == nil || cloned == nil {
		t.Fatalf("memo missing: request %v, clone %v", own, cloned)
	}
	if own == cloned {
		t.Fatal("sanitized clone shares the request's country group memo")
	}
	if ip := safe.Context().Value(types.ContextKeyIp); ip != "127.0.0.1" {
		t.Fatalf("clone ip = %v", ip)
	}
}
