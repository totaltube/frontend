package handlers

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/render"
	"github.com/samber/lo"
	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/helpers"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/middlewares"
	"sersh.com/totaltube/frontend/site"
	"sersh.com/totaltube/frontend/types"
)

// ToplistData will handle requests to get most clickable thumbs for trading with other sites
var ToplistData = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	config := r.Context().Value(types.ContextKeyConfig).(*types.Config)
	hostName := r.Context().Value(types.ContextKeyHostName).(string)
	nocache, _ := strconv.ParseBool(r.URL.Query().Get(config.Params.Nocache))
	query := r.URL.Query().Get("query")
	lang := r.URL.Query().Get("lang")
	noParams := (query == "") && (lang == "")
	lang = normalizeToplistLanguage(config, lang)
	contentHost := toplistHostForLanguage(config, lang, hostName)
	groupId := internal.RequestCountryGroup(r).Id
	var additionalLanguages []string
	/*if noParams {
		additionalLanguages = lo.Map(internal.GetLanguages(config), func(language types.Language, _ int) string {
			return language.Id
		})
		additionalLanguages = lo.Filter(additionalLanguages, func(language string, _ int) bool {
			return language != config.General.DefaultLanguage
		})
	}*/
	cacheKey := fmt.Sprintf(`td:%s`, helpers.Md5Hash(fmt.Sprintf(`%s-%s-%s-%d-%v`, hostName, query, lang, groupId, noParams)))
	cacheTtl := time.Minute * 30

	var mapToplistRes = func(item *types.ContentResult, _ int) types.ToplistItem {
		description := ""
		if item.Description != nil {
			description = *item.Description
		}
		thumb, hiresThumb := toplistThumbs(item, config.General.ToplistThumbFormats)
		category := "default"
		if len(item.Categories) > 0 {
			category = item.Categories[0].Slug
		}
		args := []any{"full_url", true, "id", item.Id, "slug", item.Slug, "category", category}
		if d, ok := config.LanguageDomains[lang]; ok && d != "" {
			if target, ok := internal.ParseLanguageDomainTarget(d); ok && target.IsDedicated {
				args = append(args, "is_dedicated", true)
			}
		}
		return types.ToplistItem{
			Title:                   item.Title,
			Description:             description,
			TitleTranslations:       item.TitleTranslations,
			DescriptionTranslations: item.DescriptionTranslations,
			Thumb:                   thumb,
			Thumbs:                  toplistThumbVariants(item),
			HiresThumb:              hiresThumb,
			ContentData: types.ToplistContentData{
				ContentId: item.Id,
				Url:       site.GetLink("content-item", config, contentHost, lang, false, args...),
			},
		}
	}
	result, err := db.GetCachedTimeout(cacheKey, cacheTtl, cacheTtl/2, func() (result []byte, err error) {
		var amount int64 = 50
		var toplistResults types.ToplistResults
		toplistResults.Items = make([]types.ToplistItem, 0, 50)
		toplistResults.Success = true
		if noParams {
			if links := buildToplistLanguageLinks(config, hostName); len(links) > 0 {
				toplistResults.LanguageLinks = links
			}
		}
		if query != "" {
			var queryResult json.RawMessage
			queryResult, err = api.ContentRaw(config, api.ContentParams{
				Amount:              amount,
				Lang:                lang,
				Sort:                api.SortPopular,
				SearchQuery:         query,
				GroupId:             groupId,
				Page:                1,
				AdditionalLanguages: additionalLanguages,
			})
			if err != nil {
				log.Println(err)
				return
			}
			contentResults := new(types.ContentResults)
			err = json.Unmarshal(queryResult, contentResults)
			if err != nil {
				log.Println(err)
				return
			}
			toplistResults.Items = append(toplistResults.Items, lo.Map(contentResults.Items, mapToplistRes)...)
			if len(toplistResults.Items) >= int(amount) {
				result, err = json.Marshal(toplistResults)
				return
			}
			amount = amount - int64(len(toplistResults.Items))
		}
		// all remaining items will be taken from popular
		var popularResult json.RawMessage
		popularResult, err = api.ContentRaw(config, api.ContentParams{
			Amount:              amount,
			Lang:                lang,
			Sort:                api.SortPopular,
			GroupId:             groupId,
			Page:                1,
			AdditionalLanguages: additionalLanguages,
		})
		if err != nil {
			log.Println(err)
			return
		}
		contentResults := new(types.ContentResults)
		err = json.Unmarshal(popularResult, contentResults)
		if err != nil {
			log.Println(err)
			return
		}
		toplistResults.Items = append(toplistResults.Items, lo.Map(contentResults.Items, mapToplistRes)...)
		result, err = json.Marshal(toplistResults)
		return
	}, nocache)
	if err != nil {
		render.Status(r, http.StatusInternalServerError)
		render.JSON(w, r, M{"success": false, "error": err.Error()})
		return
	}
	if middlewares.HeadersSent(w) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Robots-Tag", "noindex")
	_, _ = w.Write(result)
})

// normalizeToplistLanguage resolves the requested toplist language against the
// site configuration. Single-language sites always use the default language, and
// multilingual sites accept only languages the site actually serves, falling back
// to the default language for anything else.
func normalizeToplistLanguage(config *types.Config, lang string) string {
	if !config.General.MultiLanguage {
		return config.General.DefaultLanguage
	}
	lang = strings.ToLower(strings.Split(lang, "-")[0])
	if lang == "zh" {
		lang = "zh-Hans"
	}
	for _, available := range internal.GetLanguages(config) {
		if available.Id == lang {
			return lang
		}
	}
	return config.General.DefaultLanguage
}

// toplistThumbs builds thumb urls for the toplist data exchange. Formats from the list
// are tried in order, the first format present in the item wins. When none of the listed
// formats is present (or the list is empty), the item's first format is used.
func toplistThumbs(item *types.ContentResult, formats []string) (thumb, hiresThumb string) {
	thumb = item.Thumb(formats...)
	hiresThumb = item.HiresThumb(formats...)
	if hiresThumb == thumb {
		hiresThumb = ""
	}
	return
}

// toplistThumbVariants includes every format for the selected frame, including retina sizes.
func toplistThumbVariants(item *types.ContentResult) []types.ToplistThumb {
	count := len(item.ThumbFormats)
	for _, format := range item.ThumbFormats {
		if format.Retina {
			count++
		}
	}
	thumbs := make([]types.ToplistThumb, 0, count)
	for _, format := range item.ThumbFormats {
		thumbs = append(thumbs, types.ToplistThumb{
			Url:    item.Thumb(format.Name),
			Width:  format.Width,
			Height: format.Height,
		})
		if format.Retina {
			thumbs = append(thumbs, types.ToplistThumb{
				Url:    item.HiresThumb(format.Name),
				Width:  format.Width * 2,
				Height: format.Height * 2,
			})
		}
	}
	return thumbs
}

func buildToplistLanguageLinks(config *types.Config, fallbackHost string) map[string]string {
	route := config.General.RouteForToplistLanguageLinks
	if route == "" {
		if config.Routes.TopContent == "/" {
			route = "top-content"
		} else if config.Routes.TopCategories == "/" {
			route = "top-categories"
		} else if config.Routes.Popular == "/" {
			route = "popular"
		} else if config.Routes.New == "/" {
			route = "new"
		}
	}
	if config == nil || !config.General.MultiLanguage || !config.General.IncludeToplistLanguageLinks || route == "" {
		return nil
	}
	languages := internal.GetLanguages(config)
	if len(languages) == 0 {
		return nil
	}
	languageLinks := make(map[string]string, len(languages))
	for _, language := range languages {
		if language.Id == "" {
			continue
		}
		changeLangLink := true
		if config.General.NoRedirectDefaultLanguage && language.Id == config.General.DefaultLanguage {
			changeLangLink = false
		}
		hostForLink := toplistHostForLanguage(config, language.Id, fallbackHost)
		domainValue := strings.TrimSpace(config.LanguageDomains[language.Id])
		if hostForLink == "" {
			continue
		}
		args := make([]any, 0, 6)
		args = append(args, "full_url", true)
		if domainValue != "" {
			if target, ok := internal.ParseLanguageDomainTarget(domainValue); ok && target.IsDedicated {
				args = append(args, "is_dedicated", true)
			}
		}

		link := site.GetLink(route, config, hostForLink, language.Id, changeLangLink, args...)
		if link == "" {
			continue
		}
		languageLinks[language.Id] = link
		languageIdShort := strings.Split(language.Id, "-")[0]
		if languageIdShort != language.Id {
			languageLinks[languageIdShort] = link
		}
	}
	if len(languageLinks) == 0 {
		return nil
	}
	return languageLinks
}

func toplistHostForLanguage(config *types.Config, lang, fallbackHost string) string {
	if domainValue := strings.TrimSpace(config.LanguageDomains[lang]); domainValue != "" {
		if target, ok := internal.ParseLanguageDomainTarget(domainValue); ok {
			return target.Host
		}
		return internal.NormalizeHost(domainValue)
	}
	if target, ok := internal.GetDefaultLanguageDomainTarget(config); ok && target.Host != "" {
		return target.Host
	}
	if host := strings.TrimSpace(fallbackHost); host != "" {
		return host
	}
	return config.Hostname
}
