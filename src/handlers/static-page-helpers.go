package handlers

import (
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"time"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/helpers"
	"sersh.com/totaltube/frontend/types"
)

func getStaticPageFunc(config *types.Config, langId string, groupId int64, nocache bool) func(args ...any) *types.ContentItemResult {
	var cacheTime types.Duration
	if config.CacheTimeouts.StaticPage != nil {
		cacheTime = *config.CacheTimeouts.StaticPage
	}

	return func(args ...any) *types.ContentItemResult {
		parsingName := true
		var id int64
		var slug string
		curName := ""
		for k := range args {
			if parsingName {
				curName = fmt.Sprintf("%v", args[k])
				parsingName = false
				continue
			}
			val := fmt.Sprintf("%v", args[k])
			parsingName = true
			switch curName {
			case "lang":
				langId = val
			case "id":
				id, _ = strconv.ParseInt(val, 10, 64)
			case "slug":
				slug = val
			case "group_id":
				groupId, _ = strconv.ParseInt(val, 10, 32)
			case "cache":
				cacheTime = types.Duration(types.ParseHumanDuration(val))
			}
		}
		if id == 0 && slug == "" {
			log.Println("can't get static page: no id or slug", config.Hostname)
			return nil
		}

		if cacheTime <= 0 {
			result, err := api.StaticPage(config, langId, slug, id, groupId, nil)
			if err != nil {
				log.Println("can't get static page:", err, config.Hostname)
				return nil
			}
			return result
		}

		cacheKey := "static-page:" + helpers.Md5Hash(
			fmt.Sprintf("%s:%s:%d:%s:%d", config.Hostname, langId, id, slug, groupId),
		)
		results, err := db.GetCachedTimeout(cacheKey+":data", time.Duration(cacheTime), time.Duration(cacheTime), func() ([]byte, error) {
			return api.StaticPageRaw(config, langId, slug, id, groupId, nil)
		}, nocache)
		if err != nil {
			log.Println("can't get static page:", err, config.Hostname)
			return nil
		}
		var result = new(types.ContentItemResult)
		err = json.Unmarshal(results, result)
		if err != nil {
			log.Println("can't get static page:", err, config.Hostname)
			return nil
		}
		return result
	}
}

func getStaticPagesFunc(config *types.Config, langId string, userAgent string, ip string, groupId int64) func(args ...any) *types.ContentResults {
	_ = userAgent
	_ = ip

	return func(args ...any) *types.ContentResults {
		parsingName := true
		params := api.StaticPagesParams{
			Lang:    langId,
			GroupId: groupId,
		}
		curName := ""
		for k := range args {
			if parsingName {
				curName = fmt.Sprintf("%v", args[k])
				parsingName = false
				continue
			}
			val := fmt.Sprintf("%v", args[k])
			parsingName = true
			switch curName {
			case "lang":
				params.Lang = val
			case "page":
				params.Page, _ = strconv.ParseInt(val, 10, 16)
			case "amount":
				params.Amount, _ = strconv.ParseInt(val, 10, 32)
			case "sort":
				params.Sort = api.SortBy(val)
			case "timeframe":
				params.Timeframe = val
			case "search_query":
				params.SearchQuery = val
			case "group_id":
				params.GroupId, _ = strconv.ParseInt(val, 10, 32)
			}
		}
		if results, _, err := api.StaticPages(config, params); err != nil {
			log.Println("error getting static pages: ", err)
			return nil
		} else {
			return results
		}
	}
}
