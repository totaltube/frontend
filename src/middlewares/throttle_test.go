package middlewares

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestThrottleLowBacklogOverflowUses503(t *testing.T) {
	started := make(chan struct{})
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	defer release()

	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-releaseCh
		w.WriteHeader(http.StatusOK)
	})
	wrapped := ThrottleWithPriority(
		1,
		0, 0,
		time.Second, time.Second,
		60, 10, 5,
		func(*http.Request) Priority { return PriorityLow },
	)(handler)

	done := make(chan struct{})
	go func() {
		defer close(done)
		wrapped.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("first request did not acquire the only slot")
	}

	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("low-priority backlog overflow = %d, want 503", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "10" {
		t.Fatalf("Retry-After = %q, want 10", got)
	}

	release()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("first request did not finish after release")
	}
}

func TestThrottleBotStillGets429WhenNoSlot(t *testing.T) {
	started := make(chan struct{})
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	defer release()

	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-releaseCh
		w.WriteHeader(http.StatusOK)
	})
	throttle := ThrottleWithPriority(
		1,
		0, 0,
		time.Second, time.Second,
		60, 10, 5,
		func(*http.Request) Priority { return PriorityBot },
	)
	wrapped := throttle(handler)

	done := make(chan struct{})
	go func() {
		defer close(done)
		wrapped.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("first request did not acquire the only slot")
	}

	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("bot overflow status = %d, want 429", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "60" {
		t.Fatalf("bot Retry-After = %q, want 60", got)
	}

	release()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("first request did not finish after release")
	}
}

func TestThrottleNormalWaitsPastConfiguredLimits(t *testing.T) {
	started := make(chan struct{})
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	defer release()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hold" {
			close(started)
			<-releaseCh
		}
		w.WriteHeader(http.StatusNoContent)
	})
	wrapped := ThrottleWithPriority(
		1,
		0, 0,
		5*time.Millisecond, 5*time.Millisecond,
		60, 10, 5,
		func(*http.Request) Priority { return PriorityNormal },
	)(handler)

	holdDone := make(chan struct{})
	go func() {
		defer close(holdDone)
		wrapped.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/hold", nil))
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("first request did not acquire the only slot")
	}

	queuedRec := httptest.NewRecorder()
	queuedDone := make(chan struct{})
	go func() {
		defer close(queuedDone)
		wrapped.ServeHTTP(queuedRec, httptest.NewRequest(http.MethodGet, "/queued", nil))
	}()
	deadline := time.Now().Add(time.Second)
	for ThrottleStatsSnapshot().PendingNormal != 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if ThrottleStatsSnapshot().PendingNormal != 1 {
		release()
		t.Fatal("second request did not enter the normal backlog")
	}
	// Configured normal backlog is zero and timeout is 5ms. Neither limit may
	// reject an ordinary user, so the request must still be waiting.
	select {
	case <-queuedDone:
		release()
		t.Fatalf("normal request completed before a slot was released with status %d", queuedRec.Code)
	case <-time.After(25 * time.Millisecond):
	}

	release()
	select {
	case <-holdDone:
	case <-time.After(time.Second):
		t.Fatal("first request did not finish after release")
	}
	select {
	case <-queuedDone:
	case <-time.After(time.Second):
		t.Fatal("queued request did not run after slot release")
	}
	if queuedRec.Code != http.StatusNoContent {
		t.Fatalf("queued request status = %d, want 204", queuedRec.Code)
	}
}

func TestThrottleLowTimeoutUses503(t *testing.T) {
	started := make(chan struct{})
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	defer release()

	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-releaseCh
		w.WriteHeader(http.StatusOK)
	})
	wrapped := ThrottleWithPriority(
		1,
		1, 1,
		25*time.Millisecond, 25*time.Millisecond,
		60, 10, 5,
		func(*http.Request) Priority { return PriorityLow },
	)(handler)

	holdDone := make(chan struct{})
	go func() {
		defer close(holdDone)
		wrapped.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("first request did not acquire the only slot")
	}

	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("low-priority queue timeout = %d, want 503", rec.Code)
	}

	release()
	select {
	case <-holdDone:
	case <-time.After(time.Second):
		t.Fatal("first request did not finish after release")
	}
}
