package site

import (
	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/internal/watcher"
)

func WatchScss(path string, configPath string) {
	rebuilder := newAssetRebuilder("scss", func() error {
		return RebuildSCSS(path, internal.GetConfig(configPath, api.UpdateConfigRetry))
	})
	watcher.Watch(path, rebuilder.changed)
}
