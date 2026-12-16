package api_test

import (
	"errors"
	"net/http"
	"testing"

	"sersh.com/totaltube/frontend/api"
)

func TestContentGoneEnvelope(t *testing.T) {
	for _, test := range []struct {
		name    string
		body    string
		wantErr bool
		gone    bool
	}{
		{"deleted", `{"success":false,"value":"content not found","deleted":{"site_id":1,"content_id":42,"slug":"removed","reason":"manual","tags":[]}}`, true, true},
		{"unknown", `{"success":false,"value":"content not found"}`, true, false},
		{"null marker", `{"success":false,"value":"content not found","deleted":null}`, true, false},
		{"ordinary failure", `{"success":false,"value":"database unavailable"}`, true, false},
		{"unrelated failure with marker", `{"success":false,"value":"database unavailable","deleted":{}}`, true, false},
		{"success with marker", `{"success":true,"value":{"id":42},"deleted":{}}`, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			config, captured := staticPageTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(test.body))
			})
			_, err := api.ContentItemRaw(config, "en", "removed", 0, true, 0, 0, nil)
			if (err != nil) != test.wantErr || errors.Is(err, api.ErrContentGone) != test.gone {
				t.Fatalf("error = %v, want error=%v gone=%v", err, test.wantErr, test.gone)
			}
			if captured.path != "/v1/content-item" {
				t.Fatalf("unexpected API path: %s", captured.path)
			}
		})
	}
}
