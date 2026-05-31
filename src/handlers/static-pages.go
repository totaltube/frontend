package handlers

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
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

var StaticPages = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	path := r.Context().Value(types.ContextKeyPath).(string)
	config := r.Context().Value(types.ContextKeyConfig).(*types.Config)
	hostName := r.Context().Value(types.ContextKeyHostName).(string)
	nocache, _ := strconv.ParseBool(r.URL.Query().Get(config.Params.Nocache))
	langId := r.Context().Value(types.ContextKeyLang).(string)
	page, _ := strconv.ParseInt(helpers.FirstNotEmpty(chi.URLParam(r, "page"), r.URL.Query().Get(config.Params.Page), "1"), 10, 16)
	if page <= 0 {
		page = 1
	}
	sortBy := helpers.FirstNotEmpty(r.URL.Query().Get(config.Params.SortBy), string(api.SortDated))
	searchQuery := r.URL.Query().Get(config.Params.SearchQuery)
	amount := config.General.DefaultResultsPerPage
	if amount <= 0 {
		amount = 20
	}
	ip := r.Context().Value(types.ContextKeyIp).(string)
	parsedIp := net.ParseIP(ip)
	groupId := internal.DetectCountryGroup(parsedIp).Id
	customContext := generateCustomContext(w, r, "static-pages")
	cacheKey := "static-pages:" + helpers.Md5Hash(
		fmt.Sprintf("%s:%s:%d:%s:%s:%d:%d",
			hostName, langId, page, sortBy, searchQuery, groupId, amount),
	)

	var cacheTtl types.Duration
	if config.CacheTimeouts.StaticPages != nil {
		cacheTtl = *config.CacheTimeouts.StaticPages
	} else {
		cacheTtl = internal.Config.CacheTimeouts.New
	}
	if page > 1 {
		if config.CacheTimeouts.StaticPagesPagination != nil {
			cacheTtl = *config.CacheTimeouts.StaticPagesPagination
		} else {
			cacheTtl = internal.Config.CacheTimeouts.NewPagination
		}
	}

	parsed, err := site.ParseTemplate("static-pages", path, config, customContext, nocache, cacheKey, time.Duration(cacheTtl),
		func() (pongo2.Context, error) {
			ctx := pongo2.Context{}
			response, err := db.GetCachedTimeout(cacheKey+":data", time.Duration(cacheTtl), time.Duration(cacheTtl), func() ([]byte, error) {
				return api.StaticPagesRaw(config, api.StaticPagesParams{
					Lang:        langId,
					Page:        page,
					Amount:      amount,
					GroupId:     groupId,
					Sort:        api.SortBy(sortBy),
					SearchQuery: searchQuery,
				})
			}, nocache)
			if err != nil {
				return ctx, err
			}
			results := new(types.ContentResults)
			if err = json.Unmarshal(response, results); err != nil {
				return ctx, err
			}
			if len(results.Items) == 0 && page > 1 {
				return ctx, redirectErr{
					url:  site.GetLink("static_pages", config, hostName, langId, false),
					code: http.StatusMovedPermanently,
				}
			}
			ctx["static_pages"] = results
			ctx["total"] = results.Total
			ctx["from"] = int64(results.From)
			ctx["to"] = int64(results.To)
			ctx["page"] = int64(results.Page)
			ctx["pages"] = int64(results.Pages)
			return ctx, nil
		}, w, r)
	if err != nil {
		if rErr, ok := err.(redirectErr); ok {
			http.Redirect(w, r, rErr.url, rErr.code)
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
