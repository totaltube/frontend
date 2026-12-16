package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

// Пересылка пачки трекера в миньон идёт отдельным путём, а не через Request:
// это фоновая телеметрия, и её сбои не должны трогать общие счётчики
// ошибок API (ApiHasTrouble и т.п.) и сыпать в лог на каждый запрос.
// helpers.SiteFetch не годится: он не отдаёт HTTP-статус (только ошибку
// "wrong status code") и логирует каждую неудачу.

const (
	ctrTrackerForwardTimeout = 3 * time.Second
	ctrTrackerMaxForwards    = 64
)

// CtrTrackerForwardResult — как ответить браузеру после пересылки.
type CtrTrackerForwardResult int

const (
	// CtrTrackerForwardOk — миньон принял пачку (2xx).
	CtrTrackerForwardOk CtrTrackerForwardResult = iota
	// CtrTrackerForwardRejected — миньон отверг пачку (4xx): повтор бесполезен.
	CtrTrackerForwardRejected
	// CtrTrackerForwardRetry — сеть, таймаут, 5xx или очередь занята: можно
	// повторить позже.
	CtrTrackerForwardRetry
)

var (
	ctrTrackerForwardSlots   = make(chan struct{}, ctrTrackerMaxForwards)
	ctrTrackerForwardLastLog atomic.Int64
	ctrTrackerForwardClient  = &http.Client{Timeout: ctrTrackerForwardTimeout, Transport: ctrTrackerForwardTransport()}
)

// ctrTrackerForwardTransport держит столько готовых соединений с миньоном,
// сколько пересылок идёт одновременно: у стандартного транспорта их два на
// хост, и на пиках соединения открывались бы заново на каждую пачку.
func ctrTrackerForwardTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConns = ctrTrackerMaxForwards
	t.MaxIdleConnsPerHost = ctrTrackerMaxForwards
	return t
}

// ctrTrackerForwardLog пишет в лог не чаще раза в минуту.
func ctrTrackerForwardLog(args ...any) {
	now := time.Now().Unix()
	last := ctrTrackerForwardLastLog.Load()
	if now-last < 60 || !ctrTrackerForwardLastLog.CompareAndSwap(last, now) {
		return
	}
	log.Println(append([]any{"ctr tracker: can't forward events:"}, args...)...)
}

// CtrTrackerEvents перекладывает пачку показов и кликов в миньон. Токен уже
// проверен фронтом; подписи меток и токена миньон проверяет сам.
func CtrTrackerEvents(siteConfig *types.Config, body []byte) CtrTrackerForwardResult {
	// Неблокирующий семафор: при всплеске не копим горутины, а сразу
	// просим браузер повторить позже.
	select {
	case ctrTrackerForwardSlots <- struct{}{}:
		defer func() { <-ctrTrackerForwardSlots }()
	default:
		return CtrTrackerForwardRetry
	}
	apiUrl := internal.Config.General.ApiUrl
	apiSecret := internal.Config.General.ApiSecret
	if siteConfig != nil {
		if siteConfig.General.ApiUrl != "" {
			apiUrl = siteConfig.General.ApiUrl
		}
		if siteConfig.General.ApiSecret != "" {
			apiSecret = siteConfig.General.ApiSecret
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), ctrTrackerForwardTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiUrl+"v1/"+string(uriCtrTrackerEvent), bytes.NewReader(body))
	if err != nil {
		ctrTrackerForwardLog(err)
		return CtrTrackerForwardRetry
	}
	// Миньон принимает и "Bearer <secret>", и голый секрет (OptionalAuthMiddleware
	// срезает префикс); здесь явный Bearer.
	if !strings.HasPrefix(apiSecret, "Bearer ") {
		apiSecret = "Bearer " + apiSecret
	}
	req.Header.Set("Authorization", apiSecret)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Totaltube Frontend/1.0 (+https://totaltraffictrader.com/)")
	if siteConfig != nil {
		req.Header.Set("Totaltube-Site", siteConfig.Hostname)
	}
	resp, err := ctrTrackerForwardClient.Do(req)
	if err != nil {
		ctrTrackerForwardLog(err)
		return CtrTrackerForwardRetry
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		// Миньон старой версии отвечает на ошибку 200 с success:false —
		// это тоже отказ, а не успех.
		// stop — миньон не взял страницу в учёт (память токенов, доля сайта,
		// предел адреса) и не возьмёт: для браузера это тот же отказ, скрипт
		// на него замолкает и больше не шлёт пачки впустую.
		var r struct {
			Success bool `json:"success"`
			Stop    bool `json:"stop"`
		}
		if json.Unmarshal(respBody, &r) == nil && (!r.Success || r.Stop) {
			return CtrTrackerForwardRejected
		}
		return CtrTrackerForwardOk
	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		return CtrTrackerForwardRejected
	}
	ctrTrackerForwardLog("status", resp.StatusCode)
	return CtrTrackerForwardRetry
}
