package site

import (
	"log"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/internal/watcher"
)

func WatchJS(path string, configPath string) {
	var rebuildTimeout = time.Millisecond * 1500
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		rebuildTimeout = time.Millisecond * 100
	}

	var mu sync.Mutex
	var lastChange time.Time

	watcher.Watch(path, func(p string) {
		if filepath.Base(p) == "node_modules" {
			return
		}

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
				// Prevent double triggering
				lastChange = time.Now()

				log.Println(changedPath, "changed. Rebuilding js...")
				err := RebuildJS(path, internal.GetConfig(configPath, api.UpdateConfigRetry))
				if err != nil {
					log.Println(err)
				}
				log.Println("done rebuilding js.")
			}
		}()
	})
}
