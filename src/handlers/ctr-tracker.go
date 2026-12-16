package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/site"
	"sersh.com/totaltube/frontend/types"
)

// CTR-трекер (этап 1): реальные показы и клики тумб.
//
// POST — пачка показов и кликов от скрипта (обычный запрос или маячок).
// Токен страницы выдаётся только в HTML; публичной выдачи токена нет, и этот
// адрес токенов не выдаёт и не меняет: просроченный токен — это 400.
//
// Фронт сам проверяет подпись токена (тем же секретом, что и миньон), чтобы не
// гонять в миньон мусор. Миньон считает статистику. Секрет в браузер не
// попадает.

const (
	ctrTrackerMaxBody   = 128 * 1024
	ctrTrackerMaxEvents = 400
)

// CtrTrackerScript отдаёт скрипт трекера с адреса из [routes].ctr_script.
var CtrTrackerScript = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(site.CtrTrackerScriptBytes())
})

// ctrTrackerRequest — тело запроса. Прочие поля (например, refresh от старого
// скрипта из кэша браузера) игнорируются.
type ctrTrackerRequest struct {
	Token  string            `json:"token"`
	Events []json.RawMessage `json:"events"`
}

// CtrTrackerApi принимает пачку событий (только POST).
var CtrTrackerApi = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		ctrTrackerReply(w, http.StatusMethodNotAllowed, `{"success":false}`)
		return
	}
	config := r.Context().Value(types.ContextKeyConfig).(*types.Config)
	if internal.IsBot(r.Header.Get("User-Agent")) {
		// Ботам статистику не портим, но и ошибку не показываем.
		ctrTrackerReply(w, http.StatusOK, `{"success":true}`)
		return
	}
	body, err := readCtrTrackerBody(w, r)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			ctrTrackerReply(w, http.StatusRequestEntityTooLarge, `{"success":false}`)
			return
		}
		ctrTrackerReply(w, http.StatusBadRequest, `{"success":false}`)
		return
	}
	var req ctrTrackerRequest
	if err = json.Unmarshal(body, &req); err != nil || len(req.Events) > ctrTrackerMaxEvents {
		ctrTrackerReply(w, http.StatusBadRequest, `{"success":false}`)
		return
	}
	if !site.CtrTrackerCheckToken(config, req.Token) {
		ctrTrackerReply(w, http.StatusBadRequest, `{"success":false}`)
		return
	}
	if len(req.Events) == 0 {
		ctrTrackerReply(w, http.StatusOK, `{"success":true}`)
		return
	}
	// Тело уходит в миньон байт в байт: формат событий проверяет он.
	switch api.CtrTrackerEvents(config, body) {
	case api.CtrTrackerForwardOk:
		ctrTrackerReply(w, http.StatusOK, `{"success":true}`)
	case api.CtrTrackerForwardRejected:
		ctrTrackerReply(w, http.StatusBadRequest, `{"success":false}`)
	default:
		ctrTrackerReply(w, http.StatusServiceUnavailable, `{"success":false}`)
	}
})

func readCtrTrackerBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, ctrTrackerMaxBody)
	defer r.Body.Close()
	return io.ReadAll(r.Body)
}

func ctrTrackerReply(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}
