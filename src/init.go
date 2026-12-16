package main

import (
	"log"
	"time"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

func initLanguages() {
	languages, err := api.Languages(nil)
	if err != nil {
		log.Fatalln("Can't get languages from api:", err)
	}
	internal.InitLanguages(languages)
}

func initCountryGroups() {
	countryGroups, err := api.CountryGroups()
	if err != nil {
		log.Println("Can't get country group info from api:", err)
		return
	}
	internal.InitCountryGroups(countryGroups)
}

// refreshCountryGroups раз в 10 минут перечитывает группы стран у миньона по
// умолчанию и у миньонов сайтов, а также неизвестные id сайтов. При ошибке
// остаются прежние группы и id; если стартовая загрузка не удалась, первое
// успешное обновление её заменяет.
func refreshCountryGroups() {
	for range time.Tick(10 * time.Minute) {
		// Миньоны сайтов — в фоне, миньон по умолчанию их не задерживает.
		siteMinions.refreshAll()
		countryGroups, err := api.CountryGroups()
		if err != nil {
			log.Println("Can't refresh country groups from api:", err)
		} else if err = internal.RefreshCountryGroups(countryGroups); err != nil {
			log.Println("Can't refresh country groups:", err)
		}
	}
}

// refreshSiteCountryGroups загружает группы стран каждого миньона сайтов, кроме
// миньона по умолчанию, по одному запросу на миньон: id групп у миньонов свои.
// Ошибка одного миньона оставляет его прежний снимок и не мешает остальным.
func refreshSiteCountryGroups(configs []*types.Config, fetch func(cfg *types.Config) ([]types.CountryGroup, error)) {
	seen := map[string]bool{siteMinionKey(nil): true}
	for _, cfg := range configs {
		key := siteMinionKey(cfg)
		if seen[key] {
			continue
		}
		seen[key] = true
		countryGroups, err := fetch(cfg)
		if err == nil {
			err = internal.SetSiteCountryGroups(cfg, countryGroups)
		}
		if err != nil {
			log.Printf("Can't refresh country groups from minion %s: %v", key, err)
		}
	}
}
