package main

import (
	"log"
	"sync"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

// siteIdResolver находит id сайтов на их миньонах. Сайты одного фронта могут
// смотреть на разные миньоны (свой api_url в конфиге сайта), а id сайтов у
// каждого миньона свои: один домен может иметь id 96 на одном миньоне и 22 на
// другом. Список сайтов запрашивается один раз на каждый миньон.
type siteIdResolver struct {
	fetch    func(cfg *types.Config) ([]api.SiteInfo, error)
	byMinion map[string]map[string]int32 // api_url -> домен -> id; nil — миньон не ответил
}

func newSiteIdResolver() *siteIdResolver {
	return &siteIdResolver{fetch: api.SitesFor, byMinion: make(map[string]map[string]int32)}
}

// resolve возвращает id сайта на миньоне его конфига, 0 — не найден или
// миньон недоступен.
func (r *siteIdResolver) resolve(cfg *types.Config) int32 {
	key := siteMinionKey(cfg)
	domains, ok := r.byMinion[key]
	if !ok {
		sites, err := r.fetch(cfg)
		if err != nil {
			log.Printf("warning: failed to prefetch sites from minion %s, SiteId will be 0: %v", key, err)
		} else {
			domains = make(map[string]int32)
			for _, s := range sites {
				for _, d := range s.Domains {
					domains[d] = int32(s.Id)
				}
			}
		}
		r.byMinion[key] = domains
	}
	return domains[cfg.Hostname]
}

// siteMinionKey — адрес миньона сайта: свой api_url или глобальный.
func siteMinionKey(cfg *types.Config) string {
	if cfg != nil && cfg.General.ApiUrl != "" {
		return cfg.General.ApiUrl
	}
	return internal.Config.General.ApiUrl
}

// siteMinionWorkers — сколько миньонов сайтов опрашивается одновременно.
// ponytail: больше мёртвых миньонов, чем воркеров, задержат живых на время
// api_timeout запроса; при таком числе миньонов — пул побольше.
const siteMinionWorkers = 8

// siteMinionLoader в фоне загружает метаданные миньонов сайтов: id сайтов
// (пока у какого-то сайта миньона id неизвестен) и группы стран (кроме миньона
// по умолчанию, их обновляет refreshCountryGroups). Старт фронта не ждёт
// миньонов сайтов: мёртвый миньон держит только свою загрузку. На каждый
// миньон — не больше одной загрузки сразу; запрос во время загрузки
// запоминается и выполняется один раз после неё. Ошибка оставляет прежние id и
// группы.
type siteMinionLoader struct {
	fetchSites  func(cfg *types.Config) ([]api.SiteInfo, error)
	fetchGroups func(cfg *types.Config) ([]types.CountryGroup, error)
	configs     func() []*types.Config
	publishIds  func(minionKey string, ids map[string]int32)

	sem   chan struct{}
	mu    sync.Mutex
	again map[string]bool // ключ миньона идёт в загрузке; true — повторить после неё
	wg    sync.WaitGroup
}

var siteMinions = newSiteMinionLoader()

func newSiteMinionLoader() *siteMinionLoader {
	return &siteMinionLoader{
		fetchSites:  api.SitesFor,
		fetchGroups: api.CountryGroupsFor,
		configs:     internal.LoadedConfigs,
		publishIds:  internal.SetSiteIds,
		sem:         make(chan struct{}, siteMinionWorkers),
		again:       make(map[string]bool),
	}
}

// refreshAll запускает загрузку для каждого миньона обслуживаемых сайтов и
// сразу возвращается.
func (l *siteMinionLoader) refreshAll() {
	seen := map[string]bool{}
	for _, cfg := range l.configs() {
		if key := siteMinionKey(cfg); !seen[key] {
			seen[key] = true
			l.refresh(key)
		}
	}
}

// refresh запускает загрузку миньона key в фоне.
func (l *siteMinionLoader) refresh(key string) {
	l.mu.Lock()
	if _, running := l.again[key]; running {
		l.again[key] = true
		l.mu.Unlock()
		return
	}
	l.again[key] = false
	l.mu.Unlock()
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		l.sem <- struct{}{}
		defer func() { <-l.sem }()
		for {
			l.load(key)
			l.mu.Lock()
			if !l.again[key] {
				delete(l.again, key)
				l.mu.Unlock()
				return
			}
			l.again[key] = false
			l.mu.Unlock()
		}
	}()
}

// load — один проход по миньону key. Конфиги берутся текущие: сайт, снятый или
// переехавший на другой миньон, в проход не попадает.
func (l *siteMinionLoader) load(key string) {
	var cfg *types.Config
	needIds := false
	for _, c := range l.configs() {
		if siteMinionKey(c) != key {
			continue
		}
		if cfg == nil {
			cfg = c
		}
		needIds = needIds || c.SiteId == 0
	}
	if cfg == nil {
		return
	}
	if needIds {
		sites, err := l.fetchSites(cfg)
		if err != nil {
			log.Printf("warning: failed to fetch sites from minion %s, unknown SiteId stays 0: %v", key, err)
		} else {
			ids := make(map[string]int32)
			for _, s := range sites {
				for _, d := range s.Domains {
					ids[d] = int32(s.Id)
				}
			}
			l.publishIds(key, ids)
		}
	}
	refreshSiteCountryGroups([]*types.Config{cfg}, l.fetchGroups)
}
