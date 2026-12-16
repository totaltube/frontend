package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/helpers"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

func contentItemNegativeCacheKey(config *types.Config, lang, slug string, id int64, groupId int64) string {
	return helpers.Md5Hash(fmt.Sprintf("content-item:%s:%s:%d:%d:%s", config.Hostname, lang, groupId, id, slug))
}

func contentItemNegativeCacheTTL() time.Duration {
	ttl := time.Duration(internal.Config.General.NegativeCacheContentItemTTL)
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	return ttl
}

func contentItemRaw(config *types.Config, lang, slug string, id int64, omitRelatedForLink bool, relatedAmount int64, groupId int64, related *api.RelatedParams) (json.RawMessage, error) {
	key := contentItemNegativeCacheKey(config, lang, slug, id, groupId)
	if internal.Config.General.NegativeCacheEnabled {
		switch db.GetAPINegativeCache(key) {
		case http.StatusGone:
			return nil, api.ErrContentGone
		case http.StatusNotFound:
			return nil, errors.New("content item not found")
		}
	}
	response, err := api.ContentItemRaw(config, lang, slug, id, omitRelatedForLink, relatedAmount, groupId, related)
	if contentItemShouldNegativeCache(err) && internal.Config.General.NegativeCacheEnabled {
		status := http.StatusNotFound
		if errors.Is(err, api.ErrContentGone) {
			status = http.StatusGone
		}
		db.SetAPINegativeCache(key, status, contentItemNegativeCacheTTL())
	}
	return response, err
}

func contentItemShouldNegativeCache(err error) bool {
	return err != nil && (errors.Is(err, api.ErrContentGone) || strings.Contains(err.Error(), "not found"))
}

func contentItem(config *types.Config, lang, slug string, id int64, omitRelatedForLink bool, relatedAmount int64, groupId int64, related *api.RelatedParams) (*types.ContentItemResult, error) {
	response, err := contentItemRaw(config, lang, slug, id, omitRelatedForLink, relatedAmount, groupId, related)
	if err != nil {
		return nil, err
	}
	result := new(types.ContentItemResult)
	if err = json.Unmarshal(response, result); err != nil {
		return nil, err
	}
	format := result.GetThumbFormat()
	result.ThumbFormat = format.Name
	result.ThumbsWidth = int32(format.Width)
	result.ThumbsHeight = int32(format.Height)
	result.ThumbsAmount = int32(format.Amount)
	result.ThumbRetina = format.Retina
	result.ThumbType = format.Type
	result.ThumbWidth = result.ThumbsHeight
	result.ThumbHeight = result.ThumbsHeight
	return result, nil
}
