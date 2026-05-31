package internal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
)

type commentsSitePayload struct {
	Name        string `json:"name"`
	ThemeConfig string `json:"theme_config,omitempty"`
}

type commentsTrustedDomainPayload struct {
	Domain string `json:"domain"`
}

func normalizeSiteNames(siteNames []string) []string {
	seen := make(map[string]struct{}, len(siteNames))
	result := make([]string, 0, len(siteNames))
	for _, name := range siteNames {
		host := NormalizeHost(name)
		if host == "" {
			continue
		}
		if _, ok := seen[host]; ok {
			continue
		}
		seen[host] = struct{}{}
		result = append(result, host)
	}
	return result
}

func buildTrustedDomains(siteNames []string, additionalDomains []string) []string {
	seen := make(map[string]struct{}, len(siteNames)+len(additionalDomains))
	result := make([]string, 0, len(siteNames)+len(additionalDomains))

	addHost := func(host string) {
		host = NormalizeHost(host)
		if host == "" {
			return
		}
		if _, ok := seen[host]; ok {
			return
		}
		seen[host] = struct{}{}
		result = append(result, host)
	}

	for _, name := range siteNames {
		addHost(name)
	}
	for _, domain := range additionalDomains {
		addHost(domain)
	}

	return result
}

func postCommentsSystem(endpoint string, payload any) error {
	apiURL := strings.TrimSuffix(strings.TrimSpace(Config.Comments.ApiUrl), "/")
	apiKey := strings.TrimSpace(Config.Comments.ApiKey)
	if apiURL == "" || apiKey == "" {
		return nil
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequest(http.MethodPost, apiURL+endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-System-Key", apiKey)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("comments api status %d for %s", resp.StatusCode, endpoint)
	}

	return nil
}

func SyncCommentsSystemData(siteNames []string, additionalDomains []string) {
	apiURL := strings.TrimSpace(Config.Comments.ApiUrl)
	apiKey := strings.TrimSpace(Config.Comments.ApiKey)
	if apiURL == "" || apiKey == "" {
		return
	}
	log.Printf("comments api sync started: discovered_sites=%d discovered_additional_domains=%d", len(siteNames), len(additionalDomains))

	var sitesSyncedCount int
	var trustedDomainsSyncedCount int
	var hasErrors bool
	normalizedSiteNames := normalizeSiteNames(siteNames)
	if len(normalizedSiteNames) > 0 {
		sitesPayload := make([]commentsSitePayload, 0, len(normalizedSiteNames))
		for _, name := range normalizedSiteNames {
			sitesPayload = append(sitesPayload, commentsSitePayload{Name: name})
		}
		if err := postCommentsSystem("/system/sites", map[string]any{"sites": sitesPayload}); err != nil {
			hasErrors = true
			log.Printf("comments api sync sites failed: %v", err)
		} else {
			sitesSyncedCount = len(sitesPayload)
			log.Printf("comments api sync sites done: synced_sites=%d", sitesSyncedCount)
		}
	}

	trustedDomains := buildTrustedDomains(normalizedSiteNames, additionalDomains)
	if len(trustedDomains) > 0 {
		domainsPayload := make([]commentsTrustedDomainPayload, 0, len(trustedDomains))
		for _, domain := range trustedDomains {
			domainsPayload = append(domainsPayload, commentsTrustedDomainPayload{Domain: domain})
		}
		if err := postCommentsSystem("/system/trusted-domains", map[string]any{"trusted_domains": domainsPayload}); err != nil {
			hasErrors = true
			log.Printf("comments api sync trusted domains failed: %v", err)
		} else {
			trustedDomainsSyncedCount = len(domainsPayload)
			log.Printf("comments api sync trusted domains done: synced_domains=%d", trustedDomainsSyncedCount)
		}
	}
	if hasErrors {
		log.Printf("comments api sync completed with errors: synced_sites=%d synced_domains=%d", sitesSyncedCount, trustedDomainsSyncedCount)
	} else {
		log.Printf("comments api sync completed: synced_sites=%d synced_domains=%d", sitesSyncedCount, trustedDomainsSyncedCount)
	}
}

func SyncCommentsThemeConfig(siteName string, themeConfig string) {
	siteName = NormalizeHost(siteName)
	if siteName == "" {
		return
	}
	payload := map[string]any{
		"sites": []commentsSitePayload{
			{
				Name:        siteName,
				ThemeConfig: themeConfig,
			},
		},
	}
	if err := postCommentsSystem("/system/sites", payload); err != nil {
		log.Printf("comments api sync theme config failed for site %s: %v", siteName, err)
	} else {
		log.Printf("comments api sync theme config done for site %s", siteName)
	}
}
