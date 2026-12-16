package site

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/flosch/pongo2/v6"

	"sersh.com/totaltube/frontend/geoip"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

// addRouteScriptFunctions injects the per-request helpers used by custom-route
// and prehook scripts: cookies/headers/ip, trade_gate, require_pow, country,
// set_cookie, add_header, redirect_to and custom_send (return-value form).
func addRouteScriptFunctions(ctx pongo2.Context, w http.ResponseWriter, r *http.Request) {
	ctx["set_cookie"] = func(name string, value any, expire any) {
		var expires = time.Now().Add(time.Minute * 60)
		if e, ok := expire.(time.Time); ok {
			expires = e
		}
		if e, ok := expire.(time.Duration); ok {
			expires = time.Now().Add(e)
		}
		if e, ok := expire.(int64); ok {
			expires = time.Now().Add(time.Hour * 24 * time.Duration(e))
		}
		if e, ok := expire.(int); ok {
			expires = time.Now().Add(time.Hour * 24 * time.Duration(e))
		}
		http.SetCookie(w, &http.Cookie{
			Path:    "/",
			Name:    name,
			Value:   fmt.Sprintf("%v", value),
			Expires: expires,
		})
	}
	headers := make(map[string]string)
	for k := range r.Header {
		headers[k] = r.Header.Get(k)
	}
	cookies := make(map[string]string)
	for _, cookie := range r.Cookies() {
		cookies[cookie.Name] = cookie.Value
	}
	ctx["cookies"] = cookies
	ctx["headers"] = headers
	ip, _ := r.Context().Value(types.ContextKeyIp).(string)
	ctx["ip"] = ip
	if config, ok := r.Context().Value(types.ContextKeyConfig).(*types.Config); ok && config != nil {
		addTradeGateFunction(ctx, config, ip)
	}
	addPowGateFunction(ctx, w, r, ip)
	// Трекер CTR на кастомных страницах: у них свой путь отдачи, без
	// addDynamicFunctions.
	ctx["ctr_tracker"] = CtrTrackerTag(ctx, ip)

	ctx["country"] = func() string {
		country, _ := geoip.Country(net.ParseIP(ip))
		return country
	}
	ctx["country_group"] = func() types.CountryGroup {
		return internal.RequestCountryGroup(r)
	}
	ctx["add_header"] = func(name, value string) {
		h, _ := ctx["_headers"].(http.Header)
		if h == nil {
			h = make(http.Header)
		}
		h.Add(name, value)
		ctx["_headers"] = h
	}
	ctx["redirect_to"] = func(params ...any) {
		if len(params) == 0 {
			return
		}
		url := fmt.Sprintf("%v", params[0])
		code := http.StatusFound
		if len(params) >= 2 {
			code1, _ := strconv.ParseInt(fmt.Sprintf("%v", params[1]), 10, 32)
			code = int(code1)
			if code < 300 || code > 399 {
				code = http.StatusFound
			}
		}
		http.Redirect(w, r, url, code)
		if internal.Config != nil && internal.Config.General.EnableAccessLog {
			log.Println("Redirected ", code, url)
		}
	}
	ctx["custom_send"] = func(params ...any) customSendRet {
		if len(params) == 0 {
			return customSendRet{code: http.StatusOK, data: []byte("")}
		}
		var data []byte
		code := http.StatusOK
		headers := make(map[string]string)
		if data1, ok := params[0].([]byte); ok {
			data = data1
		} else {
			data = fmt.Appendf(nil, "%v", params[0])
		}
		for i := 1; i+1 < len(params); i += 2 {
			k := fmt.Sprintf("%v", params[i])
			v := fmt.Sprintf("%v", params[i+1])
			if k == "status" {
				code1, _ := strconv.ParseInt(v, 10, 32)
				code = int(code1)
				continue
			}
			headers[k] = v
		}
		var h http.Header
		if len(headers) > 0 {
			h = make(http.Header)
			for k, v := range headers {
				h.Set(k, v)
			}
		}
		return customSendRet{data: data, headers: h, code: code}
	}
}
