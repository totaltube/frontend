package watcher

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/rjeczalik/notify"
)

type callbackInfo struct {
	path     string
	callback func(path string)
}

var (
	callbacks      = make([]callbackInfo, 0)
	callbacksMutex sync.RWMutex
	globalNotify   = make(chan notify.EventInfo, 1000)
	once           sync.Once
)

// Watch registers a path to be watched.
// It uses a global channel to receive events, thus avoiding one goroutine per watcher.
func Watch(path string, callback func(path string)) {
	// Convert to absolute path for consistent matching with notify events
	absPath, err := filepath.Abs(path)
	if err != nil {
		log.Printf("watcher: failed to get absolute path for %s: %v", path, err)
		return
	}
	path = absPath

	once.Do(func() {
		go func() {
			for {
				ei := <-globalNotify
				if ei == nil {
					return
				}
				eventPath := ei.Path()
				event := ei.Event()

				// DEBUG
				// log.Printf("watcher event: %v on %s", event, eventPath)

				// Collect callbacks to dispatch and cleanup under lock, then dispatch outside lock
				var toDispatch []func()

				callbacksMutex.Lock()

				// 1. Check for removal of watched roots
				if event == notify.Remove || event == notify.Rename {
					newCallbacks := callbacks[:0]
					for _, cb := range callbacks {
						if cb.path == eventPath {
							log.Printf("watcher: path %s matched remove/rename event, stopping watch", cb.path)
							continue // Drop this callback
						}
						newCallbacks = append(newCallbacks, cb)
					}
					callbacks = newCallbacks
				}

				// 2. Collect matching callbacks for dispatch
				for _, cb := range callbacks {
					if strings.HasPrefix(eventPath, cb.path) {
						// Capture cb.callback and eventPath for the goroutine
						c := cb.callback
						p := eventPath
						toDispatch = append(toDispatch, func() {
							defer func() {
								if r := recover(); r != nil {
									log.Printf("Recovered from watcher callback panic: %v", r)
								}
							}()
							c(p)
						})
					}
				}
				callbacksMutex.Unlock()

				// 3. Dispatch outside of lock to prevent deadlock if callback calls Watch()
				for _, f := range toDispatch {
					go f()
				}
			}
		}()
	})

	callbacksMutex.Lock()
	defer callbacksMutex.Unlock()

	// Deduplication: Don't add if already watching exact same path
	for _, cb := range callbacks {
		if cb.path == path {
			// Already watching
			return
		}
	}

	callbacks = append(callbacks, callbackInfo{
		path:     path,
		callback: callback,
	})

	// Register with notify.
	// We watch "..." for recursive.
	if err := notify.Watch(filepath.Join(path, "..."), globalNotify, notify.All); err != nil {
		if os.IsNotExist(err) {
			log.Printf("watcher: path %s does not exist, skipping watch", path)
			// Ensure we don't leave a zombie callback if notify failed immediately (though we appended it above).
			// We should remove it.
			callbacks = callbacks[:len(callbacks)-1]
			return
		}
		log.Printf("watcher: error watching %s: %v", path, err)
		// If error (other than NotExist), should we keep the callback?
		// Probably not, if watch failed.
		callbacks = callbacks[:len(callbacks)-1]
	}
}
