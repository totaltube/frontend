package tradegate

import (
	"errors"
	"net"
	"testing"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

func TestResolveInheritanceAndOverrides(t *testing.T) {
	oldConfig := internal.Config
	defer func() { internal.Config = oldConfig }()
	internal.Config = &internal.ConfigT{General: internal.General{
		TradeGateMode:         "shadow",
		TradeGateExemptChina:  true,
		TradeGateExemptSEBots: false,
	}}

	siteConfig := types.NewConfig()
	config := Resolve(siteConfig)
	if config.Mode != "shadow" || !config.ExemptChina || config.ExemptSEBots {
		t.Fatalf("unexpected inherited config: %+v", config)
	}

	mode := "ENFORCE"
	exemptChina := false
	exemptSEBots := true
	siteConfig.General.TradeGateMode = &mode
	siteConfig.General.TradeGateExemptChina = &exemptChina
	siteConfig.General.TradeGateExemptSEBots = &exemptSEBots
	config = Resolve(siteConfig)
	if config.Mode != "enforce" || config.ExemptChina || !config.ExemptSEBots {
		t.Fatalf("unexpected site overrides: %+v", config)
	}
}

func TestEvaluateExemptions(t *testing.T) {
	tests := []struct {
		name       string
		country    string
		countryErr error
		seBot      bool
		seBotErr   error
		wantExempt bool
		wantReason string
	}{
		{name: "china", country: "CN", wantExempt: true, wantReason: "china"},
		{name: "geoip failure", countryErr: errors.New("unavailable"), wantExempt: true, wantReason: "geoip_error"},
		{name: "search engine bot", country: "US", seBot: true, wantExempt: true, wantReason: "se_bot"},
		{name: "search engine lookup failure", country: "US", seBotErr: errors.New("unavailable")},
		{name: "normal traffic", country: "US"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := Evaluate(Config{Mode: "enforce", ExemptChina: true, ExemptSEBots: true}, "203.0.113.10",
				func(net.IP) (string, error) { return test.country, test.countryErr },
				func(string) (bool, error) { return test.seBot, test.seBotErr })
			if result.Mode != "enforce" || result.Exempt != test.wantExempt || result.Reason != test.wantReason {
				t.Fatalf("unexpected result: %+v", result)
			}
		})
	}
}

func TestEvaluateNormalizesModeAndSkipsLookupsWhenOff(t *testing.T) {
	result := Evaluate(Config{Mode: "invalid", ExemptChina: true, ExemptSEBots: true}, "203.0.113.10",
		func(net.IP) (string, error) { t.Fatal("country lookup called"); return "", nil },
		func(string) (bool, error) { t.Fatal("SE bot lookup called"); return false, nil })
	if result != (Result{Mode: "off"}) {
		t.Fatalf("unexpected result: %+v", result)
	}
}
