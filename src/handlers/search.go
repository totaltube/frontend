package handlers

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/flosch/pongo2/v6"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/render"
	"sersh.com/totaltube/frontend/db"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/helpers"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/middlewares"
	"sersh.com/totaltube/frontend/site"
	"sersh.com/totaltube/frontend/types"
)

// SearchRequest carries every request-derived value the Search handler needs,
// including the exact cache key. It is built by ParseSearchRequest — the single
// source of truth shared by handlers.Search and the pre-PoW cached fast path,
// so both always compute the same key for the same request.
type SearchRequest struct {
	Config          *types.Config
	Path            string
	HostName        string
	LangId          string
	Nocache         bool
	Page            int64
	SearchQuery     string
	IsNatural       bool
	ModelId         int64
	ModelSlug       string
	CategorySlug    string
	CategoryId      int64
	SortBy          string
	SortByTimeframe string
	ChannelId       int64
	ChannelSlug     string
	DurationFrom    int64
	DurationTo      int64
	Amount          int64
	IsBot           bool
	CacheKey        string
}

// ParseSearchRequest extracts the search request parameters (query/query_base64/
// query_htmlentities, page, language, filters, sort, IDs/slugs, isBot, amount,
// CacheKeyQueryParams, nocache) and builds the exact HTML cache key.
func ParseSearchRequest(r *http.Request) *SearchRequest {
	req := &SearchRequest{
		Config:   r.Context().Value(types.ContextKeyConfig).(*types.Config),
		Path:     r.Context().Value(types.ContextKeyPath).(string),
		HostName: r.Context().Value(types.ContextKeyHostName).(string),
		LangId:   r.Context().Value(types.ContextKeyLang).(string),
	}
	config := req.Config
	req.Nocache, _ = strconv.ParseBool(r.URL.Query().Get(config.Params.Nocache))
	req.Page, _ = strconv.ParseInt(helpers.FirstNotEmpty(chi.URLParam(r, "page"), r.URL.Query().Get(config.Params.Page), "1"), 10, 16)
	if req.Page <= 0 {
		req.Page = 1
	}
	// Try path parameters first
	req.SearchQuery, _ = url.PathUnescape(strings.ReplaceAll(chi.URLParam(r, "query"), "+", "%20"))
	if req.SearchQuery == "" {
		// Try query_base64 from path
		if queryBase64Path := chi.URLParam(r, "query_base64"); queryBase64Path != "" {
			if decoded, err := base64.RawURLEncoding.DecodeString(queryBase64Path); err == nil {
				req.SearchQuery = string(decoded)
			}
		}
	}
	if req.SearchQuery == "" {
		// Try query_htmlentities from path
		if queryHtmlEntitiesPath := chi.URLParam(r, "query_htmlentities"); queryHtmlEntitiesPath != "" {
			if unescaped, err := url.PathUnescape(queryHtmlEntitiesPath); err == nil {
				req.SearchQuery = html.UnescapeString(unescaped)
			} else {
				req.SearchQuery = html.UnescapeString(queryHtmlEntitiesPath)
			}
		}
	}
	// If not found in path, try query parameters
	if req.SearchQuery == "" {
		req.SearchQuery = r.URL.Query().Get(config.Params.SearchQuery)
	}
	req.SearchQuery = strings.TrimSpace(strings.ReplaceAll(req.SearchQuery, "  ", " "))
	req.IsNatural, _ = strconv.ParseBool(r.URL.Query().Get(config.Params.SearchNatural))
	req.ModelId, _ = strconv.ParseInt(r.URL.Query().Get(config.Params.ModelId), 10, 64)
	if req.ModelId > 0 && config.Routes.IdXorKey > 0 {
		req.ModelId = req.ModelId ^ config.Routes.IdXorKey
	}
	req.ModelSlug = r.URL.Query().Get(config.Params.ModelSlug)
	req.CategorySlug = r.URL.Query().Get(config.Params.CategorySlug)
	req.CategoryId, _ = strconv.ParseInt(r.URL.Query().Get(config.Params.CategoryId), 10, 64)
	if req.CategoryId > 0 && config.Routes.IdXorKey > 0 {
		req.CategoryId = req.CategoryId ^ config.Routes.IdXorKey
	}
	req.SortBy = r.URL.Query().Get(config.Params.SortBy)
	req.SortByTimeframe = r.URL.Query().Get(config.Params.SortByViewsTimeframe)
	switch req.SortBy {
	case config.Params.SortByDate:
		req.SortBy = "dated"
	case config.Params.SortByDuration:
		req.SortBy = "duration"
	case config.Params.SortByViews:
		req.SortBy = "views"
	case config.Params.SortByRand:
		req.SortBy = "rand"
	default:
		req.SortBy = ""
	}
	req.ChannelId, _ = strconv.ParseInt(r.URL.Query().Get(config.Params.ChannelId), 10, 64)
	if req.ChannelId > 0 && config.Routes.IdXorKey > 0 {
		req.ChannelId = req.ChannelId ^ config.Routes.IdXorKey
	}
	req.ChannelSlug = r.URL.Query().Get(config.Params.ChannelSlug)
	req.DurationFrom, _ = strconv.ParseInt(r.URL.Query().Get(config.Params.DurationGte), 10, 64)
	req.DurationTo, _ = strconv.ParseInt(r.URL.Query().Get(config.Params.DurationLt), 10, 64)
	req.Amount = config.General.SearchResultsPerPage
	if req.Amount == 0 {
		req.Amount = config.General.DefaultResultsPerPage
	}
	req.IsBot = internal.IsBot(r.Header.Get("User-Agent"))
	req.CacheKey = fmt.Sprintf(
		"%s:%s:%d:%s:%d:%d:%s:%d:%d:%d:%s:%s:%s:%t:%s:%t:%d",
		req.HostName, req.LangId, req.Page, req.ChannelSlug, req.ChannelId,
		req.ModelId, req.ModelSlug, req.DurationFrom, req.DurationTo,
		req.CategoryId, req.CategorySlug, req.SortBy, req.SearchQuery,
		req.IsNatural, req.SortByTimeframe, req.IsBot, req.Amount,
	)
	for _, param := range config.General.CacheKeyQueryParams {
		v := r.URL.Query().Get(param)
		if v != "" {
			req.CacheKey += fmt.Sprintf(":%s:%s", param, v)
		}
	}
	req.CacheKey = "search:" + helpers.Md5Hash(req.CacheKey)
	return req
}

var Search = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	req := ParseSearchRequest(r)
	if req.SearchQuery == "" {
		Output404(w, r, "search query not set")
		return
	}
	customContext := generateCustomContext(w, r, "search")
	config := req.Config
	path := req.Path
	hostName := req.HostName
	nocache := req.Nocache
	langId := req.LangId
	page := req.Page
	searchQuery := req.SearchQuery
	isNatural := req.IsNatural
	modelId := req.ModelId
	modelSlug := req.ModelSlug
	categorySlug := req.CategorySlug
	categoryId := req.CategoryId
	sortBy := req.SortBy
	sortByTimeframe := req.SortByTimeframe
	channelId := req.ChannelId
	channelSlug := req.ChannelSlug
	durationFrom := req.DurationFrom
	durationTo := req.DurationTo
	amount := req.Amount
	isBot := req.IsBot
	cacheKey := req.CacheKey
	ip := r.Context().Value(types.ContextKeyIp).(string)
	groupId := internal.DetectCountryGroup(net.ParseIP(ip)).Id
	var cacheTtl types.Duration
	if config.CacheTimeouts.Search != nil {
		cacheTtl = *config.CacheTimeouts.Search
	} else {
		cacheTtl = internal.Config.CacheTimeouts.Search
	}
	if page > 1 {
		if config.CacheTimeouts.SearchPagination != nil {
			cacheTtl = *config.CacheTimeouts.SearchPagination
		} else {
			cacheTtl = internal.Config.CacheTimeouts.SearchPagination
		}
	}
	if isBot && !nocache {
		if cachedHTML, found, _, err := db.GetCachedOnly(cacheKey); err == nil && found {
			render.HTML(w, r, string(cachedHTML))
			return
		}
	}
	started := time.Now()
	pageCacheTtl := time.Duration(cacheTtl)
	if isBot {
		pageCacheTtl = 0
	}
	parsed, err := site.ParseTemplate("search", path, config, customContext, nocache, cacheKey, pageCacheTtl,
		func() (pongo2.Context, error) {
			ctx := pongo2.Context{}
			var results = new(types.ContentResults)
			var err error
			var response json.RawMessage
			fetchSearchData := func() ([]byte, error) {
				return api.ContentRaw(config, api.ContentParams{
					Ip:           net.ParseIP(ip),
					SearchQuery:  searchQuery,
					IsNatural:    isNatural,
					Lang:         langId,
					Page:         page,
					CategoryId:   categoryId,
					CategorySlug: categorySlug,
					ChannelId:    channelId,
					ChannelSlug:  channelSlug,
					ModelId:      modelId,
					ModelSlug:    modelSlug,
					Sort:         api.SortBy(sortBy),
					Timeframe:    sortByTimeframe,
					DurationGte:  durationFrom,
					DurationLt:   durationTo,
					IsBot:        isBot,
					GroupId:      groupId,
					Amount:       amount,
				})
			}
			if isBot {
				if !nocache {
					response, _, _, err = db.GetCachedOnly(cacheKey + ":data")
				}
				if err != nil {
					return ctx, err
				}
				if len(response) == 0 {
					response, err = fetchSearchData()
				}
			} else {
				response, err = db.GetCachedTimeout(cacheKey+":data", time.Duration(cacheTtl), time.Duration(cacheTtl), fetchSearchData, nocache)
			}
			if err != nil {
				return ctx, err
			}
			err = json.Unmarshal(response, results)
			if err != nil {
				return ctx, err
			}
			if len(results.Items) == 0 && page > 1 {
				return ctx, fmt.Errorf("gone")
			}
			for k := range results.Items {
				results.Items[k].ThumbsHeight = results.Items[k].ThumbHeight
				results.Items[k].ThumbsWidth = results.Items[k].ThumbWidth
			}
			ctx["search_query"] = searchQuery
			ctx["content"] = results
			ctx["total"] = results.Total
			ctx["from"] = int64(results.From)
			ctx["to"] = int64(results.To)
			ctx["page"] = int64(results.Page)
			ctx["pages"] = int64(results.Pages)
			return ctx, nil
		}, w, r)
	elapsed := time.Since(started)
	if elapsed > time.Second*5 {
		log.Printf("Long processing search query \"%s\" of site %s: %v, user Agent: %s", searchQuery, hostName, elapsed, r.Header.Get("User-Agent"))
	}
	if err != nil {
		if strings.Contains(err.Error(), "gone") || (page > 1 && strings.Contains(err.Error(), "not found")) {
			RedirectToPage1(w, r, "search", "query", searchQuery)
			return
		}
		if strings.Contains(err.Error(), "not found") {
			Output404(w, r, err.Error())
			return
		}
		Output500(w, r, err)
		return
	}
	if middlewares.HeadersSent(w) {
		return
	}
	render.HTML(w, r, string(parsed))
})

func getTopSearchesFunc(config *types.Config, langId string) func(args ...any) []types.TopSearch {
	return func(args ...any) []types.TopSearch {
		currentName := ""
		parsingName := true
		amount := int64(10)
		for _, arg := range args {
			if parsingName {
				currentName = fmt.Sprintf("%v", arg)
				parsingName = false
			} else {
				v := fmt.Sprintf("%v", arg)
				if currentName == "amount" {
					amount, _ = strconv.ParseInt(v, 10, 64)
				}
			}
		}
		results, _, err := api.TopSearches(config, langId, int64(amount))
		if err != nil {
			log.Println(err)
			return nil
		}
		return results
	}
}

func getRandomSearchesFunc(config *types.Config, langId string) func(args ...any) []types.TopSearch {
	return func(args ...any) []types.TopSearch {
		currentName := ""
		parsingName := true
		amount := int64(10)
		minSearches := int64(0)
		for _, arg := range args {
			if parsingName {
				currentName = fmt.Sprintf("%v", arg)
				parsingName = false
			} else {
				v := fmt.Sprintf("%v", arg)
				switch currentName {
				case "amount":
					amount, _ = strconv.ParseInt(v, 10, 64)
				case "min_searches":
					minSearches, _ = strconv.ParseInt(v, 10, 64)
				}
			}
		}
		results, _, err := api.RandomSearches(config, langId, int64(amount), int64(minSearches))
		if err != nil {
			log.Println(err)
			return nil
		}
		return results
	}
}
