package api_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
	"time"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

type capturedRequest struct {
	path  string
	query url.Values
	calls int
}

func staticPageTestConfig(t *testing.T, handler http.HandlerFunc) (*types.Config, *capturedRequest) {
	t.Helper()

	captured := &capturedRequest{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured.calls++
		captured.path = r.URL.Path
		captured.query = r.URL.Query()
		handler(w, r)
	}))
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

	return config, captured
}

func TestStaticPageRawParams(t *testing.T) {
	config, captured := staticPageTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"value":{"id":1,"slug":"about-us"}}`))
	})

	_, err := api.StaticPageRaw(config, "en", "about-us", 0, 123, nil)
	if err != nil {
		t.Fatalf("StaticPageRaw returned error: %v", err)
	}

	if captured.path != "/v1/static-page" {
		t.Fatalf("expected /v1/static-page path, got %q", captured.path)
	}
	want := url.Values{
		"slug":     []string{"about-us"},
		"lang":     []string{"en"},
		"group_id": []string{"123"},
	}
	if !reflect.DeepEqual(captured.query, want) {
		t.Fatalf("unexpected query params: want %#v, got %#v", want, captured.query)
	}
}

func TestStaticPagesRawParams(t *testing.T) {
	config, captured := staticPageTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"value":{"total":0,"from":0,"to":0,"page":2,"pages":0,"items":[]}}`))
	})

	_, err := api.StaticPagesRaw(config, api.StaticPagesParams{
		Lang:        "en",
		Page:        2,
		Amount:      10,
		Sort:        api.SortDated,
		SearchQuery: "about",
	})
	if err != nil {
		t.Fatalf("StaticPagesRaw returned error: %v", err)
	}

	if captured.path != "/v1/static-pages" {
		t.Fatalf("expected /v1/static-pages path, got %q", captured.path)
	}
	want := url.Values{
		"lang":         []string{"en"},
		"page":         []string{"2"},
		"amount":       []string{"10"},
		"sort":         []string{"dated"},
		"search_query": []string{"about"},
	}
	if !reflect.DeepEqual(captured.query, want) {
		t.Fatalf("unexpected query params: want %#v, got %#v", want, captured.query)
	}
}

func TestStaticPageRawNoIdentifier(t *testing.T) {
	config, captured := staticPageTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("request should not be sent without slug or id")
	})

	_, err := api.StaticPageRaw(config, "en", "", 0, 0, nil)
	if err == nil {
		t.Fatal("expected error")
	}
	if err.Error() != "static page requires slug or id" {
		t.Fatalf("unexpected error: %v", err)
	}
	if captured.calls != 0 {
		t.Fatalf("expected no requests, got %d", captured.calls)
	}
}
