package site

import (
	"log"
	"runtime"
	"sync"
	"time"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/internal/watcher"
)

func WatchScss(path string, configPath string) {
	var rebuildTimeout = time.Millisecond * 1500
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		rebuildTimeout = time.Millisecond * 100
	}

	var mu sync.Mutex
	var lastChange time.Time

	watcher.Watch(path, func(p string) {
		mu.Lock()
		lastChange = time.Now()
		mu.Unlock()

		// Capture `p` for the goroutine to avoid closure issues
		changedPath := p
		go func() {
			time.Sleep(rebuildTimeout)
			mu.Lock()
			defer mu.Unlock()
			if !lastChange.After(time.Now().Add(-rebuildTimeout)) {
				lastChange = time.Now()

				log.Println(changedPath, "changed. Rebuilding scss...")
				started := time.Now()
				err := RebuildSCSS(path, internal.GetConfig(configPath, api.UpdateConfigRetry))
				if err != nil {
					log.Println("Error rebuilding scss:", err)
				}
				log.Println("done rebuilding scss in", time.Since(started).Truncate(time.Millisecond))
			}
		}()
	})
}
