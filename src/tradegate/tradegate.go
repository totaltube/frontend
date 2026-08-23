package tradegate

import (
	"net"
	"strings"

	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/geoip"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

type Config struct {
	Mode         string
	ExemptChina  bool
	ExemptSEBots bool
}

type Result struct {
	Mode   string `json:"mode"`
	Exempt bool   `json:"exempt"`
	Reason string `json:"reason"`
}

type CountryLookup func(net.IP) (string, error)
type SEBotLookup func(string) (bool, error)

func Resolve(siteConfig *types.Config) Config {
	config := Config{
		Mode:         normalizeMode(internal.Config.General.TradeGateMode),
		ExemptChina:  internal.Config.General.TradeGateExemptChina,
		ExemptSEBots: internal.Config.General.TradeGateExemptSEBots,
	}
	if siteConfig.General.TradeGateMode != nil {
		config.Mode = normalizeMode(*siteConfig.General.TradeGateMode)
	}
	if siteConfig.General.TradeGateExemptChina != nil {
		config.ExemptChina = *siteConfig.General.TradeGateExemptChina
	}
	if siteConfig.General.TradeGateExemptSEBots != nil {
		config.ExemptSEBots = *siteConfig.General.TradeGateExemptSEBots
	}
	return config
}

func Evaluate(config Config, ip string, countryLookup CountryLookup, seBotLookup SEBotLookup) Result {
	result := Result{Mode: normalizeMode(config.Mode)}
	if result.Mode == "off" {
		return result
	}
	if config.ExemptChina {
		country, err := countryLookup(net.ParseIP(ip))
		if err != nil {
			result.Exempt = true
			result.Reason = "geoip_error"
			return result
		}
		if strings.EqualFold(country, "CN") {
			result.Exempt = true
			result.Reason = "china"
			return result
		}
	}
	if config.ExemptSEBots {
		isSEBot, err := seBotLookup(ip)
		if err == nil && isSEBot {
			result.Exempt = true
			result.Reason = "se_bot"
		}
	}
	return result
}

func Check(siteConfig *types.Config, ip string) Result {
	return Evaluate(Resolve(siteConfig), ip, geoip.Country, db.CheckIfSeBot)
}

func normalizeMode(mode string) string {
	mode = strings.ToLower(mode)
	if mode != "shadow" && mode != "enforce" {
		return "off"
	}
	return mode
}
