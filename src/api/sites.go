package api

import (
	"encoding/json"
	"net/url"
)

// SiteInfo represents a single site entry returned by the minion /sites endpoint.
type SiteInfo struct {
	Id          int64    `json:"id"`
	Domains     []string `json:"domains"`
	Name        string   `json:"name"`
	Status      string   `json:"status"`
	CanRephrase string   `json:"can_rephrase"`
}

// Sites fetches all sites from the minion API.
func Sites() (results []SiteInfo, err error) {
	var response json.RawMessage
	response, err = Request(nil, methodGet, uriSites, url.Values{})
	if err != nil {
		return
	}
	err = json.Unmarshal(response, &results)
	return
}

// SiteByDomain fetches a single site by domain from the minion API.
// Returns nil if the site is not found.
func SiteByDomain(domain string) (result *SiteInfo, err error) {
	var response json.RawMessage
	response, err = Request(nil, methodGet, uriSites, url.Values{"domain": {domain}})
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
