package handlers

import (
	"io"
	"log"
	"net/http"

	"github.com/go-chi/render"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/site"
	"sersh.com/totaltube/frontend/types"
)

// writeSendResponse applies a custom-route / prehook ErrSendResponse to the
// writer. Headers are copied first so Set-Cookie from require_pow survives.
func writeSendResponse(w http.ResponseWriter, r *http.Request, err1 site.ErrSendResponse) {
	hostName, _ := r.Context().Value(types.ContextKeyHostName).(string)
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
		for _, hdr := range []string{"User-Agent", "Accept", "Accept-Language", "Cookie"} {
			if val := r.Header.Get(hdr); val != "" {
				proxyReq.Header.Set(hdr, val)
			}
		}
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
		if internal.Config != nil && internal.Config.General.EnableAccessLog {
			log.Println(hostName, "proxy", proxyResp.StatusCode, err1.ProxyURL)
		}
		return
	}
	if err1.Redirect != "" {
		if err1.Code != 301 {
			err1.Code = 302
		}
		http.Redirect(w, r, err1.Redirect, err1.Code)
		if internal.Config != nil && internal.Config.General.EnableAccessLog {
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
	}
}
