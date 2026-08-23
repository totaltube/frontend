package handlers

import (
	"net/http"

	"sersh.com/totaltube/frontend/middlewares"
	"sersh.com/totaltube/frontend/site"
	"sersh.com/totaltube/frontend/types"
)

// PreHookMiddleware runs extensions/prehook-*.js matching routeName before the
// inner handler. A hook that returns a body, redirect, JSON or custom_send
// short-circuits the request; returning nothing falls through to the handler.
func PreHookMiddleware(routeName string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if middlewares.HeadersSent(w) {
				next.ServeHTTP(w, r)
				return
			}
			path, _ := r.Context().Value(types.ContextKeyPath).(string)
			config, _ := r.Context().Value(types.ContextKeyConfig).(*types.Config)
			if path == "" || config == nil {
				next.ServeHTTP(w, r)
				return
			}
			customContext := generateCustomContext(w, r, "prehook/"+routeName)
			if resp, handled := site.RunPreHooks(w, r, routeName, path, config, customContext); handled {
				writeSendResponse(w, r, resp)
				return
			}
			// redirect_to() writes immediately; do not let the handler double-write.
			if middlewares.HeadersSent(w) {
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
