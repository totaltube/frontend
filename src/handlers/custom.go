package handlers

import (
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/middlewares"
	"sersh.com/totaltube/frontend/types"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/render"

	"sersh.com/totaltube/frontend/helpers"
	"sersh.com/totaltube/frontend/site"
)

var Custom = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	path := r.Context().Value(types.ContextKeyPath).(string)
	config := r.Context().Value(types.ContextKeyConfig).(*types.Config)
	nocache, _ := strconv.ParseBool(r.URL.Query().Get(config.Params.Nocache))
	hostName := r.Context().Value(types.ContextKeyHostName).(string)
	templateName := r.Context().Value(types.ContextKeyCustomTemplateName).(string)
	page, _ := strconv.ParseInt(helpers.FirstNotEmpty(chi.URLParam(r, "page"), r.URL.Query().Get(config.Params.Page), "1"), 10, 16)
	if page <= 0 {
		page = 1
	}
	customContext := generateCustomContext(w, r, "custom/"+templateName)
	customContext["page"] = page
	parsed, err := site.ParseCustomTemplate(templateName, path, config, customContext, nocache, w, r)
	if err != nil {
		if err1, ok := err.(site.ErrSendResponse); ok {
			if err1.Headers != nil {
				for key := range err1.Headers {
					w.Header().Set(key, err1.Headers.Get(key))
				}
			}
			if err1.ProxyURL != "" {
				proxyReq, proxyErr := http.NewRequestWithContext(r.Context(), http.MethodGet, err1.ProxyURL, nil)
				if proxyErr != nil {
					log.Println(hostName, "proxy request build error:", proxyErr)
					Output500(w, r, proxyErr)
					return
				}
				// Forward select request headers to upstream
				for _, hdr := range []string{"User-Agent", "Accept", "Accept-Language", "Cookie"} {
					if val := r.Header.Get(hdr); val != "" {
						proxyReq.Header.Set(hdr, val)
					}
				}
				// Merge extra headers from JS (if any)
				for key := range err1.Headers {
					proxyReq.Header.Set(key, err1.Headers.Get(key))
				}
				proxyResp, proxyErr := http.DefaultClient.Do(proxyReq)
				if proxyErr != nil {
					log.Println(hostName, "proxy error:", proxyErr)
					Output500(w, r, proxyErr)
					return
				}
				defer proxyResp.Body.Close()
				hopByHop := map[string]bool{
					"Transfer-Encoding":   true,
					"Connection":          true,
					"Keep-Alive":          true,
					"Trailer":             true,
					"Te":                  true,
					"Upgrade":             true,
					"Proxy-Authorization": true,
					"Proxy-Authenticate":  true,
				}
				for key := range proxyResp.Header {
					if !hopByHop[key] {
						w.Header().Set(key, proxyResp.Header.Get(key))
					}
				}
				w.WriteHeader(proxyResp.StatusCode)
				_, _ = io.Copy(w, proxyResp.Body)
				if internal.Config.General.EnableAccessLog {
					log.Println(hostName, "proxy", proxyResp.StatusCode, err1.ProxyURL)
				}
				return
			}
			if err1.Redirect != "" {
				if err1.Code != 301 {
					err1.Code = 302
				}
				http.Redirect(w, r, err1.Redirect, err1.Code)
				if internal.Config.General.EnableAccessLog {
					log.Println(hostName, err1.Code, err1.Redirect)
				}
				return
			}
			if err1.JSON != nil {
				render.JSON(w, r, err1.JSON)
				return
			}
			if err1.Data != nil {
				if err1.Code != 0 {
					w.WriteHeader(err1.Code)
				}
				_, _ = w.Write(err1.Data)
				return
			}
			if err1.Text != "" {
				if err1.Code != 0 {
					w.WriteHeader(err1.Code)
				}
				render.HTML(w, r, err1.Text)
				return
			}
		}
		if strings.Contains(err.Error(), "not found") {
			log.Println(hostName, err)
			Output404(w, r, err.Error())
			return
		}
		if err.Error() == "custom response" {
			return
		}
		log.Println(hostName, err)
		Output500(w, r, err)
		return
	}
	if middlewares.HeadersSent(w) {
		return
	}
	render.HTML(w, r, string(parsed))
})
