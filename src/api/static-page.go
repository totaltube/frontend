package api

import (
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"sersh.com/totaltube/frontend/types"
)

type StaticPagesParams struct {
	Lang                string
	Page                int64
	Amount              int64
	GroupId             int64
	AdditionalLanguages []string
	Sort                SortBy
	Timeframe           string
	SearchQuery         string
}

func StaticPage(siteConfig *types.Config, lang string, slug string, id int64, groupId int64,
	additionalLanguages []string) (*types.ContentItemResult, error) {
	response, err := StaticPageRaw(siteConfig, lang, slug, id, groupId, additionalLanguages)
	if err != nil {
		return nil, err
	}
	result := new(types.ContentItemResult)
	err = json.Unmarshal(response, result)
	return result, err
}

func StaticPageRaw(siteConfig *types.Config, lang string, slug string, id int64, groupId int64,
	additionalLanguages []string) (json.RawMessage, error) {
	if slug == "" && id <= 0 {
		return nil, errors.New("static page requires slug or id")
	}

	params := url.Values{}
	if lang != "" {
		params.Add("lang", lang)
	}
	if slug != "" {
		params.Add("slug", slug)
	}
	if id > 0 {
		params.Add("id", strconv.FormatInt(id, 10))
	}
	if groupId > 0 {
		params.Add("group_id", strconv.FormatInt(groupId, 10))
	}
	if len(additionalLanguages) > 0 {
		params.Add("additional_languages", strings.Join(additionalLanguages, ","))
	}

	return Request(siteConfig, methodGet, uriStaticPage, params)
}

func StaticPages(siteConfig *types.Config, params StaticPagesParams) (*types.ContentResults, json.RawMessage, error) {
	rawResponse, err := StaticPagesRaw(siteConfig, params)
	if err != nil {
		return nil, nil, err
	}
	results := new(types.ContentResults)
	err = json.Unmarshal(rawResponse, results)
	return results, rawResponse, err
}

func StaticPagesRaw(siteConfig *types.Config, params StaticPagesParams) (json.RawMessage, error) {
	data := url.Values{}
	if params.Page > 0 {
		data.Add("page", strconv.FormatInt(params.Page, 10))
	}
	if params.Amount > 0 {
		data.Add("amount", strconv.FormatInt(params.Amount, 10))
	}
	if params.Lang != "" {
		data.Add("lang", params.Lang)
	}
	if params.GroupId > 0 {
		data.Add("group_id", strconv.FormatInt(params.GroupId, 10))
	}
	if len(params.AdditionalLanguages) > 0 {
		data.Add("additional_languages", strings.Join(params.AdditionalLanguages, ","))
	}
	if params.Sort != "" {
		data.Add("sort", string(params.Sort))
	}
	if params.Timeframe != "" {
		data.Add("timeframe", params.Timeframe)
	}
	if params.SearchQuery != "" {
		data.Add("search_query", params.SearchQuery)
	}

	return Request(siteConfig, methodGet, uriStaticPages, data)
}
