package handlers

import (
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/flosch/pongo2/v6"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/render"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/helpers"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/middlewares"
	"sersh.com/totaltube/frontend/site"
	"sersh.com/totaltube/frontend/types"
)

var Model = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	path := r.Context().Value(types.ContextKeyPath).(string)
	config := r.Context().Value(types.ContextKeyConfig).(*types.Config)
	hostName := r.Context().Value(types.ContextKeyHostName).(string)
	nocache, _ := strconv.ParseBool(r.URL.Query().Get(config.Params.Nocache))
	langId := r.Context().Value(types.ContextKeyLang).(string)
	page, _ := strconv.ParseInt(helpers.FirstNotEmpty(chi.URLParam(r, "page"), r.URL.Query().Get(config.Params.Page), "1"), 10, 16)
	if page <= 0 {
		page = 1
	}
	modelId, _ := strconv.ParseInt(helpers.FirstNotEmpty(chi.URLParam(r, "id"), r.URL.Query().Get(config.Params.ModelId)), 10, 64)
	modelSlug := helpers.FirstNotEmpty(chi.URLParam(r, "slug"), r.URL.Query().Get(config.Params.ModelSlug))
	if modelId == 0 && modelSlug == "" {
		Output404(w, r, "model not found")
		return
	}
	if modelId > 0 && config.Routes.IdXorKey > 0 {
		modelId = modelId ^ config.Routes.IdXorKey
	}
	categorySlug := r.URL.Query().Get(config.Params.CategorySlug)
	categoryId, _ := strconv.ParseInt(r.URL.Query().Get(config.Params.CategoryId), 10, 64)
	if categoryId > 0 && config.Routes.IdXorKey > 0 {
		categoryId = categoryId ^ config.Routes.IdXorKey
	}
	sortBy := helpers.FirstNotEmpty(r.URL.Query().Get(config.Params.SortBy), "dated")
	sortByViewsTimeframe := r.URL.Query().Get(config.Params.SortByViewsTimeframe)
	switch sortBy {
	case config.Params.SortByDate:
		sortBy = "dated"
	case config.Params.SortByDuration:
		sortBy = "duration"
	case config.Params.SortByViews:
		sortBy = "views"
	case config.Params.SortByRand:
		sortBy = "rand"
	default:
		sortBy = ""
	}
	channelId, _ := strconv.ParseInt(r.URL.Query().Get(config.Params.ChannelId), 10, 64)
	if channelId > 0 && config.Routes.IdXorKey > 0 {
		channelId = channelId ^ config.Routes.IdXorKey
	}
	channelSlug := r.URL.Query().Get(config.Params.ChannelSlug)
	durationFrom, _ := strconv.ParseInt(r.URL.Query().Get(config.Params.DurationGte), 10, 64)
	durationTo, _ := strconv.ParseInt(r.URL.Query().Get(config.Params.DurationLt), 10, 64)
	ip := r.Context().Value(types.ContextKeyIp).(string)
	groupId := internal.RequestCountryGroup(r).Id
	// Редирект на канонический URL, если миньон разрезолвил алиас в canonical slug через old_slugs
	if modelSlug != "" {
		miResult, _, miErr := api.ModelInfo(config, langId, modelId, modelSlug, groupId)
		if miErr != nil && strings.Contains(miErr.Error(), "not found") {
			Output404(w, r, "model not found")
			return
		}
		if miErr == nil && miResult != nil && miResult.Slug != "" && miResult.Slug != modelSlug {
			linkArgs := []any{"slug", miResult.Slug, "id", miResult.Id}
			if page > 1 {
				linkArgs = append(linkArgs, "page", page)
			}
			link := site.GetLink("model", config, hostName, langId, false, linkArgs...)
			parsedLink, parseErr := url.Parse(link)
			if parseErr == nil {
				q := parsedLink.Query()
				for key, vals := range r.URL.Query() {
					switch key {
					case config.Params.Page, config.Params.ModelSlug, config.Params.ModelId:
						continue
					}
					q.Set(key, vals[0])
				}
				parsedLink.RawQuery = q.Encode()
				link = parsedLink.String()
			}
			http.Redirect(w, r, link, http.StatusMovedPermanently)
			return
		}
	}
	customContext := generateCustomContext(w, r, "model")
	amount := config.General.ModelResultsPerPage
	if amount == 0 {
		amount = config.General.DefaultResultsPerPage
	}
	cacheKey := "model:" + helpers.Md5Hash(
		fmt.Sprintf("%s:%s:%d:%s:%s:%s:%d:%d:%s:%d:%d:%d:%s:%d:%d",
			hostName, langId, page, sortBy, sortByViewsTimeframe, channelSlug, channelId,
			modelId, modelSlug, durationFrom, durationTo, categoryId, categorySlug, groupId, amount),
	)
	var cacheTtl types.Duration
	if config.CacheTimeouts.Model != nil {
		cacheTtl = *config.CacheTimeouts.Model
	} else {
		cacheTtl = internal.Config.CacheTimeouts.Model
	}
	if page > 1 {
		if config.CacheTimeouts.ModelPagination != nil {
			cacheTtl = *config.CacheTimeouts.ModelPagination
		} else {
			cacheTtl = internal.Config.CacheTimeouts.ModelPagination
		}
	}

	var contentResults *types.ContentResults
	parsed, err := site.ParseTemplate("model", path, config, customContext, nocache, cacheKey, time.Duration(cacheTtl),
		func() (pongo2.Context, error) {
			ctx := pongo2.Context{}
			// getting category information from cache or from api
			modelInfoCacheKey := fmt.Sprintf("in:minfo:%s:%d:%s:%s", hostName, modelId, modelSlug, langId)
			modelInfoCacheTtl := time.Hour*24 + time.Duration(rand.Intn(3600*6))*time.Second
			modelInfoCached, err := db.GetCachedTimeout(modelInfoCacheKey, modelInfoCacheTtl, time.Hour*4, func() ([]byte, error) {
				_, rawResponse, err := api.ModelInfo(config, langId, modelId, modelSlug, groupId)
				return rawResponse, err
			}, nocache)
			if err != nil {
				log.Println(err, hostName, ip)
				return ctx, err
			}
			modelInfo := new(types.ModelResult)
			err = json.Unmarshal(modelInfoCached, modelInfo)
			if err != nil {
				log.Println(err)
				return ctx, err
			}
			var results = new(types.ContentResults)
			var response json.RawMessage
			response, err = db.GetCachedTimeout(cacheKey+":data", time.Duration(cacheTtl), time.Duration(cacheTtl), func() ([]byte, error) {
				return api.ContentRaw(config, api.ContentParams{
					Lang:         langId,
					Page:         page,
					CategoryId:   categoryId,
					CategorySlug: categorySlug,
					ChannelId:    channelId,
					ChannelSlug:  channelSlug,
					ModelId:      modelId,
					ModelSlug:    modelSlug,
					Sort:         api.SortBy(sortBy),
					Timeframe:    sortByViewsTimeframe,
					DurationGte:  durationFrom,
					DurationLt:   durationTo,
					GroupId:      groupId,
					Amount:       amount,
					Ip:           net.ParseIP(ip),
				})
			}, nocache)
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
			contentResults = results
			if results.ModelTotal != nil {
				modelInfo.Total = *results.ModelTotal
				modelInfo.SiteTotal = results.ModelTotal
			}
			ctx["model"] = modelInfo
			ctx["content"] = results
			ctx["total"] = results.Total
			ctx["from"] = int64(results.From)
			ctx["to"] = int64(results.To)
			ctx["page"] = int64(results.Page)
			ctx["pages"] = int64(results.Pages)
			return ctx, nil
		}, w, r)
	if err != nil {
		if strings.Contains(err.Error(), "gone") || (page > 1 && strings.Contains(err.Error(), "not found")) {
			Output404(w, r, "page not found")
			return
		}
		if strings.Contains(err.Error(), "not found") {
			if strings.Contains(err.Error(), "not found") {
				if modelSlug != "" && config.General.DeletedTaxonomiesToSearch || internal.Config.General.DeletedTaxonomiesToSearch {
					redirectType := 302
					if config.General.DeletedTaxonomiesToSearchPermanent || internal.Config.General.DeletedTaxonomiesToSearchPermanent {
						redirectType = 301
					}
					link := site.GetLink("search", config, hostName, langId, false, "search_query", strings.ReplaceAll(modelSlug, "-", "+"))
					http.Redirect(w, r, link, redirectType)
					if internal.Config.General.EnableAccessLog {
						log.Printf("Redirected to %s", link)
					}
					return
				}
				Output404(w, r, err.Error())
				return
			}
		}
		Output500(w, r, err)
		return
	}
	if middlewares.HeadersSent(w) {
		return
	}
	if modelBelowMinContent(config, contentResults) {
		setModelNoindexHeader(w)
	}
	render.HTML(w, r, string(parsed))
})

// modelBelowMinContent reports whether the requested model has fewer content
// items than the configured minimum. Unknown counts are never treated as below
// the threshold, and a disabled (zero) threshold keeps the page indexable.
func modelBelowMinContent(config *types.Config, results *types.ContentResults) bool {
	minContent := internal.ModelsMinContent(config)
	if minContent <= 0 || results == nil || results.ModelTotal == nil {
		return false
	}
	return *results.ModelTotal < int64(minContent)
}

// setModelNoindexHeader adds noindex without weakening directives already set
// by hooks. When no header exists it sets the standard noindex, follow value;
// otherwise it preserves every existing value and adds a separate unscoped
// noindex unless an unscoped noindex is already present. A scoped value such
// as "googlebot: noindex" does not cover other crawlers.
func setModelNoindexHeader(w http.ResponseWriter) {
	values := w.Header().Values("X-Robots-Tag")
	if len(values) == 0 {
		w.Header().Set("X-Robots-Tag", "noindex, follow")
		return
	}
	for _, value := range values {
		if headerValueScoped(value) {
			continue
		}
		for _, directive := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(directive), "noindex") {
				return
			}
		}
	}
	w.Header().Add("X-Robots-Tag", "noindex")
}

// headerValueScoped reports whether a robots header value starts with a
// user-agent scope. Treating parameterized directives as scoped is safe: it can
// only add a redundant unscoped noindex, never skip the required one.
func headerValueScoped(value string) bool {
	first, _, _ := strings.Cut(value, ",")
	return strings.Contains(first, ":")
}
