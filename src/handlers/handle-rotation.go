package handlers

import (
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/render"
	"github.com/tidwall/gjson"
	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/geoip"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/tradegate"
	"sersh.com/totaltube/frontend/types"
)

var (
	tradeCountryLookup = geoip.Country
	tradeSEBotLookup   = db.CheckIfSeBot
	tradeHTTPClient    = &http.Client{
		Transport: &http.Transport{
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 100,
			MaxConnsPerHost:     2000,
			DisableKeepAlives:   true,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Timeout: time.Second * 2,
	}
)

func tradeQualification(data gjson.Result) (qualified bool, ok bool) {
	inQualified := data.Get("in_qualified")
	if inQualified.Exists() {
		if inQualified.Type == gjson.True || inQualified.Type == gjson.False {
			return inQualified.Bool(), true
		}
		return false, false
	}
	legacyQualified := data.Get("qualified")
	if legacyQualified.Exists() && (legacyQualified.Type == gjson.True || legacyQualified.Type == gjson.False) {
		return legacyQualified.Bool(), true
	}
	return false, false
}

func handleRotation(rotationParams rotationParams, useTrade bool, config *types.Config, r *http.Request, w http.ResponseWriter, langId string) (toReturn bool) {
	hostName := r.Context().Value(types.ContextKeyHostName).(string)
	ip := r.Context().Value(types.ContextKeyIp).(string)
	if rotationParams.Type != types.CountTypeNone {
		if info, ok := buildCountInfoFromRotation(rotationParams, config, hostName, ip, r.Header.Get("User-Agent")); ok {
			info.groupId = internal.RequestCountryGroup(r).Id
			enqueueCount(info)
		}
	}
	if !useTrade {
		return false
	}

	gate := tradegate.Evaluate(tradegate.Resolve(config), ip, tradeCountryLookup, tradeSEBotLookup)
	gateActive := gate.Mode != "off" && !gate.Exempt
	if gate.Reason == "se_bot" {
		// Preserve legacy rot semantics: verified search-engine bots skip the
		// trade request, while China/GeoIP fail-open exemptions use legacy trade.
		return false
	}

	referer := r.Header.Get("Referer")
	if referer == "" {
		return false
	}
	parsedReferer, err := url.Parse(referer)
	if err != nil {
		return false
	}
	parsedRefererHost := strings.TrimPrefix(strings.ToLower(parsedReferer.Host), "www.")
	if parsedRefererHost != hostName {
		log.Printf("referer %s not equal to %s", parsedRefererHost, hostName)
		return false
	}

	tradeURL := config.General.TradeUrlTemplate
	if config.General.LocalTradeUrlTemplate != "" {
		tradeURL = config.General.LocalTradeUrlTemplate
	}
	tradeURL = strings.ReplaceAll(tradeURL, "{{encoded_url}}", url.QueryEscape(r.URL.Path))
	tradeURL = strings.ReplaceAll(tradeURL, "{{url}}", r.URL.Path)
	tradeURL = strings.ReplaceAll(tradeURL, "{{skim}}", rotationParams.Skim)
	tradeURL = strings.ReplaceAll(tradeURL, "{{lang}}", langId)
	parsedTradeURL, err := url.Parse(tradeURL)
	if err != nil {
		log.Println(err)
		return false
	}
	if parsedTradeURL.Host == "" {
		parsedTradeURL.Host = hostName
		parsedTradeURL.Scheme = "https"
	}
	if gateActive {
		query := parsedTradeURL.Query()
		query.Set("return", "true")
		parsedTradeURL.RawQuery = query.Encode()
	}
	tradeURL = parsedTradeURL.String()

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, tradeURL, nil)
	if err != nil {
		log.Println(err, tradeURL, hostName)
		return false
	}
	req.Host = hostName
	req.Header = r.Header.Clone()
	req.Header.Set("Host", hostName)
	req.Header.Set(internal.Config.General.RealIpHeader, r.Header.Get(internal.Config.General.RealIpHeader))
	req.Header.Set("CF-Connecting-IP", r.Header.Get(internal.Config.General.RealIpHeader))
	req.Header.Del("Accept-Encoding")
	req.Header.Del("Connection")

	resp, err := tradeHTTPClient.Do(req)
	if err != nil {
		log.Printf("error doing request %s %s %s", err, tradeURL, hostName)
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusFound {
		if resp.Header.Get("Location") != r.URL.Path {
			http.Redirect(w, r, resp.Header.Get("Location"), http.StatusTemporaryRedirect)
			return true
		}
		return false
	}
	if resp.StatusCode != http.StatusOK {
		log.Printf("error doing request %s %s %s", http.StatusText(resp.StatusCode), tradeURL, hostName)
		return false
	}
	if render.GetContentType(resp.Header.Get("Content-Type")) == render.ContentTypeJSON {
		body, readErr := io.ReadAll(resp.Body)
		if readErr != nil {
			log.Printf("error reading trade response %s %s", readErr, hostName)
			return false
		}
		if !gjson.ValidBytes(body) {
			log.Printf("invalid JSON trade response host=%s path=%s", hostName, r.URL.Path)
			return false
		}
		data := gjson.ParseBytes(body)
		if gateActive {
			if qualified, ok := tradeQualification(data); ok && !qualified {
				if gate.Mode == "enforce" {
					w.Header().Set("Cache-Control", "private, no-store")
					w.Header().Set("X-Robots-Tag", "noindex, nofollow")
					http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
					return true
				}
				log.Printf("trade gate shadow would block host=%s path=%s ip=%s", hostName, r.URL.Path, ip)
			}
		}
		if data.Get("url").String() != r.URL.Path && !data.Get("filtered").Bool() {
			log.Println("redirecting to", data.Get("url").String())
			http.Redirect(w, r, data.Get("url").String(), http.StatusTemporaryRedirect)
			return true
		}
		return false
	}
	for k, v := range resp.Header {
		for _, vv := range v {
			w.Header().Set(k, vv)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
	return true
}
