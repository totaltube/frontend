package site

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flosch/pongo2/v6"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

func setupPrehookEnv(t *testing.T) (dir string, cfg *types.Config, ctx pongo2.Context, rec *httptest.ResponseRecorder, req *http.Request) {
	t.Helper()
	previous := internal.Config
	internal.Config = &internal.ConfigT{}
	internal.Config.General.SearchPowSecret = "test-pow-secret"
	t.Cleanup(func() { internal.Config = previous })

	dir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "extensions"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg = types.NewConfig()
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "http://test.com/video/slug.html", nil)
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyIp, "203.0.113.10"))
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyConfig, cfg))
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyHostName, "test.com"))
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyLang, "en"))
	req = req.WithContext(context.WithValue(req.Context(), types.ContextKeyPath, dir))
	ctx = pongo2.Context{
		"lang":    &types.Language{Id: "en"},
		"host":    "test.com",
		"config":  cfg,
		"params":  map[string]string{"slug": "slug"},
		"query":   map[string]string{},
		"cookies": map[string]string{},
		"headers": map[string]string{},
		"ip":      "203.0.113.10",
		"page":    int64(1),
	}
	return
}

func writePrehook(t *testing.T, dir, name, source string) {
	t.Helper()
	path := filepath.Join(dir, "extensions", name)
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPrehookNoFilePassesThrough(t *testing.T) {
	dir, cfg, ctx, rec, req := setupPrehookEnv(t)
	if _, handled := RunPreHooks(rec, req, "content_item", dir, cfg, ctx); handled {
		t.Fatal("no prehook file must pass through")
	}
}

func TestPrehookEmptyRenderPassesThrough(t *testing.T) {
	dir, cfg, ctx, rec, req := setupPrehookEnv(t)
	writePrehook(t, dir, "prehook-content_item.js", "function render() {}\n")
	if _, handled := RunPreHooks(rec, req, "content_item", dir, cfg, ctx); handled {
		t.Fatal("empty render() must pass through")
	}
}

func TestPrehookStringStops(t *testing.T) {
	dir, cfg, ctx, rec, req := setupPrehookEnv(t)
	writePrehook(t, dir, "prehook-content_item.js", `
function render() {
    add_header("X-Prehook", "yes")
    return "STOPPED"
}
`)
	resp, handled := RunPreHooks(rec, req, "content_item", dir, cfg, ctx)
	if !handled {
		t.Fatal("string render() must stop")
	}
	if string(resp.Data) != "STOPPED" {
		t.Fatalf("body = %q", resp.Data)
	}
	if resp.Headers.Get("X-Prehook") != "yes" {
		t.Fatalf("missing X-Prehook, headers=%v", resp.Headers)
	}
}

func TestPrehookCustomSendStatusAndHeaders(t *testing.T) {
	dir, cfg, ctx, rec, req := setupPrehookEnv(t)
	writePrehook(t, dir, "prehook-content_item.js", `
function render() {
    return custom_send("nope", "status", 403, "X-Robots-Tag", "noindex")
}
`)
	resp, handled := RunPreHooks(rec, req, "content_item", dir, cfg, ctx)
	if !handled {
		t.Fatal("custom_send must stop")
	}
	if resp.Code != 403 || string(resp.Data) != "nope" {
		t.Fatalf("code=%d body=%q", resp.Code, resp.Data)
	}
	if resp.Headers.Get("X-Robots-Tag") != "noindex" {
		t.Fatalf("headers=%v", resp.Headers)
	}
}

func TestPrehookFilenameMismatchIgnored(t *testing.T) {
	dir, cfg, ctx, rec, req := setupPrehookEnv(t)
	writePrehook(t, dir, "prehook-category.js", `function render() { return "NO" }`)
	if _, handled := RunPreHooks(rec, req, "content_item", dir, cfg, ctx); handled {
		t.Fatal("prehook-category.js must not apply to content_item")
	}
}

func TestPrehookRoutesFunction(t *testing.T) {
	dir, cfg, ctx, rec, req := setupPrehookEnv(t)
	writePrehook(t, dir, "prehook-gate.js", `
function routes() { return ["content_item", "category"] }
function render() { return "GATED" }
`)
	resp, handled := RunPreHooks(rec, req, "content_item", dir, cfg, ctx)
	if !handled || string(resp.Data) != "GATED" {
		t.Fatalf("routes() must attach to content_item, handled=%v body=%q", handled, resp.Data)
	}
	ctx2 := pongo2.Context{}
	for k, v := range ctx {
		ctx2[k] = v
	}
	if _, handled := RunPreHooks(httptest.NewRecorder(), req, "model", dir, cfg, ctx2); handled {
		t.Fatal("routes() must not attach to model")
	}
}

func TestPrehookBrokenJSFailsOpen(t *testing.T) {
	dir, cfg, ctx, rec, req := setupPrehookEnv(t)
	writePrehook(t, dir, "prehook-content_item.js", "function render() { throw new Error('boom') }\n")
	if _, handled := RunPreHooks(rec, req, "content_item", dir, cfg, ctx); handled {
		t.Fatal("broken render() must fail open")
	}
}

func TestPrehookRequirePowReturns403(t *testing.T) {
	dir, cfg, ctx, rec, req := setupPrehookEnv(t)
	writePrehook(t, dir, "prehook-content_item.js", `
function render() {
    var pending = require_pow({bits: 12, ttl: 0})
    if (pending) return pending
}
`)
	resp, handled := RunPreHooks(rec, req, "content_item", dir, cfg, ctx)
	if !handled {
		t.Fatal("require_pow must stop the request")
	}
	if resp.Code != http.StatusForbidden {
		t.Fatalf("challenge status = %d, want 403", resp.Code)
	}
	if !strings.Contains(string(resp.Data), "Verifying your browser") {
		t.Fatalf("body is not the interstitial: %q", resp.Data)
	}
	if resp.Headers.Get("Cache-Control") != "private,no-store" {
		t.Fatalf("Cache-Control = %q", resp.Headers.Get("Cache-Control"))
	}
	if rec.Header().Get("Set-Cookie") == "" {
		t.Fatal("session cookie must be set on the recorder")
	}
}
