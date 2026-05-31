package middlewares

import (
	"net/http"
	"time"

	"sersh.com/totaltube/frontend/internal"
)

// ThrottleWithBotProtection limits concurrent requests. When all slots are occupied,
// bots (detected by User-Agent via internal.IsBot) immediately receive 429 with Retry-After: 60.
// Non-bot requests are queued up to backlogLimit and wait up to backlogTimeout before receiving 503.
func ThrottleWithBotProtection(limit, backlogLimit int, backlogTimeout time.Duration) func(http.Handler) http.Handler {
	sem := make(chan struct{}, limit)
	backlog := make(chan struct{}, backlogLimit)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Try to get a processing slot immediately (non-blocking)
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
				next.ServeHTTP(w, r)
				return
			default:
			}

			// No slot available — check UA
			if internal.IsBot(r.UserAgent()) {
				w.Header().Set("Retry-After", "60")
				http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
				return
			}

			// Non-bot: try to enter backlog queue
			select {
			case backlog <- struct{}{}:
			default:
				// Backlog also full
				http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
				return
			}

			// Wait for a processing slot or timeout
			timer := time.NewTimer(backlogTimeout)
			defer timer.Stop()

			select {
			case sem <- struct{}{}:
				<-backlog
				defer func() { <-sem }()
				next.ServeHTTP(w, r)
			case <-timer.C:
				<-backlog
				http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			case <-r.Context().Done():
				<-backlog
			}
		})
	}
}
