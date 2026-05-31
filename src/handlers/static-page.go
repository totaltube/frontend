package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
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

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/helpers"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/middlewares"
	"sersh.com/totaltube/frontend/site"
	"sersh.com/totaltube/frontend/types"
)

var StaticPage = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	path := r.Context().Value(types.ContextKeyPath).(string)
	config := r.Context().Value(types.ContextKeyConfig).(*types.Config)
	hostName := r.Context().Value(types.ContextKeyHostName).(string)
	nocache, _ := strconv.ParseBool(r.URL.Query().Get(config.Params.Nocache))
	langId := r.Context().Value(types.ContextKeyLang).(string)
	slug, _ := url.PathUnescape(chi.URLParam(r, "slug"))
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)

	if id == 0 && slug == "" {
		Output404(w, r, "static page not found")
		return
	}
	if id > 0 && config.Routes.IdXorKey > 0 {
		id = id ^ config.Routes.IdXorKey
	}

	ip := r.Context().Value(types.ContextKeyIp).(string)
	groupId := internal.DetectCountryGroup(net.ParseIP(ip)).Id
	additionalLanguages := make([]string, 0)
	for _, language := range internal.GetLanguages(config) {
		if language.Id != "" && language.Id != langId {
			additionalLanguages = append(additionalLanguages, language.Id)
		}
	}

	customContext := generateCustomContext(w, r, "static-page")
	params := customContext["params"].(map[string]string)

	cacheKey := fmt.Sprintf("%s:%s:%d:%s:%d", hostName, langId, id, slug, groupId)
	for _, param := range config.General.CacheKeyQueryParams {
		v := r.URL.Query().Get(param)
		if v != "" {
			cacheKey += fmt.Sprintf(":%s:%s", param, v)
		}
	}
	cacheKey = "static-page:" + helpers.Md5Hash(cacheKey)

	var cacheTtl types.Duration
	if config.CacheTimeouts.StaticPage != nil {
		cacheTtl = *config.CacheTimeouts.StaticPage
	} else {
		cacheTtl = internal.Config.CacheTimeouts.ContentItem
	}

	parsed, err := site.ParseTemplate("static-page", path, config, customContext, nocache, cacheKey, time.Duration(cacheTtl),
		func() (pongo2.Context, error) {
			ctx := pongo2.Context{}
			result := new(types.ContentItemResult)
			response, err := db.GetCachedTimeout(cacheKey+":data", time.Duration(cacheTtl), time.Duration(cacheTtl), func() ([]byte, error) {
				return api.StaticPageRaw(config, langId, slug, id, groupId, additionalLanguages)
			}, nocache)
			if err != nil {
				if strings.Contains(err.Error(), "not found") || strings.Contains(err.Error(), "requires slug or id") {
					return ctx, errors.New("static page not found")
				}
				return ctx, err
			}
			if len(response) == 0 {
				return ctx, errors.New("static page not found")
			}
			err = json.Unmarshal(response, result)
			if err != nil {
				return ctx, err
			}
			if result.Type != types.ContentTypeStaticPage {
				return ctx, errors.New("static page not found")
			}
			if slug != "" && result.Slug != slug {
				return nil, redirectErr{
					url:  site.GetLink("static_page", config, hostName, langId, false, "slug", result.Slug, "id", result.Id),
					code: 301,
				}
			}

			id := result.Id
			if config.Routes.IdXorKey > 0 {
				id = id ^ config.Routes.IdXorKey
			}
			params["id"] = strconv.FormatInt(id, 10)
			params["slug"] = result.Slug
			ctx["params"] = params
			ctx["static_page"] = result
			return ctx, nil
		}, w, r)
	if err != nil {
		if rErr, ok := err.(redirectErr); ok {
			http.Redirect(w, r, rErr.url, rErr.code)
			if internal.Config.General.EnableAccessLog {
				log.Printf("Redirected to %s", rErr.url)
			}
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
