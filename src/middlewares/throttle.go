package middlewares

import (
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type Priority int

const (
	PriorityNormal Priority = 0
	PriorityLow    Priority = 1
	PriorityBot    Priority = 2
)

// slotReq represents a queued request waiting for a processing slot.
// state: 0=pending, 1=dispatched, 2=cancelled (timeout/disconnect)
type slotReq struct {
	state    atomic.Int32
	ready    chan struct{}
	queuedAt time.Time
}

type ThrottleStats struct {
	Active                int64
	PendingNormal         int64
	PendingLow            int64
	BotRejected           uint64
	NormalBacklogRejected uint64
	LowBacklogRejected    uint64
	NormalTimeouts        uint64
	LowTimeouts           uint64
	ClientCancelled       uint64
	OldestPendingMs       int64
	LastRejectReason      string
}

var throttleActive atomic.Int64
var throttlePendingNormal atomic.Int64
var throttlePendingLow atomic.Int64
var throttleBotRejected atomic.Uint64
var throttleNormalBacklogRejected atomic.Uint64
var throttleLowBacklogRejected atomic.Uint64
var throttleNormalTimeouts atomic.Uint64
var throttleLowTimeouts atomic.Uint64
var throttleClientCancelled atomic.Uint64
var throttleOldestPendingMs atomic.Int64
var throttleLastRejectReason atomic.Value

func ThrottleStatsSnapshot() ThrottleStats {
	return ThrottleStats{
		Active:                throttleActive.Load(),
		PendingNormal:         throttlePendingNormal.Load(),
		PendingLow:            throttlePendingLow.Load(),
		BotRejected:           throttleBotRejected.Load(),
		NormalBacklogRejected: throttleNormalBacklogRejected.Load(),
		LowBacklogRejected:    throttleLowBacklogRejected.Load(),
		NormalTimeouts:        throttleNormalTimeouts.Load(),
		LowTimeouts:           throttleLowTimeouts.Load(),
		ClientCancelled:       throttleClientCancelled.Load(),
		OldestPendingMs:       throttleOldestPendingMs.Load(),
		LastRejectReason:      lastRejectReason(),
	}
}

func markRejectReason(reason string) {
	throttleLastRejectReason.Store(reason)
}

func lastRejectReason() string {
	if reason, ok := throttleLastRejectReason.Load().(string); ok {
		return reason
	}
	return ""
}

// ThrottleWithPriority limits concurrent requests with 3 priority levels.
// When all slots are occupied:
//   - bots get 429 immediately (with Retry-After)
//   - normal users wait without a backlog limit or timeout until a slot is
//     available or their request context is cancelled
//   - frequent users queue in lowBacklog, and get 503 if it is full or they
//     wait longer than lowTimeout
//
// Pending queues are drained strictly by priority: normal before low.
func ThrottleWithPriority(
	limit int,
	normalBacklog, lowBacklog int,
	normalTimeout, lowTimeout time.Duration,
	botRetryAfter, lowRetryAfter, normalRetryAfter int,
	getPriority func(*http.Request) Priority,
) func(http.Handler) http.Handler {
	// Retained for configuration and call-site compatibility. Ordinary users
	// deliberately have neither a queue limit nor an overload timeout.
	_ = normalBacklog
	_ = normalTimeout
	_ = normalRetryAfter

	var (
		mu            sync.Mutex
		active        int
		pendingNormal []*slotReq
		pendingLow    []*slotReq
	)
	updateGaugesLocked := func() {
		throttleActive.Store(int64(active))
		throttlePendingNormal.Store(int64(len(pendingNormal)))
		throttlePendingLow.Store(int64(len(pendingLow)))

		var oldest time.Time
		for _, req := range pendingNormal {
			if req.state.Load() == 2 {
				continue
			}
			if oldest.IsZero() || req.queuedAt.Before(oldest) {
				oldest = req.queuedAt
			}
		}
		for _, req := range pendingLow {
			if req.state.Load() == 2 {
				continue
			}
			if oldest.IsZero() || req.queuedAt.Before(oldest) {
				oldest = req.queuedAt
			}
		}
		if oldest.IsZero() {
			throttleOldestPendingMs.Store(0)
		} else {
			throttleOldestPendingMs.Store(time.Since(oldest).Milliseconds())
		}
	}
	removePendingLocked := func(target *slotReq, priority Priority) {
		if priority == PriorityNormal {
			for i, req := range pendingNormal {
				if req == target {
					pendingNormal = append(pendingNormal[:i], pendingNormal[i+1:]...)
					break
				}
			}
		} else {
			for i, req := range pendingLow {
				if req == target {
					pendingLow = append(pendingLow[:i], pendingLow[i+1:]...)
					break
				}
			}
		}
		updateGaugesLocked()
	}

	// dispatch hands free slots to the highest-priority pending request.
	dispatch := func() {
		mu.Lock()
		defer func() {
			updateGaugesLocked()
			mu.Unlock()
		}()
		for active < limit {
			var req *slotReq
			// Normal priority first — skip cancelled from front
			for len(pendingNormal) > 0 {
				req = pendingNormal[0]
				pendingNormal = pendingNormal[1:]
				if req.state.Load() != 2 {
					break
				}
				req = nil
			}
			// Low priority if no normal pending
			if req == nil {
				for len(pendingLow) > 0 {
					req = pendingLow[0]
					pendingLow = pendingLow[1:]
					if req.state.Load() != 2 {
						break
					}
					req = nil
				}
			}
			if req == nil {
				return
			}
			if req.state.CompareAndSwap(0, 1) {
				active++
				close(req.ready)
			}
			// CAS failed → was cancelled, loop continues to next
		}
	}

	releaseSlot := func() {
		mu.Lock()
		active--
		updateGaugesLocked()
		mu.Unlock()
		dispatch()
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := getPriority(r)

			// Fast path: grab a slot without queueing
			mu.Lock()
			if active < limit {
				active++
				updateGaugesLocked()
				mu.Unlock()
				defer releaseSlot()
				next.ServeHTTP(w, r)
				return
			}
			mu.Unlock()

			// No slot — bots get 429 immediately
			if p == PriorityBot {
				throttleBotRejected.Add(1)
				markRejectReason("bot_no_slot")
				w.Header().Set("Retry-After", strconv.Itoa(botRetryAfter))
				http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
				return
			}

			// Normal/Low: enter the backlog queue. Normal traffic waits without
			// capacity or time limits; only frequent (low-priority) traffic is
			// rejected when its bounded queue is full.
			req := &slotReq{ready: make(chan struct{}), queuedAt: time.Now()}

			mu.Lock()
			if p == PriorityNormal {
				pendingNormal = append(pendingNormal, req)
			} else { // PriorityLow
				if len(pendingLow) >= lowBacklog {
					throttleLowBacklogRejected.Add(1)
					markRejectReason("low_backlog_full")
					mu.Unlock()
					w.Header().Set("Retry-After", strconv.Itoa(lowRetryAfter))
					http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
					return
				}
				pendingLow = append(pendingLow, req)
			}
			updateGaugesLocked()
			mu.Unlock()

			// A slot may have freed while we were locking — try dispatch
			dispatch()

			if p == PriorityNormal {
				select {
				case <-req.ready:
					defer releaseSlot()
					next.ServeHTTP(w, r)
				case <-r.Context().Done():
					if req.state.CompareAndSwap(0, 2) {
						mu.Lock()
						removePendingLocked(req, p)
						mu.Unlock()
						throttleClientCancelled.Add(1)
					} else if req.state.Load() == 1 {
						defer releaseSlot()
						next.ServeHTTP(w, r)
					}
				}
				return
			}

			timer := time.NewTimer(lowTimeout)
			defer timer.Stop()

			select {
			case <-req.ready:
				defer releaseSlot()
				next.ServeHTTP(w, r)
			case <-timer.C:
				if req.state.CompareAndSwap(0, 2) {
					mu.Lock()
					removePendingLocked(req, p)
					mu.Unlock()
					if p == PriorityNormal {
						throttleNormalTimeouts.Add(1)
					} else {
						throttleLowTimeouts.Add(1)
					}
					// Still pending — timed out
					http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
				} else {
					// Was dispatched but timeout also fired — serve to release slot
					defer releaseSlot()
					next.ServeHTTP(w, r)
				}
			case <-r.Context().Done():
				if req.state.CompareAndSwap(0, 2) {
					mu.Lock()
					removePendingLocked(req, p)
					mu.Unlock()
					throttleClientCancelled.Add(1)
					// Client disconnected while pending
				} else if req.state.Load() == 1 {
					// Was dispatched, but client is gone — release slot without doing work.
					releaseSlot()
				}
			}
		})
	}
}
