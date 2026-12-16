package handlers

import (
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-chi/render"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/helpers"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

type countInfo struct {
	siteConfig    *types.Config
	hostName      string
	categoryId    int64
	contentId     int64
	countView     bool
	ip            string
	groupId       int64 // группа стран определяется при постановке в очередь: воркеру нужен запрос
	countType     types.CountType
	countThumbId  int64
	countPosition int64
}

var countChannel = make(chan countInfo, 10000)

const (
	minCountThumbId       = -32768
	maxCountThumbId       = 32767
	countSlowJobThreshold = 2 * time.Second
)

var countEnqueued uint64
var countDropped uint64
var countProcessed uint64
var countActiveWorkers int64
var countSlowJobs uint64

type CountStats struct {
	QueueLen      int
	QueueCap      int
	Enqueued      uint64
	Dropped       uint64
	Processed     uint64
	ActiveWorkers int64
	SlowJobs      uint64
}

func CountStatsSnapshot() CountStats {
	return CountStats{
		QueueLen:      len(countChannel),
		QueueCap:      cap(countChannel),
		Enqueued:      atomic.LoadUint64(&countEnqueued),
		Dropped:       atomic.LoadUint64(&countDropped),
		Processed:     atomic.LoadUint64(&countProcessed),
		ActiveWorkers: atomic.LoadInt64(&countActiveWorkers),
		SlowJobs:      atomic.LoadUint64(&countSlowJobs),
	}
}

func parseCountTypeParam(config *types.Config, param string) types.CountType {
	switch param {
	case config.Params.CountTypeCategory:
		return types.CountTypeCategory
	case config.Params.CountTypeTopCategories:
		return types.CountTypeTopCategories
	case config.Params.CountTypeTopContent:
		return types.CountTypeTopContent
	case config.Params.CountTypeCategoryView:
		return types.CountTypeCategoryView
	default:
		return types.CountTypeNone
	}
}

func parseCountThumbId(raw string) int64 {
	countThumbId, _ := strconv.ParseInt(helpers.FirstNotEmpty(raw, "-1"), 10, 16)
	return countThumbId
}

func normalizeCountThumbId(countThumbId int64) int64 {
	if countThumbId < minCountThumbId {
		return minCountThumbId
	}
	if countThumbId > maxCountThumbId {
		return maxCountThumbId
	}
	return countThumbId
}

func parseCountPosition(raw string) int64 {
	countPosition, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || countPosition < 0 {
		return -1
	}
	return countPosition
}

func normalizeCountInfo(config *types.Config, hostName, ip string, categoryId, contentId int64, countView bool, countType types.CountType, countThumbId, countPosition int64) (countInfo, bool) {
	if categoryId > 0 && config.Routes.IdXorKey > 0 {
		categoryId = categoryId ^ config.Routes.IdXorKey
	}
	if contentId > 0 && config.Routes.IdXorKey > 0 {
		contentId = contentId ^ config.Routes.IdXorKey
	}
	countThumbId = normalizeCountThumbId(countThumbId)
	if countPosition < 0 {
		countPosition = -1
	}

	switch countType {
	case types.CountTypeTopContent:
		if contentId <= 0 {
			return countInfo{}, false
		}
	case types.CountTypeTopCategories, types.CountTypeCategoryView:
		if categoryId <= 0 {
			return countInfo{}, false
		}
	case types.CountTypeCategory:
		if categoryId <= 0 || contentId <= 0 {
			return countInfo{}, false
		}
	default:
		return countInfo{}, false
	}

	return countInfo{
		siteConfig:    config,
		hostName:      hostName,
		categoryId:    categoryId,
		contentId:     contentId,
		ip:            ip,
		countType:     countType,
		countThumbId:  countThumbId,
		countView:     countView,
		countPosition: countPosition,
	}, true
}

func buildCountInfoFromRequest(r *http.Request) (countInfo, bool) {
	if internal.IsBot(r.Header.Get("User-Agent")) {
		return countInfo{}, false
	}
	config := r.Context().Value(types.ContextKeyConfig).(*types.Config)
	hostName := r.Context().Value(types.ContextKeyHostName).(string)
	ip := r.Context().Value(types.ContextKeyIp).(string)

	categoryId, _ := strconv.ParseInt(r.URL.Query().Get(config.Params.CategoryId), 10, 32)
	contentId, _ := strconv.ParseInt(r.URL.Query().Get(config.Params.ContentId), 10, 64)
	countView := true
	if len(r.URL.Query().Get(config.Params.CountView)) > 0 {
		countView, _ = strconv.ParseBool(r.URL.Query().Get(config.Params.CountView))
	}

	info, ok := normalizeCountInfo(
		config,
		hostName,
		ip,
		categoryId,
		contentId,
		countView,
		parseCountTypeParam(config, r.URL.Query().Get(config.Params.CountType)),
		parseCountThumbId(r.URL.Query().Get(config.Params.CountThumbId)),
		parseCountPosition(r.URL.Query().Get(config.Params.CountPosition)),
	)
	if ok {
		info.groupId = internal.RequestCountryGroup(r).Id
	}
	return info, ok
}

func buildCountInfoFromRotation(rotationParams rotationParams, config *types.Config, hostName, ip, userAgent string) (countInfo, bool) {
	if internal.IsBot(userAgent) {
		return countInfo{}, false
	}
	return normalizeCountInfo(
		config,
		hostName,
		ip,
		rotationParams.CategoryId,
		rotationParams.ContentId,
		true,
		rotationParams.Type,
		rotationParams.ThumbId,
		rotationParams.Position,
	)
}

func enqueueCount(info countInfo) bool {
	select {
	case countChannel <- info:
		atomic.AddUint64(&countEnqueued, 1)
		return true
	default:
		dropped := atomic.AddUint64(&countDropped, 1)
		if dropped%100 == 1 {
			log.Printf("count channel full, dropped=%d host=%s type=%s queue=%d/%d", dropped, info.hostName, info.countType.String(), len(countChannel), cap(countChannel))
		}
		return false
	}
}

var Out = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	config := r.Context().Value(types.ContextKeyConfig).(*types.Config)
	hostName := r.Context().Value(types.ContextKeyHostName).(string)
	redirectUrl := r.URL.Query().Get(config.Params.CountRedirect)
	encryptedRedirectUrl := r.URL.Query().Get("e" + config.Params.CountRedirect)
	if redirectUrl == "" && encryptedRedirectUrl != "" {
		redirectUrl = helpers.DecryptBase64(encryptedRedirectUrl)
	}
	returnFunc := func() {
		// Function which redirects or return json at the end.
		if redirectUrl != "" {
			if internal.Config.General.Nginx && strings.HasPrefix(redirectUrl, "/") {
				w.Header().Set("X-Accel-Redirect", redirectUrl)
				return
			}
			http.Redirect(w, r, redirectUrl, http.StatusFound)
			if internal.Config.General.EnableAccessLog {
				log.Println(hostName, 302, redirectUrl)
			}
			return
		}
		render.JSON(w, r, M{"success": true})
	}
	if info, ok := buildCountInfoFromRequest(r); ok {
		enqueueCount(info)
	}
	returnFunc()
})

func doCount() {
	// function to count in separate goroutine
	for {
		func() {
			defer func() {
				if r := recover(); r != nil {
					log.Println("recover in doCount:", r)
				}
			}()
			info := <-countChannel
			atomic.AddInt64(&countActiveWorkers, 1)
			started := time.Now()
			defer func() {
				atomic.AddInt64(&countActiveWorkers, -1)
				atomic.AddUint64(&countProcessed, 1)
				if time.Since(started) > countSlowJobThreshold {
					atomic.AddUint64(&countSlowJobs, 1)
				}
			}()
			var ip = info.ip
			sess := db.GetSession(ip)
			defer db.SaveSession(ip, sess)
			groupId := info.groupId
			var countId int64
			var countViewType string
			switch info.countType {
			case types.CountTypeTopCategories, types.CountTypeCategoryView:
				countId = info.categoryId
				countViewType = "category"
			default:
				countId = info.contentId
				countViewType = "content"
			}
			if info.countView {
				lastSameEntityView := countViewType == "content" || countViewType == "category"
				lastSameEntityView = lastSameEntityView && sess.LastViewId == countId
				lastSameTypedView := sess.LastViewType == info.countType.String() && sess.LastViewId == countId
				if lastSameEntityView || lastSameTypedView {
					// no need to count view or click of this content/category
					return
				}
				sess.LastViewType = info.countType.String()
				sess.LastViewId = countId
				// Let's count view
				err := api.CountView(info.siteConfig, types.CountViewParams{
					Type:    countViewType,
					Id:      countId,
					Ip:      info.ip,
					ThumbId: int16(info.countThumbId),
				})
				if err != nil {
					log.Println("error counting view:", err)
					return
				}
			}
			// now let's count click
			switch info.countType {
			case types.CountTypeTopCategories:
				if sess.LastClickType == info.countType.String() && sess.LastClickId == countId {
					return
				}
				sess.LastClickType = info.countType.String()
				sess.LastClickId = countId
				err := api.TopCategoriesClick(info.siteConfig, types.CountClickParams{
					Ip:        info.ip,
					Id:        countId,
					GroupId:   groupId,
					CellIndex: info.countPosition,
				})
				if err != nil {
					log.Println("top categories click api error:", err)
				}
				return
			case types.CountTypeTopContent:
				if sess.LastClickType == info.countType.String() && sess.LastClickId == countId {
					return
				}
				sess.LastClickType = info.countType.String()
				sess.LastClickId = countId
				err := api.TopContentClick(info.siteConfig, types.CountClickParams{
					Ip:        info.ip,
					Id:        countId,
					GroupId:   groupId,
					CellIndex: info.countPosition,
				})
				if err != nil {
					log.Println("top content click api error:", err)
				}
				return
			case types.CountTypeCategory:
				if sess.LastClickType == info.countType.String() && sess.LastClickId == countId {
					return
				}
				sess.LastClickType = info.countType.String()
				sess.LastClickId = countId
				err := api.CategoryClick(info.siteConfig, info.categoryId, types.CountClickParams{
					Ip:        info.ip,
					Id:        countId,
					GroupId:   groupId,
					CellIndex: info.countPosition,
				})
				if err != nil {
					log.Println("category click api error: ", err, info.hostName, info.categoryId, info.ip, countId)
				}
				return
			}
		}()
	}
}
