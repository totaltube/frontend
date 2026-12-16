package site

import (
	"path/filepath"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/internal/watcher"
)

func WatchJS(path string, configPath string) {
	rebuilder := newAssetRebuilder("js", func() error {
		return RebuildJS(path, internal.GetConfig(configPath, api.UpdateConfigRetry))
	})
	watcher.Watch(path, func(p string) {
		if filepath.Base(p) == "node_modules" {
			return
		}
		rebuilder.changed(p)
	})
}
