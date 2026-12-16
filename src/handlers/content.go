package handlers

import (
	"fmt"
	"log"
	"net"
	"strconv"
	"strings"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

// excludeCacheSuffix — суффикс ключа кэша данных листинга; пустой без исключений (ключ не меняется).
func excludeCacheSuffix(e *types.ContentExclude) string {
	if k := e.CacheKey(); k != "" {
		return ":excl=" + k
	}
	return ""
}

// applyExcludeArg применяет аргумент виджета exclude*/exclude_* к исключениям по умолчанию.
// "exclude","none" отключает исключения; exclude_categories/tags/custom (через запятую)
// заменяют соответствующий список, остальные списки берутся из значения по умолчанию.
// Исходное значение не меняется (оно может быть из конфига).
func applyExcludeArg(e *types.ContentExclude, name, val string) *types.ContentExclude {
	if name == "exclude" {
		if val == "none" {
			return nil
		}
		return e
	}
	n := new(types.ContentExclude)
	if e != nil {
		*n = *e
	}
	var list []string
	for _, v := range strings.Split(val, ",") {
		if v = strings.TrimSpace(v); v != "" {
			list = append(list, v)
		}
	}
	switch name {
	case "exclude_categories":
		n.Categories = list
	case "exclude_tags":
		n.Tags = list
	case "exclude_custom":
		n.Custom = list
	}
	return n
}

func getContentFunc(config *types.Config, langId string, userAgent string, ip string, groupId int64) func(args ...any) *types.ContentResults {
	return func(args ...any) *types.ContentResults {
		parsingName := true
		params := api.ContentParams{
			Ip:      net.ParseIP(ip),
			Lang:    langId,
			IsBot:   internal.IsBot(userAgent),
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
			case "category_id":
				params.CategoryId, _ = strconv.ParseInt(val, 10, 32)
			case "category_slug":
				params.CategorySlug = val
			case "channel_id":
				params.ChannelId, _ = strconv.ParseInt(val, 10, 32)
			case "model_id":
				params.ModelId, _ = strconv.ParseInt(val, 10, 32)
			case "channel_slug":
				params.ChannelSlug = val
			case "model_slug":
				params.ModelSlug = val
			case "related_message":
				params.RelatedMessage = val
			case "sort":
				params.Sort = api.SortBy(val)
			case "timeframe":
				params.Timeframe = val
			case "tag":
				params.Tag = val
			case "duration_gte":
				params.DurationGte, _ = strconv.ParseInt(val, 10, 64)
			case "duration_lt":
				params.DurationLt, _ = strconv.ParseInt(val, 10, 64)
			case "search_query":
				params.SearchQuery = val
			case "is_natural":
				params.IsNatural, _ = strconv.ParseBool(val)
			case "group_id":
				params.GroupId, _ = strconv.ParseInt(val, 10, 32)
			case "exclude", "exclude_categories", "exclude_tags", "exclude_custom":
				params.Exclude = applyExcludeArg(params.Exclude, curName, val)
			}
		}
		if results, _, err := api.Content(config, params); err != nil {
			log.Println("error getting content: ", err)
			return nil
		} else {
			return results
		}
	}
}
