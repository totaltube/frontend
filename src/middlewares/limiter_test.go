package middlewares

import (
	"sync"
	"testing"
)

func TestInflightLimiterTryAcquire(t *testing.T) {
	l := NewInflightLimiter(2)
	if !l.TryAcquire() || !l.TryAcquire() {
		t.Fatal("two acquires must succeed")
	}
	if l.TryAcquire() {
		t.Fatal("third acquire must fail")
	}
	if l.Active() != 2 {
		t.Fatalf("active = %d, want 2", l.Active())
	}
	l.Release()
	if !l.TryAcquire() {
		t.Fatal("slot must be reusable after release")
	}
	l.Release()
	l.Release()
	if l.Active() != 0 {
		t.Fatalf("active = %d, want 0", l.Active())
	}
	// Release without acquire is a no-op (must not underflow).
	l.Release()
	if l.Active() != 0 {
		t.Fatalf("active = %d after extra release, want 0", l.Active())
	}
}

func TestInflightLimiterRejectedCounter(t *testing.T) {
	l := NewInflightLimiter(1)
	l.TryAcquire()
	l.TryAcquire()
	l.TryAcquire()
	if l.Rejected() != 2 {
		t.Fatalf("rejected = %d, want 2", l.Rejected())
	}
	l.Release()
	if !l.TryAcquire() {
		t.Fatal("acquire after release must succeed")
	}
}

func TestInflightLimiterZeroLimitUnlimited(t *testing.T) {
	l := NewInflightLimiter(0)
	for i := 0; i < 100; i++ {
		if !l.TryAcquire() {
			t.Fatal("limit 0 must be unlimited")
		}
	}
	for i := 0; i < 100; i++ {
		l.Release()
	}
	if l.Active() != 0 {
		t.Fatalf("active = %d, want 0", l.Active())
	}
}

func TestInflightLimiterNegativeLimitClamped(t *testing.T) {
	l := NewInflightLimiter(-5)
	if l.limit != 0 {
		t.Fatalf("negative limit must clamp to unlimited, got %d", l.limit)
	}
}

func TestInflightLimiterConcurrent(t *testing.T) {
	l := NewInflightLimiter(4)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				if l.TryAcquire() {
					if l.Active() > 4 {
						t.Error("active exceeded limit")
					}
					l.Release()
				}
			}
		}()
	}
	wg.Wait()
	if l.Active() != 0 {
		t.Fatalf("active = %d after concurrent use, want 0", l.Active())
	}
}
