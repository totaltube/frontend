package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/beevik/etree"
	"github.com/flosch/pongo2/v6"
	"github.com/pkg/errors"
	"github.com/samber/lo"
	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/middlewares"
	"sersh.com/totaltube/frontend/site"
	"sersh.com/totaltube/frontend/types"
)

//var urlRegex = regexp.MustCompile(`^https?://([^/]+)`)

var Sitemap = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	config := r.Context().Value(types.ContextKeyConfig).(*types.Config)
	path := r.Context().Value(types.ContextKeyPath).(string)
	hostName := r.Context().Value(types.ContextKeyHostName).(string)
	currentDate := time.Now().UTC().Format(time.DateOnly)
	doc := etree.NewDocument()
	doc.CreateProcInst("xml", `version="1.0" encoding="UTF-8"`)
	page, _ := strconv.ParseInt(r.URL.Query().Get("page"), 10, 64)
	if page <= 0 {
		page = 1
	}
	switch r.URL.Query().Get("type") {
	case "main":
		urlSet := doc.CreateElement("urlset")
		urlSet.CreateAttr("xmlns", "http://www.sitemaps.org/schemas/sitemap/0.9")
		urlSet.CreateAttr("xmlns:video", `http://www.google.com/schemas/sitemap-video/1.1`)
		urlSet.CreateAttr("xmlns:xhtml", `http://www.w3.org/1999/xhtml`)
		mainUrls := []string{"top_categories", "top_content", "new", "long", "popular"}
		mainUrls = append(mainUrls, config.Sitemap.AdditionalLinks...)
		for _, uri := range mainUrls {
			link := site.GetLink(uri, config, hostName, config.General.DefaultLanguage, false)
			if link == "" {
				continue
			}

			// Check if this is the homepage/root
			isHomepage := link == "/" || (config.General.DefaultLanguage != "" && link == "/"+config.General.DefaultLanguage+"/")

			// If it's the homepage, we want to list entries for ALL language domains.
			// If it's NOT the homepage, we only list the entry for the current hostName (filtered).
			if isHomepage && config.General.MultiLanguage {
				// Use all available languages to determine the set of domains
				// We actually need to iterate languages, find their domains, and ensure we emit a <url> for each unique domain/root combo
				processedUrls := make(map[string]bool)

				// Also try to add the Default Host explicitly (for x-default location and main Hostname)
				// We check both config.Hostname and GetDefaultLanguageDomainTarget
				hostsToCheck := []string{config.Hostname}
				if target, ok := internal.GetDefaultLanguageDomainTarget(config); ok && target.Host != config.Hostname {
					hostsToCheck = append(hostsToCheck, target.Host)
				}

				for _, h := range hostsToCheck {
					defLink := site.GetLink(uri, config, h, config.General.DefaultLanguage, false)
					if defLink != "" {
						defFullUrl := "https://" + h + defLink
						if !processedUrls[defFullUrl] {
							// Apply same filter for Default Host block
							if isHostnameAllowed(h, hostName) {
								processedUrls[defFullUrl] = true
								generateUrlBlock(doc, urlSet, config, uri, defFullUrl, h, currentDate)
							}
						}
					}
				}

				for _, lang := range internal.GetLanguagesAvailableInSitemap(config) {
					var hostname = config.Hostname
					var isDedicated = false
					if d, ok := config.LanguageDomains[lang.Id]; ok && d != "" {
						if target, ok := internal.ParseLanguageDomainTarget(d); ok {
							hostname = target.Host
							isDedicated = target.IsDedicated
						} else {
							hostname = d
						}
					}

					var args = []any{}
					if isDedicated {
						args = append(args, "is_dedicated", true)
					}
					// Get link for this specific language on its specific host
					l := site.GetLink(uri, config, hostname, lang.Id, false, args...)
					fullUrl := "https://" + hostname + l

					if processedUrls[fullUrl] {
						continue
					}

					// FILTER: Only include if hostname is the same as the request HostName (r.Host)
					// OR a subdomain of it.
					if !isHostnameAllowed(hostname, hostName) {
						continue
					}

					processedUrls[fullUrl] = true

					// Generate <url> block for this location
					generateUrlBlock(doc, urlSet, config, uri, fullUrl, hostname, currentDate)
				}
			} else {
				// Standard behavior: just current host
				generateUrlBlock(doc, urlSet, config, uri, "https://"+hostName+link, hostName, currentDate)
			}
		}
	case "categories":
		if config.Sitemap.CategoriesAmount <= 0 || config.Routes.Category == "" || config.Routes.Category == "-" {
			http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
			return
		}
		urlSet := doc.CreateElement("urlset")
		urlSet.CreateAttr("xmlns", "http://www.sitemaps.org/schemas/sitemap/0.9")
		urlSet.CreateAttr("xmlns:video", `http://www.google.com/schemas/sitemap-video/1.1`)
		urlSet.CreateAttr("xmlns:xhtml", `http://www.w3.org/1999/xhtml`)
		pages := (config.Sitemap.CategoriesAmount + config.Sitemap.MaxLinks - 1) / config.Sitemap.MaxLinks
		var num int64
		if page <= pages {
			results, err := getSitemapCategories(config, config.Hostname, config.Sitemap.CategoriesAmount)
			if err != nil {
				log.Println(err)
				http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
				return
			}
			start := int((page - 1) * config.Sitemap.MaxLinks)
			items := results.Items
			if start < len(items) {
				end := start + int(config.Sitemap.MaxLinks)
				if end > len(items) {
					end = len(items)
				}
				for _, item := range items[start:end] {
					route := urlSet.CreateElement("url")
					route.CreateElement("loc").CreateText("https://" + hostName + site.GetLink("category", config, hostName, config.General.DefaultLanguage, false, "category", item))
					if config.General.MultiLanguage {
						// x-default should point to the configured default domain or main Hostname
						defaultHost := config.Hostname
						if target, ok := internal.GetDefaultLanguageDomainTarget(config); ok {
							defaultHost = target.Host
						}
						xdefHref := "https://" + defaultHost + site.GetLink("category", config, defaultHost, config.General.DefaultLanguage, false, "category", item)
						xdef := route.CreateElement("xhtml:link")
						xdef.CreateAttr("rel", "alternate")
						xdef.CreateAttr("hreflang", "x-default")
						xdef.CreateAttr("href", xdefHref)

						for _, lang := range internal.GetLanguagesAvailableInSitemap(config) {
							var hostname = config.Hostname
							var isDedicated = false
							if d, ok := config.LanguageDomains[lang.Id]; ok && d != "" {
								if target, ok := internal.ParseLanguageDomainTarget(d); ok {
									hostname = target.Host
									isDedicated = target.IsDedicated
								} else {
									hostname = d
								}
							}
							var args = []any{"category", item}
							if isDedicated {
								args = append(args, "is_dedicated", true)
							}
							alt := route.CreateElement("xhtml:link")
							alt.CreateAttr("rel", "alternate")
							alt.CreateAttr("hreflang", lang.Id)
							alt.CreateAttr("href", "https://"+hostname+site.GetLink("category", config, hostname, lang.Id, false, args...))
						}
					}
					route.CreateElement("lastmod").CreateText(time.Now().UTC().Format(time.DateOnly))
					route.CreateElement("changefreq").CreateText("hourly")
					route.CreateElement("priority").CreateText("0.6")
					num++
					if num >= config.Sitemap.MaxLinks {
						break
					}
				}
			}
		}
	case "models":
		if config.Sitemap.ModelsAmount <= 0 || config.Routes.Model == "" || config.Routes.Model == "-" {
			http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
			return
		}
		urlSet := doc.CreateElement("urlset")
		urlSet.CreateAttr("xmlns", "http://www.sitemaps.org/schemas/sitemap/0.9")
		urlSet.CreateAttr("xmlns:video", `http://www.google.com/schemas/sitemap-video/1.1`)
		urlSet.CreateAttr("xmlns:xhtml", `http://www.w3.org/1999/xhtml`)
		pages := (config.Sitemap.ModelsAmount + config.Sitemap.MaxLinks - 1) / config.Sitemap.MaxLinks
		var num int64
		var results *types.ModelResults
		if internal.ModelsMinContent(config) > 0 {
			var err error
			results, err = getSitemapModels(config, config.Hostname, config.Sitemap.ModelsAmount)
			if err != nil {
				log.Println(err)
				http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
				return
			}
			// Filtered model lists are shorter than the configured cap, so
			// derive the page count from the actual items to avoid empty
			// tail sitemaps.
			pages = (int64(len(results.Items)) + config.Sitemap.MaxLinks - 1) / config.Sitemap.MaxLinks
		}
		if page <= pages {
			if results == nil {
				var err error
				results, err = getSitemapModels(config, config.Hostname, config.Sitemap.ModelsAmount)
				if err != nil {
					log.Println(err)
					http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
					return
				}
			}
			start := int((page - 1) * config.Sitemap.MaxLinks)
			items := results.Items
			if start < len(items) {
				end := start + int(config.Sitemap.MaxLinks)
				if end > len(items) {
					end = len(items)
				}
				for _, item := range items[start:end] {
					route := urlSet.CreateElement("url")
					route.CreateElement("loc").CreateText("https://" + hostName + site.GetLink("model", config, hostName, config.General.DefaultLanguage, false, "model", item))
					if config.General.MultiLanguage {
						// x-default should point to the configured default domain or main Hostname
						defaultHost := config.Hostname
						if target, ok := internal.GetDefaultLanguageDomainTarget(config); ok {
							defaultHost = target.Host
						}
						xdefHref := "https://" + defaultHost + site.GetLink("model", config, defaultHost, config.General.DefaultLanguage, false, "model", item)
						xdef := route.CreateElement("xhtml:link")
						xdef.CreateAttr("rel", "alternate")
						xdef.CreateAttr("hreflang", "x-default")
						xdef.CreateAttr("href", xdefHref)

						for _, lang := range internal.GetLanguagesAvailableInSitemap(config) {
							var hostname = config.Hostname
							var isDedicated = false
							if d, ok := config.LanguageDomains[lang.Id]; ok && d != "" {
								if target, ok := internal.ParseLanguageDomainTarget(d); ok {
									hostname = target.Host
									isDedicated = target.IsDedicated
								} else {
									hostname = d
								}
							}
							alt := route.CreateElement("xhtml:link")
							alt.CreateAttr("rel", "alternate")
							alt.CreateAttr("hreflang", lang.Id)
							var args = []any{"model", item}
							if isDedicated {
								args = append(args, "is_dedicated", true)
							}
							alt.CreateAttr("href", "https://"+hostname+site.GetLink("model", config, hostname, lang.Id, false, args...))
						}
					}
					route.CreateElement("lastmod").CreateText(time.Now().UTC().Format(time.DateOnly))
					route.CreateElement("changefreq").CreateText("hourly")
					route.CreateElement("priority").CreateText("0.6")
					num++
					if num >= config.Sitemap.MaxLinks {
						break
					}
				}
			}
		}
	case "channels":
		if config.Sitemap.ChannelsAmount <= 0 || config.Routes.Channel == "" || config.Routes.Channel == "-" {
			http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
			return
		}
		urlSet := doc.CreateElement("urlset")
		urlSet.CreateAttr("xmlns", "http://www.sitemaps.org/schemas/sitemap/0.9")
		urlSet.CreateAttr("xmlns:video", `http://www.google.com/schemas/sitemap-video/1.1`)
		urlSet.CreateAttr("xmlns:xhtml", `http://www.w3.org/1999/xhtml`)
		pages := (config.Sitemap.ChannelsAmount + config.Sitemap.MaxLinks - 1) / config.Sitemap.MaxLinks
		var num int64
		if page <= pages {
			results, err := getSitemapChannels(config, config.Hostname, config.Sitemap.ChannelsAmount)
			if err != nil {
				log.Println(err)
				http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
				return
			}
			start := int((page - 1) * config.Sitemap.MaxLinks)
			items := results.Items
			if start < len(items) {
				end := start + int(config.Sitemap.MaxLinks)
				if end > len(items) {
					end = len(items)
				}
				for _, item := range items[start:end] {
					route := urlSet.CreateElement("url")
					route.CreateElement("loc").CreateText("https://" + hostName + site.GetLink("channel", config, hostName, config.General.DefaultLanguage, false, "channel", item))
					if config.General.MultiLanguage {
						// x-default should point to the configured default domain or main Hostname
						defaultHost := config.Hostname
						if target, ok := internal.GetDefaultLanguageDomainTarget(config); ok {
							defaultHost = target.Host
						}
						xdefHref := "https://" + defaultHost + site.GetLink("channel", config, defaultHost, config.General.DefaultLanguage, false, "channel", item)
						xdef := route.CreateElement("xhtml:link")
						xdef.CreateAttr("rel", "alternate")
						xdef.CreateAttr("hreflang", "x-default")
						xdef.CreateAttr("href", xdefHref)

						for _, lang := range internal.GetLanguagesAvailableInSitemap(config) {
							var hostname = config.Hostname
							var isDedicated = false
							if d, ok := config.LanguageDomains[lang.Id]; ok && d != "" {
								if target, ok := internal.ParseLanguageDomainTarget(d); ok {
									hostname = target.Host
									isDedicated = target.IsDedicated
								} else {
									hostname = d
								}
							}
							alt := route.CreateElement("xhtml:link")
							alt.CreateAttr("rel", "alternate")
							alt.CreateAttr("hreflang", lang.Id)
							var args = []any{"channel", item}
							if isDedicated {
								args = append(args, "is_dedicated", true)
							}
							alt.CreateAttr("href", "https://"+hostname+site.GetLink("channel", config, hostname, lang.Id, false, args...))
						}
					}
					route.CreateElement("lastmod").CreateText(time.Now().UTC().Format(time.DateOnly))
					route.CreateElement("changefreq").CreateText("hourly")
					route.CreateElement("priority").CreateText("0.6")
					num++
					if num >= config.Sitemap.MaxLinks {
						break
					}
				}
			}
		}
	case "videos":
		if config.Sitemap.LastVideosAmount <= 0 || config.Routes.ContentItem == "" || config.Routes.ContentItem == "-" {
			http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
			return
		}
		urlSet := doc.CreateElement("urlset")
		urlSet.CreateAttr("xmlns", "http://www.sitemaps.org/schemas/sitemap/0.9")
		urlSet.CreateAttr("xmlns:video", `http://www.google.com/schemas/sitemap-video/1.1`)
		urlSet.CreateAttr("xmlns:xhtml", `http://www.w3.org/1999/xhtml`)
		pages := (config.Sitemap.LastVideosAmount + config.Sitemap.MaxLinks - 1) / config.Sitemap.MaxLinks
		var num int64
		if page <= pages {
			results, err := getSitemapVideos(config, config.Hostname, config.Sitemap.MaxLinks, page)
			if err != nil {
				log.Println(err)
				http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
				return
			}
			customContext := generateCustomContext(w, r, "sitemap-video")
			for _, item := range results.Items {
				var videoBytes []byte
				videoBytes, err = site.ParseTemplate("sitemap-video", path, config, customContext, true, fmt.Sprintf("sitemap-video-%d", item.Id), 1, func() (ctx pongo2.Context, err error) {
					ctx = pongo2.Context{
						"content_item": item,
					}
					return
				}, w, r)
				if err == nil {
					// получаем из шаблона url для видео
					video := etree.NewDocument()
					// Trim whitespace and BOM from videoBytes
					trimmedBytes := bytes.TrimSpace(bytes.TrimPrefix(videoBytes, []byte("\xef\xbb\xbf")))
					// Wrap in a root element with namespaces to ensure valid parsing of video: and xhtml: prefixes
					wrappedBytes := fmt.Sprintf(`<root xmlns:video="http://www.google.com/schemas/sitemap-video/1.1" xmlns:xhtml="http://www.w3.org/1999/xhtml">%s</root>`, trimmedBytes)
					err = video.ReadFromString(wrappedBytes)
					if err != nil {
						log.Printf("video XML parse error: %v, content: %q", err, string(trimmedBytes))
						http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
						return
					}
					// Extract the <url> element from the wrapper
					if root := video.Root(); root != nil && len(root.ChildElements()) > 0 {
						urlSet.AddChild(root.ChildElements()[0])
					}
					num++
					if num >= config.Sitemap.MaxLinks {
						break
					}
					continue
				}
				if !errors.Is(err, site.ErrTemplateNotFound) {
					log.Println(err)
					http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
					return
				}
				route := urlSet.CreateElement("url")
				route.CreateElement("loc").CreateText("https://" + hostName + site.GetLink(
					"content_item", config, hostName, config.General.DefaultLanguage, false,
					"slug", item.Slug, "id", item.Id, "categories", item.Categories))
				if config.General.MultiLanguage {
					// x-default should point to the configured default domain or main Hostname
					defaultHost := config.Hostname
					if target, ok := internal.GetDefaultLanguageDomainTarget(config); ok {
						defaultHost = target.Host
					}
					xdefHref := "https://" + defaultHost + site.GetLink(
						"content_item", config, defaultHost, config.General.DefaultLanguage, false,
						"slug", item.Slug, "id", item.Id, "categories", item.Categories)
					xdef := route.CreateElement("xhtml:link")
					xdef.CreateAttr("rel", "alternate")
					xdef.CreateAttr("hreflang", "x-default")
					xdef.CreateAttr("href", xdefHref)

					for _, lang := range internal.GetLanguagesAvailableInSitemap(config) {
						var hostname = config.Hostname
						var isDedicated = false
						if d, ok := config.LanguageDomains[lang.Id]; ok && d != "" {
							if target, ok := internal.ParseLanguageDomainTarget(d); ok {
								hostname = target.Host
								isDedicated = target.IsDedicated
							} else {
								hostname = d
							}
						}
						alt := route.CreateElement("xhtml:link")
						alt.CreateAttr("rel", "alternate")
						alt.CreateAttr("hreflang", lang.Id)
						var args = []any{"slug", item.Slug, "id", item.Id, "categories", item.Categories}
						if isDedicated {
							args = append(args, "is_dedicated", true)
						}
						alt.CreateAttr("href", "https://"+hostname+site.GetLink(
							"content_item", config, hostname, lang.Id, false, args...))
					}
				}
				route.CreateElement("lastmod").CreateText(time.Now().UTC().Format(time.DateOnly))
				route.CreateElement("changefreq").CreateText("daily")
				route.CreateElement("priority").CreateText("0.8")
				/*
					video := route.CreateElement("video:video")
					video.CreateElement("video:thumbnail_loc").CreateText(item.HiresThumb())
					video.CreateElement("video:title").CreateCData(item.Title)
					if item.Description != nil && *item.Description != "" {
						video.CreateElement("video:description").CreateCData(*item.Description)
					}
					video.CreateElement("video:view_count").CreateText(strconv.FormatInt(int64(item.Views), 10))
					video.CreateElement("video:publication_date").CreateText(item.Dated.Format(time.DateOnly))
					video.CreateElement("video:duration").CreateText(fmt.Sprintf("%d", item.Duration))
					for _, cat := range item.Categories {
						video.CreateElement("video:category").CreateCData(cat.Title)
					}
				*/
				num++
				if num >= config.Sitemap.MaxLinks {
					break
				}
			}
		}
	case "static-pages":
		if config.Sitemap.StaticPagesAmount <= 0 || config.Routes.StaticPage == "" || config.Routes.StaticPage == "-" {
			http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
			return
		}
		urlSet := doc.CreateElement("urlset")
		urlSet.CreateAttr("xmlns", "http://www.sitemaps.org/schemas/sitemap/0.9")
		urlSet.CreateAttr("xmlns:video", `http://www.google.com/schemas/sitemap-video/1.1`)
		urlSet.CreateAttr("xmlns:xhtml", `http://www.w3.org/1999/xhtml`)
		pages := (config.Sitemap.StaticPagesAmount + config.Sitemap.MaxLinks - 1) / config.Sitemap.MaxLinks
		var num int64
		if page <= pages {
			results, err := getSitemapStaticPages(config, config.Hostname, config.Sitemap.MaxLinks, page)
			if err != nil {
				log.Println(err)
				http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
				return
			}
			for _, item := range results.Items {
				route := urlSet.CreateElement("url")
				route.CreateElement("loc").CreateText("https://" + hostName + getStaticPageSitemapLink(config, hostName, config.General.DefaultLanguage, false, item))
				if config.General.MultiLanguage {
					defaultHost := config.Hostname
					if target, ok := internal.GetDefaultLanguageDomainTarget(config); ok {
						defaultHost = target.Host
					}
					xdefHref := "https://" + defaultHost + getStaticPageSitemapLink(config, defaultHost, config.General.DefaultLanguage, false, item)
					xdef := route.CreateElement("xhtml:link")
					xdef.CreateAttr("rel", "alternate")
					xdef.CreateAttr("hreflang", "x-default")
					xdef.CreateAttr("href", xdefHref)

					for _, lang := range internal.GetLanguagesAvailableInSitemap(config) {
						var hostname = config.Hostname
						var isDedicated = false
						if d, ok := config.LanguageDomains[lang.Id]; ok && d != "" {
							if target, ok := internal.ParseLanguageDomainTarget(d); ok {
								hostname = target.Host
								isDedicated = target.IsDedicated
							} else {
								hostname = d
							}
						}
						alt := route.CreateElement("xhtml:link")
						alt.CreateAttr("rel", "alternate")
						alt.CreateAttr("hreflang", lang.Id)
						alt.CreateAttr("href", "https://"+hostname+getStaticPageSitemapLink(config, hostname, lang.Id, isDedicated, item))
					}
				}
				lastmod := time.Now().UTC().Format(time.DateOnly)
				if !item.Dated.IsZero() {
					lastmod = item.Dated.Format(time.DateOnly)
				}
				route.CreateElement("lastmod").CreateText(lastmod)
				route.CreateElement("changefreq").CreateText("monthly")
				route.CreateElement("priority").CreateText("0.5")
				num++
				if num >= config.Sitemap.MaxLinks {
					break
				}
			}
		}
	case "searches":
		if config.Sitemap.SearchesAmount <= 0 {
			http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
			return
		}
		lang := r.URL.Query().Get("lang")
		if lang == "" {
			http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
			return
		}
		urlSet := doc.CreateElement("urlset")
		urlSet.CreateAttr("xmlns", "http://www.sitemaps.org/schemas/sitemap/0.9")
		urlSet.CreateAttr("xmlns:video", `http://www.google.com/schemas/sitemap-video/1.1`)
		urlSet.CreateAttr("xmlns:xhtml", `http://www.w3.org/1999/xhtml`)
		pages := (config.Sitemap.SearchesAmount + config.Sitemap.MaxLinks - 1) / config.Sitemap.MaxLinks
		var num int64
		if page <= pages {
			results, err := getSitemapSearches(config, config.Hostname, lang, config.Sitemap.SearchesAmount)
			if err != nil {
				log.Println(err)
				http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
				return
			}
			start := int((page - 1) * config.Sitemap.MaxLinks)
			if start < len(results) {
				end := start + int(config.Sitemap.MaxLinks)
				if end > len(results) {
					end = len(results)
				}
				for _, item := range results[start:end] {
					route := urlSet.CreateElement("url")

					var hostname = config.Hostname
					var isDedicated = false
					if d, ok := config.LanguageDomains[lang]; ok && d != "" {
						if target, ok := internal.ParseLanguageDomainTarget(d); ok {
							hostname = target.Host
							isDedicated = target.IsDedicated
						} else {
							hostname = d
						}
					}
					var args = []any{"query", item.Message}
					if isDedicated {
						args = append(args, "is_dedicated", true)
					}
					route.CreateElement("loc").CreateText("https://" + hostname + site.GetLink("search", config, hostName, lang, false, args...))

					route.CreateElement("lastmod").CreateText(time.Now().UTC().Format(time.DateOnly))
					route.CreateElement("changefreq").CreateText("hourly")
					route.CreateElement("priority").CreateText("0.6")
					num++
					if num >= config.Sitemap.MaxLinks {
						break
					}
				}
			}
		}
	default:
		// Showing sitemap index
		sitemapIndex := doc.CreateElement("sitemapindex")
		sitemapIndex.CreateAttr("xmlns", `http://www.sitemaps.org/schemas/sitemap/0.9`)
		main := sitemapIndex.CreateElement("sitemap")
		main.CreateElement("loc").CreateText("https://" + hostName + config.Sitemap.Route + "?type=main")
		main.CreateElement("lastmod").CreateText(currentDate)
		if config.Sitemap.CategoriesAmount > 0 && config.Routes.Category != "" && config.Routes.Category != "-" {
			pages := (config.Sitemap.CategoriesAmount + config.Sitemap.MaxLinks - 1) / config.Sitemap.MaxLinks
			for i := int64(0); i < pages; i++ {
				categories := sitemapIndex.CreateElement("sitemap")
				pageStr := ""
				if i > 0 {
					pageStr = fmt.Sprintf("&page=%d", i+1)
				}
				categories.CreateElement("loc").CreateText(
					fmt.Sprintf("https://%s%s?type=categories%s", hostName, config.Sitemap.Route, pageStr),
				)
				categories.CreateElement("lastmod").CreateText(currentDate)
			}
		}
		if config.Sitemap.ModelsAmount > 0 && config.Routes.Model != "" && config.Routes.Model != "-" {
			pages := (config.Sitemap.ModelsAmount + config.Sitemap.MaxLinks - 1) / config.Sitemap.MaxLinks
			if internal.ModelsMinContent(config) > 0 {
				results, err := getSitemapModels(config, config.Hostname, config.Sitemap.ModelsAmount)
				if err != nil {
					log.Println(err)
					http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
					return
				}
				// A filtered models sitemap contains fewer links than the
				// configured cap; advertise only pages that actually exist.
				pages = (int64(len(results.Items)) + config.Sitemap.MaxLinks - 1) / config.Sitemap.MaxLinks
			}
			for i := int64(0); i < pages; i++ {
				models := sitemapIndex.CreateElement("sitemap")
				pageStr := ""
				if i > 0 {
					pageStr = fmt.Sprintf("&page=%d", i+1)
				}
				models.CreateElement("loc").CreateText(
					fmt.Sprintf("https://%s%s?type=models%s", hostName, config.Sitemap.Route, pageStr),
				)
				models.CreateElement("lastmod").CreateText(currentDate)
			}
		}
		if config.Sitemap.ChannelsAmount > 0 && config.Routes.Channel != "" && config.Routes.Channel != "-" {
			pages := (config.Sitemap.ChannelsAmount + config.Sitemap.MaxLinks - 1) / config.Sitemap.MaxLinks
			for i := int64(0); i < pages; i++ {
				channels := sitemapIndex.CreateElement("sitemap")
				pageStr := ""
				if i > 0 {
					pageStr = fmt.Sprintf("&page=%d", i+1)
				}
				channels.CreateElement("loc").CreateText(
					fmt.Sprintf("https://%s%s?type=channels%s", hostName, config.Sitemap.Route, pageStr),
				)
				channels.CreateElement("lastmod").CreateText(currentDate)
			}
		}
		if config.Sitemap.LastVideosAmount > 0 && config.Routes.ContentItem != "" && config.Routes.ContentItem != "-" {
			pages := (config.Sitemap.LastVideosAmount + config.Sitemap.MaxLinks - 1) / config.Sitemap.MaxLinks
			for i := int64(0); i < pages; i++ {
				videos := sitemapIndex.CreateElement("sitemap")
				pageStr := ""
				if i > 0 {
					pageStr = fmt.Sprintf("&page=%d", i+1)
				}
				videos.CreateElement("loc").CreateText(
					fmt.Sprintf("https://%s%s?type=videos%s", hostName, config.Sitemap.Route, pageStr),
				)
				videos.CreateElement("lastmod").CreateText(currentDate)
			}
		}
		if config.Sitemap.StaticPagesAmount > 0 && config.Routes.StaticPage != "" && config.Routes.StaticPage != "-" {
			pages := (config.Sitemap.StaticPagesAmount + config.Sitemap.MaxLinks - 1) / config.Sitemap.MaxLinks
			for i := int64(0); i < pages; i++ {
				staticPages := sitemapIndex.CreateElement("sitemap")
				pageStr := ""
				if i > 0 {
					pageStr = fmt.Sprintf("&page=%d", i+1)
				}
				staticPages.CreateElement("loc").CreateText(
					fmt.Sprintf("https://%s%s?type=static-pages%s", hostName, config.Sitemap.Route, pageStr),
				)
				staticPages.CreateElement("lastmod").CreateText(currentDate)
			}
		}
		if config.Sitemap.SearchesAmount > 0 && config.Routes.Search != "" && config.Routes.Search != "-" {
			langs := []string{config.General.DefaultLanguage}
			if config.General.MultiLanguage {
				langs = lo.Map(internal.GetLanguagesAvailableInSitemap(config), func(t types.Language, i int) string {
					return t.Id
				})
			}
			pages := (config.Sitemap.SearchesAmount + config.Sitemap.MaxLinks - 1) / config.Sitemap.MaxLinks
			for _, lang := range langs {
				var hostname = config.Hostname
				if d, ok := config.LanguageDomains[lang]; ok && d != "" {
					if target, ok := internal.ParseLanguageDomainTarget(d); ok {
						hostname = target.Host
					} else {
						hostname = d
					}
				}
				// Filter sitemaps by hostname: only include if they are on the current requesting host
				if hostname != hostName {
					continue
				}
				for i := int64(0); i < pages; i++ {
					searches := sitemapIndex.CreateElement("sitemap")
					pageStr := ""
					if i > 0 {
						pageStr = fmt.Sprintf("&page=%d", i+1)
					}
					searches.CreateElement("loc").CreateText(
						fmt.Sprintf("https://%s%s?type=searches&lang=%s%s", hostname, config.Sitemap.Route, url.QueryEscape(lang), pageStr),
					)
					searches.CreateElement("lastmod").CreateText(currentDate)
				}
			}
		}
	}
	// doc.Indent(2) // pretty-printing XML is CPU-expensive and not needed for sitemaps
	if middlewares.HeadersSent(w) {
		return
	}
	w.Header().Add("Content-Type", "application/xml; charset=utf-8")
	w.Header().Add("Cache-Control", "max-age=0, no-cache, no-store, must-revalidate")
	w.Header().Add("Expires", time.Now().Add(-time.Hour*24).Format(http.TimeFormat))
	w.Header().Add("Pragma", "no-cache")
	_, _ = doc.WriteTo(w)
})

func getSitemapCategories(siteConfig *types.Config, hostName string, amount int64) (results *types.CategoryResults, err error) {
	var ttl = time.Hour*2 + time.Duration(rand.Intn(3600))*time.Second
	var cached []byte
	if cached, err = db.GetCachedTimeout(fmt.Sprintf("sitemap:%s:top-categories-%d:%d", hostName, amount, internal.CategoriesMinContent(siteConfig)), ttl, time.Hour*2, func() ([]byte, error) {
		var rawResponse json.RawMessage
		_, rawResponse, err = api.CategoriesList(siteConfig, "en", 1, api.SortPopular, amount, 0)
		return rawResponse, err
	}, false); err != nil {
		return
	}
	results = new(types.CategoryResults)
	err = json.Unmarshal(cached, results)
	return
}

func getSitemapModels(siteConfig *types.Config, hostName string, amount int64) (results *types.ModelResults, err error) {
	var ttl = time.Hour*2 + time.Duration(rand.Intn(3600))*time.Second
	var cached []byte
	cacheKey := fmt.Sprintf("sitemap:%s:top-models-%d:%d", hostName, amount, internal.ModelsMinContent(siteConfig))
	if cached, err = db.GetCachedTimeout(cacheKey, ttl, time.Hour*2, func() ([]byte, error) {
		var rawResponse json.RawMessage
		rawResponse, err = api.ModelsListRaw(siteConfig, "en", 1, api.SortPopular, amount, "", 0)
		return rawResponse, err
	}, false); err != nil {
		return
	}
	results = new(types.ModelResults)
	err = json.Unmarshal(cached, results)
	return
}

func getSitemapChannels(siteConfig *types.Config, hostName string, amount int64) (results *types.ChannelResults, err error) {
	var ttl = time.Hour*2 + time.Duration(rand.Intn(3600))*time.Second
	var cached []byte
	if cached, err = db.GetCachedTimeout(fmt.Sprintf("sitemap:%s:top-channels-%d:%d", hostName, amount, internal.ChannelsMinContent(siteConfig)), ttl, time.Hour*2, func() ([]byte, error) {
		var rawResponse json.RawMessage
		_, rawResponse, err = api.ChannelsList(siteConfig, "en", 1, api.SortPopular, amount, 0)
		return rawResponse, err
	}, false); err != nil {
		return
	}
	results = new(types.ChannelResults)
	err = json.Unmarshal(cached, results)
	return
}

func getSitemapVideos(siteConfig *types.Config, hostName string, amount int64, page int64) (results *types.ContentResults, err error) {
	var ttl = time.Hour*2 + time.Duration(rand.Intn(3600))*time.Second
	var cached []byte
	if cached, err = db.GetCachedTimeout(fmt.Sprintf("sitemap:%s:top-videos-%d-%d", hostName, amount, page), ttl, time.Hour*2, func() ([]byte, error) {
		var rawResponse json.RawMessage
		rawResponse, err = api.ContentRaw(siteConfig, api.ContentParams{
			Amount: amount,
			Sort:   api.SortDated,
			Page:   page,
		})
		return rawResponse, err
	}, false); err != nil {
		log.Println(err)
		return
	}
	results = new(types.ContentResults)
	err = json.Unmarshal(cached, results)
	if err != nil {
		log.Println(err)
	}
	return
}

func getSitemapStaticPages(siteConfig *types.Config, hostName string, amount int64, page int64) (results *types.ContentResults, err error) {
	var rawResponse json.RawMessage
	rawResponse, err = api.StaticPagesRaw(siteConfig, api.StaticPagesParams{
		Amount: amount,
		Page:   page,
		Sort:   api.SortDated,
		Lang:   siteConfig.General.DefaultLanguage,
	})
	if err != nil {
		log.Println(err)
		return
	}
	results = new(types.ContentResults)
	err = json.Unmarshal(rawResponse, results)
	if err != nil {
		log.Println(err)
	}
	return
}

func getStaticPageSitemapLink(config *types.Config, hostName string, lang string, isDedicated bool, item *types.ContentResult) string {
	args := []any{"slug", item.Slug, "id", item.Id}
	if isDedicated {
		args = append(args, "is_dedicated", true)
	}
	link := site.GetLink("static_page", config, hostName, lang, false, args...)
	if strings.HasPrefix(link, "static_page") {
		link = site.GetLink(config.Routes.StaticPage, config, hostName, lang, false, args...)
	}
	return link
}

func getSitemapSearches(siteConfig *types.Config, hostName string, lang string, amount int64) (results []types.TopSearch, err error) {
	var ttl = time.Hour + time.Duration(rand.Intn(3600))*time.Second
	var cached []byte
	if cached, err = db.GetCachedTimeout(fmt.Sprintf("sitemap:%s:%s:top-searches-%d", hostName, lang, amount), ttl, ttl, func() ([]byte, error) {
		var rawResponse json.RawMessage
		_, rawResponse, err = api.TopSearches(siteConfig, lang, amount)
		return rawResponse, err
	}, false); err != nil {
		log.Println(err)
		return
	}
	result := struct {
		Items []types.TopSearch `json:"items"`
	}{}
	err = json.Unmarshal(cached, &result)
	if err != nil {
		log.Println(err)
		return
	}
	results = result.Items
	return
}

func generateUrlBlock(doc *etree.Document, urlSet *etree.Element, config *types.Config, uri string, fullLoc string, hostName string, currentDate string) {
	route := urlSet.CreateElement("url")
	route.CreateElement("loc").CreateText(fullLoc)
	if config.General.MultiLanguage {
		// x-default should point to the configured default domain or main Hostname
		defaultHost := config.Hostname
		if target, ok := internal.GetDefaultLanguageDomainTarget(config); ok {
			defaultHost = target.Host
		}
		xdefHref := "https://" + defaultHost + site.GetLink(uri, config, defaultHost, config.General.DefaultLanguage, false)
		xdef := route.CreateElement("xhtml:link")
		xdef.CreateAttr("rel", "alternate")
		xdef.CreateAttr("hreflang", "x-default")
		xdef.CreateAttr("href", xdefHref)

		for _, lang := range internal.GetLanguagesAvailableInSitemap(config) {
			var hostname = config.Hostname
			var isDedicated = false
			if d, ok := config.LanguageDomains[lang.Id]; ok && d != "" {
				if target, ok := internal.ParseLanguageDomainTarget(d); ok {
					hostname = target.Host
					isDedicated = target.IsDedicated
				} else {
					hostname = d
				}
			}
			var args = []any{}
			if isDedicated {
				args = append(args, "is_dedicated", true)
			}
			altLink := site.GetLink(uri, config, hostname, lang.Id, false, args...)
			alt := route.CreateElement("xhtml:link")
			alt.CreateAttr("rel", "alternate")
			alt.CreateAttr("hreflang", lang.Id)
			alt.CreateAttr("href", "https://"+hostname+altLink)
		}
	}
	route.CreateElement("lastmod").CreateText(currentDate)
	route.CreateElement("changefreq").CreateText("hourly")
	route.CreateElement("priority").CreateText("1.0")
}

func isHostnameAllowed(candidateHost, requestHost string) bool {
	// Simple normalization
	c := strings.ToLower(candidateHost)
	r := strings.ToLower(requestHost)

	if c == r {
		return true
	}
	if strings.HasSuffix(c, "."+r) {
		return true
	}
	return false
}
