package middlewares

import (
	"context"
	"log"
	"net/http"
	"time"
)

func Timeout(timeout time.Duration) func(next http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		fn := func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), timeout)
			defer cancel()
			hcw := &headerCheckWriter{ResponseWriter: w}
			next.ServeHTTP(hcw, r.WithContext(ctx))
			if ctx.Err() == context.DeadlineExceeded {
				log.Println("timeout requesting", r.URL.String())
				if !hcw.headersSent {
					w.WriteHeader(http.StatusGatewayTimeout)
				}
			}
		}
		return http.HandlerFunc(fn)
	}
}

