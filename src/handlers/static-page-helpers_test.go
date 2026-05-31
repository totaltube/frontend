package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

func staticPageHelperTestConfig(t *testing.T, handler http.HandlerFunc) *types.Config {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	previousConfig := internal.Config
	internal.Config = &internal.ConfigT{
		General: internal.General{
			ApiUrl:     server.URL + "/",
			ApiSecret:  "test-secret",
			ApiTimeout: types.Duration(5 * time.Second),
		},
	}
	t.Cleanup(func() {
		internal.Config = previousConfig
	})

	config := types.NewConfig()
	config.Hostname = "example.test"
	config.General.ApiUrl = server.URL + "/"
	config.General.ApiSecret = "test-secret"

	return config
}

func TestGetStaticPageFunc(t *testing.T) {
	config := staticPageHelperTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/static-page" {
			t.Fatalf("expected /v1/static-page path, got %q", r.URL.Path)
		}
		if got := r.URL.Query().Get("slug"); got != "about-us" {
			t.Fatalf("expected slug about-us, got %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"value":{"id":7,"slug":"about-us","title":"About us","type":"static-page"}}`))
	})

	result := getStaticPageFunc(config, "en", 123, false)("slug", "about-us")
	if result == nil {
		t.Fatal("expected static page result, got nil")
	}
	if result.Id != 7 || result.Slug != "about-us" || result.Title != "About us" {
		t.Fatalf("unexpected static page result: %#v", result)
	}
}

func TestGetStaticPageFuncNoIdentifier(t *testing.T) {
	config := staticPageHelperTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("request should not be sent without slug or id")
	})

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("helper panicked without identifier: %v", r)
		}
	}()

	if result := getStaticPageFunc(config, "en", 123, false)(); result != nil {
		t.Fatalf("expected nil result without identifier, got %#v", result)
	}
}
