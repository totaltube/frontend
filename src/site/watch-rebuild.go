package site

import (
	"log"
	"runtime"
	"sync"
	"time"
)

// assetRebuildRetryDelays are pauses between attempts after a failed asset rebuild.
var assetRebuildRetryDelays = []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute}

// assetRebuilder debounces file change events and retries failed rebuilds.
type assetRebuilder struct {
	kind    string
	timeout time.Duration
	rebuild func() error

	mu  sync.Mutex
	gen uint64
}

func newAssetRebuilder(kind string, rebuild func() error) *assetRebuilder {
	timeout := time.Millisecond * 1500
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		timeout = time.Millisecond * 100
	}
	return &assetRebuilder{kind: kind, timeout: timeout, rebuild: rebuild}
}

func (r *assetRebuilder) isCurrent(gen uint64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.gen == gen
}

// changed schedules a rebuild; only the last change in a quiet window rebuilds.
// A newer change cancels pending retries because it schedules its own rebuild.
func (r *assetRebuilder) changed(changedPath string) {
	r.mu.Lock()
	r.gen++
	gen := r.gen
	r.mu.Unlock()

	go func() {
		time.Sleep(r.timeout)
		for attempt := 0; ; attempt++ {
			if !r.isCurrent(gen) {
				return
			}
			log.Println(changedPath, "changed. Rebuilding", r.kind+"...")
			started := time.Now()
			err := r.rebuild()
			if err == nil {
				log.Println("done rebuilding", r.kind, "in", time.Since(started).Truncate(time.Millisecond))
				return
			}
			log.Println("Error rebuilding", r.kind+":", err)
			if attempt >= len(assetRebuildRetryDelays) {
				log.Println("giving up rebuilding", r.kind, "for", changedPath, "after", attempt+1, "attempts; previous output is kept")
				return
			}
			time.Sleep(assetRebuildRetryDelays[attempt])
		}
	}()
}
