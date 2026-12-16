package api

import (
	"encoding/json"
	"log"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pkg/errors"

	"sersh.com/totaltube/frontend/helpers"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

type Data map[string]any
type Method string
type ApiUri string

var ApiHasTrouble atomic.Bool
var ApiWriteHasTrouble atomic.Bool
var apiCheckMutex sync.Mutex
var apiWriteErrCount atomic.Int32
var apiReadErrCount atomic.Int32
var errsForTrouble = int32(10)
var apiCheckRunning atomic.Bool

type apiResponse struct {
	Success bool            `json:"success"`
	Value   json.RawMessage `json:"value"`
	Deleted *struct{}       `json:"deleted"`
}

const (
	methodGet  Method = "GET"
	methodPost Method = "POST"
)
const (
	uriAutocomplete       ApiUri = "autocomplete"
	uriTimeframes         ApiUri = "timeframes"
	uriOptions            ApiUri = "options"
	uriContentItem        ApiUri = "content-item"
	uriStaticPage         ApiUri = "static-page"
	uriStaticPages        ApiUri = "static-pages"
	uriContentId          ApiUri = "content-id"
	uriTopContent         ApiUri = "top-content"
	uriCategory           ApiUri = "category"
	uriCategoryInfo       ApiUri = "category-info"
	uriChannelInfo        ApiUri = "channel-info"
	uriTopCategories      ApiUri = "top-categories"
	uriContent            ApiUri = "content"
	uriCategoriesList     ApiUri = "categories-list"
	uriModelsList         ApiUri = "models-list"
	uriModel              ApiUri = "model"
	uriChannelsList       ApiUri = "channels-list"
	uriTopSearches        ApiUri = "searches/top"
	uriRandomSearches     ApiUri = "searches/random"
	uriRelated            ApiUri = "related"
	uriDmca               ApiUri = "dmca"
	uriCountView          ApiUri = "count-view"
	uriTopCategoriesClick ApiUri = "count-click/top-categories"
	uriCategoryClick      ApiUri = "count-click/category"
	uriTopContentClick    ApiUri = "count-click/top-content"
	uriLanguages          ApiUri = "languages"
	uriCountryGroups      ApiUri = "country-groups"
	uriBadbotRegister     ApiUri = "badbot"
	uriBadBotsList        ApiUri = "badbots"
	uriWhitelistBotsList  ApiUri = "bot-whitelist"
	uriRating             ApiUri = "rating"
	uriCtrTrackerEvent    ApiUri = "ctr-tracker/event"
	uriHealth             ApiUri = "health"
	uriUpdateConfig       ApiUri = "update-config"
	uriSites              ApiUri = "sites"
)

var ErrApiWriteTrouble = errors.New("api not available for write operations now. Try later")
var ErrApiTrouble = errors.New("api not available now. Try later")

// ErrContentGone identifies an explicit deleted-content marker from the minion.
var ErrContentGone = errors.New("content item not found: deleted")

func Request(siteConfig *types.Config, method Method, uri ApiUri, data any) (response json.RawMessage, err error) {
	return requestInternal(siteConfig, method, uri, data, "")
}

func RequestWithAuth(siteConfig *types.Config, method Method, uri ApiUri, data any, token string) (response json.RawMessage, err error) {
	return requestInternal(siteConfig, method, uri, data, token)
}

func requestInternal(siteConfig *types.Config, method Method, uri ApiUri, data any, token string) (response json.RawMessage, err error) {
	//nolint
	if ApiHasTrouble.Load() {
		//return nil, ErrApiTrouble
	}
	//nolint
	if method != methodGet && ApiWriteHasTrouble.Load() {
		//return nil, ErrApiWriteTrouble
	}
	siteName := internal.Config.General.ApiUrl
	if siteConfig != nil {
		siteName = siteConfig.Hostname
	}
	f := helpers.SiteFetch(siteConfig)(string(uri))
	f.WithMethod(string(method))

	if token != "" {
		if !strings.HasPrefix(token, "Bearer ") {
			token = "Bearer " + token
		}
		f.WithHeader("Comment-Authorization", token)
	}
	if method == "GET" && data != nil {
		queryParams, ok := data.(url.Values)
		if !ok {
			err = errors.New("wrong query params")
			return
		}
		f.WithQuery(queryParams)
	} else if data != nil {
		f.WithJsonData(data)
	}
	var resp []byte
	resp, err = f.Do()
	if err != nil {
		err = errors.Wrap(err, "error getting "+internal.Config.General.ApiUrl+string(uri))
		if method == methodGet {
			errCount := apiReadErrCount.Add(1)
			if errCount > errsForTrouble {
				if apiCheckRunning.CompareAndSwap(false, true) {
					ApiHasTrouble.Store(true)
					go periodicCheckApi()
				}
			}
		} else {
			errCount := apiWriteErrCount.Add(1)
			if errCount > errsForTrouble {
				if apiCheckRunning.CompareAndSwap(false, true) {
					ApiWriteHasTrouble.Store(true)
					go periodicCheckApi()
				}
			}
		}
		return
	} else if method == methodGet {
		apiReadErrCount.Store(0)
	} else {
		apiWriteErrCount.Store(0)
	}
	var r apiResponse
	err = json.Unmarshal(resp, &r)
	if err != nil {
		log.Println(err, siteName, method, uri, string(resp))
		return
	}
	if !r.Success {
		var errorString string
		_ = json.Unmarshal(r.Value, &errorString)
		message := "error from api: " + errorString + ", " + string(method) + ", " + string(uri)
		if uri == uriContentItem && errorString == "content not found" && r.Deleted != nil {
			err = errors.Wrap(ErrContentGone, message)
		} else {
			err = errors.New(message)
		}
		if !strings.Contains(errorString, "favicon.ico") && !strings.Contains(errorString, "not found") {
			log.Printf("error from api: %s, %s, %s, %s", errorString, siteName, method, uri)
		}
		return
	}
	response = r.Value
	return
}

func periodicCheckApi() {
	defer func() {
		apiCheckRunning.Store(false)
	}()
	backoff := 500 * time.Millisecond
	maxBackoff := 5 * time.Second
	for {
		if !ApiHasTrouble.Load() && !ApiWriteHasTrouble.Load() {
			return
		}

		recovered := false
		if ApiHasTrouble.Load() {
			if _, err := Request(nil, methodGet, uriHealth, nil); err == nil {
				ApiHasTrouble.Store(false)
				apiReadErrCount.Store(0)
				apiWriteErrCount.Store(0)
				recovered = true
			}
		}
		if ApiWriteHasTrouble.Load() {
			if _, err := Request(nil, methodPost, uriHealth, nil); err == nil {
				ApiWriteHasTrouble.Store(false)
				apiWriteErrCount.Store(0)
				recovered = true
			}
		}

		if !ApiHasTrouble.Load() && !ApiWriteHasTrouble.Load() {
			return
		}

		if recovered {
			backoff = 500 * time.Millisecond
		} else if backoff < maxBackoff {
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		}
		time.Sleep(backoff)
	}
}
