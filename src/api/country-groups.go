package api

import (
	"encoding/json"
	"net/url"

	"sersh.com/totaltube/frontend/types"
)

// CountryGroups fetches country groups from the minion of the global config.
func CountryGroups() (results []types.CountryGroup, err error) {
	return CountryGroupsFor(nil)
}

// CountryGroupsFor fetches country groups from the minion the site config points
// to (global minion when nil or without its own api_url). Group ids are serial
// per minion, so sites on different minions need their own lists.
func CountryGroupsFor(siteConfig *types.Config) (results []types.CountryGroup, err error) {
	var response json.RawMessage
	response, err = Request(siteConfig, methodGet, uriCountryGroups, url.Values{})
	if err != nil {
		return
	}
	err = json.Unmarshal(response, &results)
	return
}
