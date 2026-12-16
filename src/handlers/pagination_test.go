package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

func TestEmptyPaginationReturns404(t *testing.T) {
	setPeekerEnv(t)
	internal.Config.General.ApiTimeout = types.Duration(10 * time.Second)
	for _, tc := range []struct {
		name    string
		handler http.Handler
	}{
		{"category", Category}, {"model", Model}, {"channel", Channel}, {"search", Search}, {"long", Long}, {"new", New}, {"popular", Popular}, {"top-content", TopContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"success":false,"value":"content not found, page > total pages"}`)
			}))
			defer upstream.Close()
			config := newStaticPageConfig(upstream.URL)
			config.Hostname = peekerHost("pagination")
			sitePath := newStaticPageSite(t)
			req := peekerRequest(t, config, sitePath, "http://"+config.Hostname+"/?page=999", "en", "8.8.8.8", "", map[string]string{"page": "999", "id": "7", "query": "query"})
			rec := httptest.NewRecorder()
			tc.handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound || rec.Header().Get("Location") != "" {
				t.Fatalf("status=%d location=%q body=%s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
			}
		})
	}
}
