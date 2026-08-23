package handlers

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/tidwall/gjson"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

func TestTradeQualificationPrecedenceAndFallback(t *testing.T) {
	tests := []struct {
		json      string
		qualified bool
		ok        bool
	}{
		{`{"in_qualified":false,"qualified":true}`, false, true},
		{`{"qualified":true}`, true, true},
		{`{"in_qualified":"invalid","qualified":false}`, false, false},
		{`{"qualified":"invalid"}`, false, false},
		{`{}`, false, false},
	}
	for _, test := range tests {
		qualified, ok := tradeQualificationJSON(test.json)
		if qualified != test.qualified || ok != test.ok {
			t.Errorf("tradeQualification(%s) = (%v, %v), want (%v, %v)", test.json, qualified, ok, test.qualified, test.ok)
		}
	}
}

func tradeQualificationJSON(value string) (bool, bool) {
	return tradeQualification(gjsonParse(value))
}

func TestHandleRotationTradeGate(t *testing.T) {
	tests := []struct {
		name          string
		mode          string
		country       string
		countryErr    error
		seBot         bool
		seBotErr      error
		body          string
		wantStatus    int
		wantReturn    bool
		wantRequests  int32
		wantReturnArg bool
	}{
		{name: "enforce deny", mode: "enforce", country: "US", body: `{"url":"/video","filtered":true,"in_qualified":false}`, wantStatus: http.StatusForbidden, wantReturn: true, wantRequests: 1, wantReturnArg: true},
		{name: "shadow continues", mode: "shadow", country: "US", body: `{"url":"/video","filtered":true,"qualified":false}`, wantStatus: http.StatusOK, wantRequests: 1, wantReturnArg: true},
		{name: "qualified continues", mode: "enforce", country: "US", body: `{"url":"/video","filtered":true,"in_qualified":true}`, wantStatus: http.StatusOK, wantRequests: 1, wantReturnArg: true},
		{name: "missing qualification fails open", mode: "enforce", country: "US", body: `{"url":"/video","filtered":true}`, wantStatus: http.StatusOK, wantRequests: 1, wantReturnArg: true},
		{name: "invalid json fails open", mode: "enforce", country: "US", body: `{`, wantStatus: http.StatusOK, wantRequests: 1, wantReturnArg: true},
		{name: "off preserves legacy trade", mode: "off", country: "US", seBot: true, body: `{"url":"/video","filtered":true,"in_qualified":false}`, wantStatus: http.StatusOK, wantRequests: 1},
		{name: "geo failure fails open", mode: "enforce", countryErr: errors.New("geo unavailable"), body: `{"url":"/video","filtered":true,"in_qualified":false}`, wantStatus: http.StatusOK, wantRequests: 1},
		{name: "china keeps legacy trade", mode: "enforce", country: "CN", body: `{"url":"/video","filtered":true,"in_qualified":false}`, wantStatus: http.StatusOK, wantRequests: 1},
		{name: "se bot skips trade", mode: "enforce", country: "US", seBot: true, body: `{"url":"/video","filtered":true,"in_qualified":false}`, wantStatus: http.StatusOK, wantRequests: 0},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			oldConfig := internal.Config
			oldCountryLookup := tradeCountryLookup
			oldSEBotLookup := tradeSEBotLookup
			oldClient := tradeHTTPClient
			defer func() {
				internal.Config = oldConfig
				tradeCountryLookup = oldCountryLookup
				tradeSEBotLookup = oldSEBotLookup
				tradeHTTPClient = oldClient
			}()

			internal.Config = &internal.ConfigT{General: internal.General{
				RealIpHeader:          "X-Real-IP",
				TradeGateMode:         test.mode,
				TradeGateExemptChina:  true,
				TradeGateExemptSEBots: true,
			}}
			tradeCountryLookup = func(net.IP) (string, error) { return test.country, test.countryErr }
			tradeSEBotLookup = func(string) (bool, error) { return test.seBot, test.seBotErr }

			var requests atomic.Int32
			var gotReturn atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				gotReturn.Store(r.URL.Query().Get("return") == "true")
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()
			tradeHTTPClient = server.Client()

			config := types.NewConfig()
			config.General.TradeUrlTemplate = server.URL + "/out?existing=1"
			r := httptest.NewRequest(http.MethodGet, "https://example.com/video", nil)
			r.Header.Set("Referer", "https://example.com/source")
			r.Header.Set("X-Real-IP", "203.0.113.10")
			ctx := context.WithValue(r.Context(), types.ContextKeyHostName, "example.com")
			ctx = context.WithValue(ctx, types.ContextKeyIp, "203.0.113.10")
			r = r.WithContext(ctx)
			w := httptest.NewRecorder()

			returned := handleRotation(rotationParams{Type: types.CountTypeNone}, true, config, r, w, "en")
			if returned != test.wantReturn {
				t.Fatalf("handleRotation returned %v, want %v", returned, test.wantReturn)
			}
			if w.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d", w.Code, test.wantStatus)
			}
			if requests.Load() != test.wantRequests {
				t.Fatalf("trade requests = %d, want %d", requests.Load(), test.wantRequests)
			}
			if gotReturn.Load() != test.wantReturnArg {
				t.Fatalf("return query present = %v, want %v", gotReturn.Load(), test.wantReturnArg)
			}
			if test.wantStatus == http.StatusForbidden {
				if w.Header().Get("Cache-Control") != "private, no-store" || w.Header().Get("X-Robots-Tag") != "noindex, nofollow" {
					t.Fatalf("missing deny headers: %v", w.Header())
				}
			}
		})
	}
}

// Kept local so the table above stays readable without exposing parser details.
func gjsonParse(value string) gjson.Result { return gjson.Parse(value) }
