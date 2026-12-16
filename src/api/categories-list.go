package api

import (
	"encoding/json"
	"net/url"
	"strconv"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

func CategoriesList(siteConfig *types.Config, lang string, page int64, sort SortBy, amount int64, groupId int64) (
	results *types.CategoryResults, rawResponse json.RawMessage, err error) {
	params := url.Values{
		"lang":     []string{lang},
		"sort":     []string{string(sort)},
		"amount":   []string{strconv.FormatInt(amount, 10)},
		"page":     []string{strconv.FormatInt(page, 10)},
		"group_id": []string{strconv.FormatInt(groupId, 10)},
	}
	if minTotal := internal.CategoriesMinContent(siteConfig); minTotal > 0 {
		params.Set("min_total", strconv.Itoa(minTotal))
	}
	rawResponse, err = Request(siteConfig, methodGet, uriCategoriesList, params)
	if err != nil {
		return
	}
	results = new(types.CategoryResults)
	err = json.Unmarshal(rawResponse, &results)
	return
}
