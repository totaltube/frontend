package handlers

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/flosch/pongo2/v6"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/render"
	"github.com/pkg/errors"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/helpers"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/middlewares"
	"sersh.com/totaltube/frontend/site"
	"sersh.com/totaltube/frontend/types"
)

var VideoEmbed = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	path := r.Context().Value(types.ContextKeyPath).(string)
	config := r.Context().Value(types.ContextKeyConfig).(*types.Config)
	hostName := r.Context().Value(types.ContextKeyHostName).(string)
	nocache, _ := strconv.ParseBool(r.URL.Query().Get(config.Params.Nocache))
	langId := r.Context().Value(types.ContextKeyLang).(string)
	slug := chi.URLParam(r, "slug")
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if id == 0 && slug == "" {
		Output404(w, r, "content item not found")
		return
	}
	if id > 0 && config.Routes.IdXorKey > 0 {
		id = id ^ config.Routes.IdXorKey
	}
	groupId := internal.RequestCountryGroup(r).Id
	customContext := generateCustomContext(w, r, "video-embed")
	params := customContext["params"].(map[string]string)
	relatedRandomizeLast := 0
	if config.Related.Randomize != nil {
		relatedRandomizeLast = *config.Related.Randomize
	} else if internal.Config.Related.Randomize != nil {
		relatedRandomizeLast = *internal.Config.Related.Randomize
	}
	relatedParams := &api.RelatedParams{
		TitleTranslated:              config.Related.TitleTranslated,
		TitleTranslatedMinTermFreq:   config.Related.TitleTranslatedMinTermFreq,
		TitleTranslatedMaxQueryTerms: config.Related.TitleTranslatedMaxQueryTerms,
		TitleTranslatedBoost:         config.Related.TitleTranslatedBoost,
		Title:                        config.Related.Title,
		TitleMinTermFreq:             config.Related.TitleMinTermFreq,
		TitleMaxQueryTerms:           config.Related.TitleMaxQueryTerms,
		TitleBoost:                   config.Related.TitleBoost,
		Tags:                         config.Related.Tags,
		TagsMinTermFreq:              config.Related.TagsMinTermFreq,
		TagsMaxQueryTerms:            config.Related.TagsMaxQueryTerms,
		TagsBoost:                    config.Related.TagsBoost,
		RandomizeLast:                relatedRandomizeLast,
	}
	cacheKey := "video-embed:" + helpers.Md5Hash(
		fmt.Sprintf("%s:%s:%d:%s:%d", hostName, langId, id, slug, groupId),
	)
	var cacheTtl types.Duration
	if config.CacheTimeouts.ContentItem != nil {
		cacheTtl = *config.CacheTimeouts.ContentItem
	} else {
		cacheTtl = internal.Config.CacheTimeouts.ContentItem
	}
	parsed, err := site.ParseTemplate("video-embed", path, config, customContext, nocache, cacheKey, time.Duration(cacheTtl),
		func() (pongo2.Context, error) {
			ctx := pongo2.Context{}
			// getting category information from cache or from api
			var results = new(types.ContentItemResult)
			var err error
			var response json.RawMessage
			response, err = db.GetCachedTimeout(cacheKey+":data", time.Duration(cacheTtl), time.Duration(cacheTtl), func() ([]byte, error) {
				return contentItemRaw(config, langId, slug, id, true, 0, groupId, relatedParams)
			}, nocache)
			if err != nil {
				if errors.Is(err, api.ErrContentGone) {
					return ctx, err
				}
				if strings.Contains(err.Error(), "not found") {
					return ctx, errors.New("content item not found")
				}
				return ctx, err
			}
			err = json.Unmarshal(response, results)
			if err != nil {
				return ctx, err
			}
			if results.Type != "video" && results.Type != "video-hotlink" {
				log.Printf("wrong type of video on embed page - %s, hostname: %s, site: %s", results.Type, hostName, config.Hostname)
				return ctx, errors.New("content item not found")
			}

			ctx["content_item"] = results
			ctx["related"] = results.Related
			// let's add first category name to params
			if len(results.Categories) > 0 {
				params["category"] = results.Categories[0].Slug
			} else {
				params["category"] = "default"
			}
			ctx["params"] = params
			return ctx, nil
		}, w, r)
	if err != nil {
		if errors.Is(err, api.ErrContentGone) {
			outputNotFound(w, r, err.Error(), http.StatusGone)
			return
		}
		if strings.Contains(err.Error(), "not found") {
			render.Status(r, 404)
			render.HTML(w, r, "content not found")
			return
		}
		Output500(w, r, err)
		return
	}
	if middlewares.HeadersSent(w) {
		return
	}
	w.Header().Set("X-Robots-Tag", "noindex")
	w.Header().Del("X-Frame-Options")
	if len(config.General.FrameAncestors) > 0 {
		w.Header().Set("Content-Security-Policy", "frame-ancestors "+strings.Join(config.General.FrameAncestors, " "))
		if slices.Contains(config.General.FrameAncestors, "*") {
			w.Header().Set("X-Frame-Options", "ALLOWALL")
		}
	} else {
		w.Header().Set("Content-Security-Policy", "frame-ancestors *")
		w.Header().Set("X-Frame-Options", "ALLOWALL")
	}
	render.HTML(w, r, string(parsed))
})
