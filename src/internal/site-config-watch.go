package internal

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"sersh.com/totaltube/frontend/internal/watcher"
	"sersh.com/totaltube/frontend/types"

	"github.com/BurntSushi/toml"
)

var configsMap = make(map[string]*types.Config)
var configsMutex sync.RWMutex

var configReloadHook func(configPath string, cfg *types.Config)
var configReloadHookMu sync.RWMutex

// SetConfigReloadHook sets a callback fired after a watched site config has been
// successfully reloaded and stored in configsMap.
func SetConfigReloadHook(hook func(configPath string, cfg *types.Config)) {
	configReloadHookMu.Lock()
	defer configReloadHookMu.Unlock()
	configReloadHook = hook
}

func notifyConfigReload(configPath string, cfg *types.Config) {
	configReloadHookMu.RLock()
	hook := configReloadHook
	configReloadHookMu.RUnlock()
	if hook == nil {
		return
	}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("config reload hook panic for %q: %v", configPath, r)
			}
		}()
		hook(configPath, cfg)
	}()
}

func startConfigWatcher(configPath string, updateConfig func(config *types.Config, configSource string) error) {
	go func() {
		var m sync.Mutex
		var lastChange time.Time
		watchDir := filepath.Dir(configPath)

		watcher.Watch(watchDir, func(p string) {
			if filepath.Base(p) != "config.toml" && filepath.Base(p) != "config-translations.toml" {
				return
			}
			m.Lock()
			lastChange = time.Now()
			m.Unlock()

			// 1.5 seconds after last change we reload the config
			go func() {
				time.Sleep(time.Millisecond * 1500)
				m.Lock()
				defer m.Unlock()
				if !lastChange.After(time.Now().Add(-time.Millisecond * 1500)) {
					// reload config
					lastChange = time.Now()
					newConfig, newConfigSource, err := readConfig(configPath)
					if err != nil {
						log.Println("error reading config source at", configPath, err)
						return
					}
					go func() {
						if err := updateConfig(newConfig, newConfigSource); err != nil {
							log.Println("error updating config at", configPath, err)
						}
					}()
					configsMutex.Lock()
					// SiteId не из файла: его выставил старт фронта по ответу
					// миньона. Тот же сайт на том же миньоне — id прежний.
					if old := configsMap[configPath]; old != nil && old.Hostname == newConfig.Hostname &&
						old.General.ApiUrl == newConfig.General.ApiUrl {
						newConfig.SiteId = old.SiteId
					}
					configsMap[configPath] = newConfig
					configsMutex.Unlock()
					notifyConfigReload(configPath, newConfig)
					log.Println("config file " + configPath + " reloaded")
				}
			}()
		})
	}()
}

func applyGlobalConfigDefaults(config *types.Config) {
	for k, v := range Config.Custom {
		if _, ok := config.Custom[k]; !ok {
			config.Custom[k] = v
		}
	}
}

func GetConfigAndWatchSafe(configPath string, updateConfig func(config *types.Config, configSource string) error) (*types.Config, error) {
	config, _, err := readConfig(configPath)
	if err != nil {
		return nil, err
	}

	applyGlobalConfigDefaults(config)

	configsMutex.Lock()
	configsMap[configPath] = config
	configsMutex.Unlock()

	startConfigWatcher(configPath, updateConfig)
	return config, nil
}

// retiredConfigs — пути конфигов сайтов, снятых на горячую. Из configsMap их не
// удаляем: GetConfig при промахе перечитывает файл и завершает процесс, если файла
// нет, а вотчеры снятого сайта продолжают его вызывать.
var retiredConfigs = make(map[string]bool)

// SetConfigRetired отмечает конфиг сайта снятым с обслуживания или возвращённым.
func SetConfigRetired(configPath string, retired bool) {
	configsMutex.Lock()
	defer configsMutex.Unlock()
	if retired {
		retiredConfigs[configPath] = true
	} else {
		delete(retiredConfigs, configPath)
	}
}

// SetSiteIds выставляет id сайтов, полученные от миньона minionKey (домен ->
// id), конфигам обслуживаемых сайтов этого миньона, у которых id ещё нет.
// Опубликованный конфиг читают запросы без блокировки, поэтому он не
// меняется: на его место кладётся копия с id. Сайт, переехавший на другой
// миньон или снятый, пока шёл запрос, не трогаем; известный id не меняем.
func SetSiteIds(minionKey string, ids map[string]int32) {
	configsMutex.Lock()
	defer configsMutex.Unlock()
	for configPath, config := range configsMap {
		if retiredConfigs[configPath] || config.SiteId != 0 || countryGroupsMinionKey(config) != minionKey {
			continue
		}
		if id := ids[config.Hostname]; id > 0 {
			withId := *config
			withId.SiteId = id
			configsMap[configPath] = &withId
		}
	}
}

// LoadedConfigs возвращает копию списка конфигов обслуживаемых сайтов, без снятых
// на горячую.
func LoadedConfigs() []*types.Config {
	configsMutex.RLock()
	defer configsMutex.RUnlock()
	configs := make([]*types.Config, 0, len(configsMap))
	for configPath, config := range configsMap {
		if retiredConfigs[configPath] {
			continue
		}
		configs = append(configs, config)
	}
	return configs
}

func GetConfig(configPath string, updateConfig func(config *types.Config, configSource string) error) *types.Config {
	configsMutex.RLock()
	if config, ok := configsMap[configPath]; ok {
		configsMutex.RUnlock()
		return config
	}
	configsMutex.RUnlock()
	return GetConfigAndWatch(configPath, updateConfig)
}

func readConfig(configPath string) (config *types.Config, configSource string, err error) {
	config = types.NewConfig()
	configDir := filepath.Dir(configPath)
	if realPath, err := filepath.EvalSymlinks(configDir); err == nil {
		configDir = realPath
	}
	config.Hostname = filepath.Base(configDir)
	configSourceBytes, err := os.ReadFile(configPath)
	if err != nil {
		log.Println("error reading config at", configPath, err)
		return
	}
	configSource = string(configSourceBytes)
	config.General.AuthUrl = Config.General.AuthUrl
	if _, err = toml.DecodeFile(configPath, config); err != nil {
		log.Println("error decoding config at", configPath, err)
		return
	}
	// Если CanonicalNoPagination не задан в site config, возьмём из глобального
	if config.General.CanonicalNoPagination == nil {
		val := Config.General.CanonicalNoPagination
		config.General.CanonicalNoPagination = &val
	}
	// Если ToplistThumbFormats не заданы в site config, возьмём из глобального
	if len(config.General.ToplistThumbFormats) == 0 {
		config.General.ToplistThumbFormats = Config.General.ToplistThumbFormats
	}
	// прочитаем еще файл с окончанием -translations.toml
	// для этого найдем базовый путь без экстеншена и добавим к нему -translations.toml
	basePath := filepath.Dir(configPath)
	translationsPath := filepath.Join(basePath, "config-translations.toml")
	translationsConfig := types.ConfigTranslations{}
	translationsConfigAlternate := make(map[string]map[string]string)
	if _, errt := os.Stat(translationsPath); errt == nil {
		var err1, err2 error
		ok := false
		_, err1 = toml.DecodeFile(translationsPath, &translationsConfig)
		if err1 == nil && len(translationsConfig.Translations) > 0 {
			for k, trs := range translationsConfig.Translations {
				for k2, v2 := range trs {
					if _, ok := config.Translations[k]; !ok {
						config.Translations[k] = make(map[string]string)
					}
					config.Translations[k][k2] = v2
				}
			}
			ok = true
		} else {
			_, err2 = toml.DecodeFile(translationsPath, &translationsConfigAlternate)
			if err2 == nil && len(translationsConfigAlternate) > 0 {
				for k, trs := range translationsConfigAlternate {
					for k2, v2 := range trs {
						if _, ok := config.Translations[k]; !ok {
							config.Translations[k] = make(map[string]string)
						}
						config.Translations[k][k2] = v2
					}
				}
			}
			ok = true
		}
		if !ok && (err1 != nil || err2 != nil) {
			err = errors.Join(err1, err2)
			log.Println("error decoding translations config at", translationsPath, err)
		}
	}
	return
}

func GetConfigAndWatch(configPath string, updateConfig func(config *types.Config, configSource string) error) *types.Config {
	config, err := GetConfigAndWatchSafe(configPath, updateConfig)
	if err != nil {
		log.Fatalln("error reading config source at", configPath, err)
	}
	return config
}
