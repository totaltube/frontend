package api

import (
	"encoding/json"
	"net/url"

	"sersh.com/totaltube/frontend/types"
)

// SiteInfo represents a single site entry returned by the minion /sites endpoint.
type SiteInfo struct {
	Id          int64    `json:"id"`
	Domains     []string `json:"domains"`
	Name        string   `json:"name"`
	Status      string   `json:"status"`
	CanRephrase string   `json:"can_rephrase"`
}

// Sites fetches all sites from the minion API of the global config.
func Sites() (results []SiteInfo, err error) {
	return SitesFor(nil)
}

// SitesFor fetches all sites from the minion the site config points to
// (api_url/api_secret of the site, global ones when empty or nil). Sites of
// one frontend can live on different minions, each with its own ids.
func SitesFor(siteConfig *types.Config) (results []SiteInfo, err error) {
	var response json.RawMessage
	response, err = Request(siteConfig, methodGet, uriSites, url.Values{})
	if err != nil {
		return
	}
	err = json.Unmarshal(response, &results)
	return
}

// SiteByDomain fetches a single site by domain from the minion the site
// config points to (global minion when nil). Returns nil if the site is not
// found.
func SiteByDomain(siteConfig *types.Config, domain string) (result *SiteInfo, err error) {
	var response json.RawMessage
	response, err = Request(siteConfig, methodGet, uriSites, url.Values{"domain": {domain}})
	if err != nil {
		return
	}
	var results []SiteInfo
	if err = json.Unmarshal(response, &results); err != nil {
		return
	}
	if len(results) > 0 {
		result = &results[0]
	}
	return
}
