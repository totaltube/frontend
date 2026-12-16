package api_test

import (
	"net/http"
	"testing"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/internal"
)

func TestModelsListRawMinTotal(t *testing.T) {
	intPtr := func(v int) *int { return &v }

	for _, test := range []struct {
		name         string
		global       int
		site         *int
		wantMinTotal string
	}{
		{name: "disabled by default", global: 0, site: nil, wantMinTotal: ""},
		{name: "inherits global", global: 30, site: nil, wantMinTotal: "30"},
		{name: "explicit zero disables global", global: 30, site: intPtr(0), wantMinTotal: ""},
		{name: "site override wins", global: 30, site: intPtr(12), wantMinTotal: "12"},
	} {
		t.Run(test.name, func(t *testing.T) {
			config, captured := staticPageTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"success":true,"value":{"total":0,"items":[]}}`))
			})
			internal.Config.General.ModelsMinContent = test.global
			config.General.ModelsMinContent = test.site

			if _, err := api.ModelsListRaw(config, "en", 1, api.SortTitle, 20, "", 0); err != nil {
				t.Fatalf("ModelsListRaw returned error: %v", err)
			}

			if captured.path != "/v1/models-list" {
				t.Fatalf("expected /v1/models-list path, got %q", captured.path)
			}
			if got := captured.query.Get("min_total"); got != test.wantMinTotal {
				t.Fatalf("min_total = %q, want %q", got, test.wantMinTotal)
			}
		})
	}
}
