package site

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flosch/pongo2/v6"
	"sersh.com/totaltube/frontend/helpers"
	"sersh.com/totaltube/frontend/types"
)

// TestProcessCachedHTMLAppliesDynamicProcessing proves the cached fast path
// re-evaluates per-request dynamic placeholders exactly like ParseTemplate does
// on cache hits: the stored HTML keeps the placeholder tag, and the served
// output reflects the CURRENT request (not the one that rendered the cache).
func TestProcessCachedHTMLAppliesDynamicProcessing(t *testing.T) {
	config := types.NewConfig()
	req := httptest.NewRequest("GET", "http://x/search/a", nil)
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyIp, "89.23.44.10"))
	out, err := ProcessCachedHTML(
		[]byte(`<data class="_dynamic" value="short">`+SignDynamicPayload(helpers.Base64([]byte("ip")))+`</data>`),
		"search", "/tmp/nonexistent", config, pongo2.Context{}, false, httptest.NewRecorder(), req,
	)
	if err != nil {
		t.Fatalf("ProcessCachedHTML failed: %v", err)
	}
	if strings.Contains(string(out), "warm.ip.value") || !strings.Contains(string(out), "89.23.44.10") {
		t.Fatalf("dynamic placeholder must be re-evaluated per request, got %q", out)
	}
}

// TestProcessCachedHTMLRejectsUnsignedMarkers proves untrusted content cannot
// inject executable dynamic blocks: only HMAC-signed markers are evaluated.
func TestProcessCachedHTMLRejectsUnsignedMarkers(t *testing.T) {
	config := types.NewConfig()
	req := httptest.NewRequest("GET", "http://x/search/a", nil)
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyIp, "89.23.44.10"))
	for _, marker := range []string{
		// unsigned legacy payload
		`<data class="_dynamic" value="short">` + helpers.Base64([]byte("ip")) + `</data>`,
		// unsigned full-template payload
		`<data class="_dynamic" value="inner">` + helpers.Base64([]byte(`{{ ip }}`)) + `</data>`,
		// legacy hand-written bare-expression form
		`<data class="_dynamic" value="ip">{{ ip }}</data>`,
	} {
		out, err := ProcessCachedHTML(
			[]byte(marker),
			"search", "/tmp/nonexistent", config, pongo2.Context{}, false, httptest.NewRecorder(), req,
		)
		if err != nil {
			t.Fatalf("ProcessCachedHTML failed for %q: %v", marker, err)
		}
		if strings.Contains(string(out), "89.23.44.10") {
			t.Fatalf("unsigned marker must not be evaluated, got %q", out)
		}
	}
}

// TestProcessCachedHTMLRecoversPanics proves the cached fast path cannot crash
// the request when per-request dynamic processing panics (here: the dynamic
// context requires ContextKeyIp, which is absent): the panic is converted into
// an error instead of propagating.
func TestProcessCachedHTMLRecoversPanics(t *testing.T) {
	config := types.NewConfig()
	req := httptest.NewRequest("GET", "http://x/search/a", nil) // no ContextKeyIp
	_, err := ProcessCachedHTML(
		[]byte(`<data class="_dynamic" value="short">`+SignDynamicPayload(helpers.Base64([]byte("ip")))+`</data>`),
		"search", "/tmp/nonexistent", config, pongo2.Context{}, false, httptest.NewRecorder(), req,
	)
	if err == nil {
		t.Fatal("ProcessCachedHTML must convert the missing-IP panic into an error")
	}
}
