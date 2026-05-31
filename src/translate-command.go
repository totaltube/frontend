package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

// translateCallRegex matches translate("..."), translate_title("..."), translate_description("..."),
// translate_query("...") calls in Twig templates.
var translateCallRegex = regexp.MustCompile(`\btranslate(?:_title|_description|_query)?\s*\(\s*["']([^"'\\]+)["']`)

type openAIMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openAIRequest struct {
	Model       string          `json:"model"`
	Messages    []openAIMessage `json:"messages"`
	Temperature float64         `json:"temperature"`
	Stream      bool            `json:"stream"`
}

type openAIChoice struct {
	Message openAIMessage `json:"message"`
}

type openAIResponse struct {
	Choices []openAIChoice `json:"choices"`
	Error   *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// tmKey is the composite key for the translation memory.
// A translation is only reused when the string appears in a template with the same filename.
type tmKey struct{ lang, templateBasename, original string }

// translationMemory is a cross-site in-memory cache keyed by (lang, templateBasename, original).
type translationMemory map[tmKey]string

func (m translationMemory) set(lang, templateBasename, original, translation string) {
	m[tmKey{lang, templateBasename, original}] = translation
}

func (m translationMemory) get(lang, templateBasename, original string) (string, bool) {
	v, ok := m[tmKey{lang, templateBasename, original}]
	return v, ok
}

// buildTranslationMemory scans config-translations.toml and templates/ across ALL sites
// and builds a global translation memory keyed by (lang, templateBasename, original).
// On conflicts the entry from the newer translations file wins.
func buildTranslationMemory(allEntries []siteConfigEntry) translationMemory {
	memory := make(translationMemory)
	modTimes := make(map[tmKey]time.Time)

	for _, entry := range allEntries {
		translationsPath := filepath.Join(entry.sitePath, "config-translations.toml")
		stat, statErr := os.Stat(translationsPath)
		if statErr != nil {
			continue
		}
		modTime := stat.ModTime()

		var tr types.ConfigTranslations
		if _, decErr := toml.DecodeFile(translationsPath, &tr); decErr != nil {
			log.Printf("Warning: translation memory: failed to decode %s: %v", translationsPath, decErr)
			continue
		}

		// Scan templates to build reverse map: original → set of template basenames.
		templatesPath := filepath.Join(entry.sitePath, "templates")
		templateStrings, scanErr := scanTemplates(templatesPath)
		if scanErr != nil {
			log.Printf("Warning: translation memory: failed to scan templates at %s: %v", templatesPath, scanErr)
			continue
		}
		// Also include extensions/*.js
		if extStrings, extErr := scanSourceFiles(filepath.Join(entry.sitePath, "extensions"), map[string]bool{".js": true}); extErr == nil {
			for k, v := range extStrings {
				templateStrings[filepath.Join("extensions", k)] = v
			}
		}
		stringToBasenames := make(map[string][]string)
		for tmplFile, texts := range templateStrings {
			base := filepath.Base(tmplFile)
			for _, s := range texts {
				stringToBasenames[s] = append(stringToBasenames[s], base)
			}
		}

		for lang, texts := range tr.Translations {
			for original, translation := range texts {
				bases, found := stringToBasenames[original]
				if !found {
					continue // orphan in this site — skip
				}
				for _, base := range bases {
					key := tmKey{lang, base, original}
					if existing, ok := modTimes[key]; !ok || modTime.After(existing) {
						memory.set(lang, base, original, translation)
						modTimes[key] = modTime
					}
				}
			}
		}
	}

	langs := make(map[string]struct{})
	for k := range memory {
		langs[k.lang] = struct{}{}
	}
	log.Printf("Translation memory: %d entries across %d languages (from %d sites)", len(memory), len(langs), len(allEntries))
	return memory
}

// RunTranslateCommand is the entry point for the `translate` CLI command.
// filterDomains: if non-empty, only process these site directories.
// filterLangs:   if non-empty, only translate to these languages.
// force: skip multi_language check and translation memory; requires filterDomains to be set.
func RunTranslateCommand(filterDomains []string, filterLangs []string, force bool) {
	cfg := internal.Config
	sitesPath := cfg.Frontend.SitesPath
	if !filepath.IsAbs(sitesPath) {
		sitesPath = filepath.Join(cfg.MainPath, sitesPath)
	}

	if cfg.AiTranslate.ApiBase == "" {
		log.Fatal("ai_translate.api_base is not configured in global config")
	}
	if cfg.AiTranslate.Model == "" {
		cfg.AiTranslate.Model = "gpt-4o-mini"
	}
	if cfg.AiTranslate.Temperature == 0 {
		cfg.AiTranslate.Temperature = 0.1
	}

	if force && len(filterDomains) == 0 {
		log.Fatal("--force requires at least one --domains value")
	}

	// Build lookup sets for filters
	filterDomainsSet := make(map[string]bool, len(filterDomains))
	for _, d := range filterDomains {
		filterDomainsSet[strings.ToLower(d)] = true
	}
	filterLangsSet := make(map[string]bool, len(filterLangs))
	for _, l := range filterLangs {
		filterLangsSet[strings.ToLower(l)] = true
	}

	allEntries, err := listSiteConfigs(sitesPath)
	if err != nil {
		log.Fatalf("Failed to list site configs: %v", err)
	}

	// Build global translation memory from ALL sites before processing any (skipped in force mode).
	var memory translationMemory
	if force {
		memory = make(translationMemory)
	} else {
		memory = buildTranslationMemory(allEntries)
	}

	for _, entry := range allEntries {
		siteName := filepath.Base(entry.sitePath)

		if len(filterDomainsSet) > 0 && !filterDomainsSet[strings.ToLower(siteName)] {
			continue
		}

		siteConfig := types.NewConfig()
		if _, decErr := toml.DecodeFile(entry.configPath, siteConfig); decErr != nil {
			log.Printf("Site %s: failed to load config: %v", siteName, decErr)
			continue
		}

		if !force && !siteConfig.General.MultiLanguage && strings.EqualFold(siteConfig.General.DefaultLanguage, "en") {
			log.Printf("Site %s: multi_language=false and default_language=en, skipping", siteName)
			continue
		}

		log.Printf("Processing site: %s", siteName)

		langs := determineTranslateLangs(siteConfig, filterLangsSet, siteConfig.General.MultiLanguage)
		if len(langs) == 0 {
			log.Printf("Site %s: no target languages found, skipping", siteName)
			continue
		}
		log.Printf("Site %s: target languages: %v", siteName, langs)

		// Load existing translations from config-translations.toml.
		translationsPath := filepath.Join(entry.sitePath, "config-translations.toml")
		existingTranslations := &types.ConfigTranslations{
			Translations: make(map[string]map[string]string),
		}
		if _, statErr := os.Stat(translationsPath); statErr == nil {
			if _, decErr := toml.DecodeFile(translationsPath, existingTranslations); decErr != nil {
				log.Printf("Site %s: failed to load translations file: %v", siteName, decErr)
			}
		}
		if existingTranslations.Translations == nil {
			existingTranslations.Translations = make(map[string]map[string]string)
		}
		changed := false
		// Normalize language key casing: if the file has e.g. "zh-hans" but the
		// canonical form from config is "zh-Hans", migrate the data under the correct key.
		for _, lang := range langs {
			for existingLang, texts := range existingTranslations.Translations {
				if existingLang != lang && strings.EqualFold(existingLang, lang) {
					existingTranslations.Translations[lang] = texts
					delete(existingTranslations.Translations, existingLang)
					changed = true
					log.Printf("Site %s: renamed language key %q → %q in translations file", siteName, existingLang, lang)
					break
				}
			}
		}
		// In force mode clear only the languages we are about to translate,
		// preserving translations for all other languages.
		if force {
			for _, lang := range langs {
				delete(existingTranslations.Translations, lang)
			}
		}

		// Scan all templates
		templatesPath := filepath.Join(entry.sitePath, "templates")
		templateStrings, scanErr := scanTemplates(templatesPath)
		if scanErr != nil {
			log.Printf("Site %s: failed to scan templates: %v", siteName, scanErr)
			continue
		}
		// Also scan extensions/*.js for translate() calls
		if extStrings, extErr := scanSourceFiles(filepath.Join(entry.sitePath, "extensions"), map[string]bool{".js": true}); extErr == nil {
			for k, v := range extStrings {
				templateStrings[filepath.Join("extensions", k)] = v
			}
		}

		// Collect all unique strings from all templates (for orphan detection)
		allStrings := make(map[string]bool)
		for _, texts := range templateStrings {
			for _, s := range texts {
				allStrings[s] = true
			}
		}
		log.Printf("Site %s: found %d unique strings across %d templates", siteName, len(allStrings), len(templateStrings))

		for _, lang := range langs {
			if existingTranslations.Translations[lang] == nil {
				existingTranslations.Translations[lang] = make(map[string]string)
			}

			for templateFile, texts := range templateStrings {
				templateBasename := filepath.Base(templateFile)
				// Find strings not yet translated for this language in this site's file.
				missing := make([]string, 0, len(texts))
				for _, s := range texts {
					if _, ok := existingTranslations.Translations[lang][s]; !ok {
						missing = append(missing, s)
					}
				}
				if len(missing) == 0 {
					continue
				}

				// Fill from translation memory first (only if same template basename).
				stillMissing := make([]string, 0, len(missing))
				for _, s := range missing {
					if cached, ok := memory.get(lang, templateBasename, s); ok {
						existingTranslations.Translations[lang][s] = cached
						changed = true
					} else {
						stillMissing = append(stillMissing, s)
					}
				}
				if len(missing) != len(stillMissing) {
					log.Printf("Site %s [%s]: %d/%d strings filled from translation memory for %s",
						siteName, lang, len(missing)-len(stillMissing), len(missing), templateFile)
				}
				if len(stillMissing) == 0 {
					continue
				}

				var fullTemplatePath string
				if strings.HasPrefix(templateFile, "extensions"+string(filepath.Separator)) || strings.HasPrefix(templateFile, "extensions/") {
					fullTemplatePath = filepath.Join(entry.sitePath, templateFile)
				} else {
					fullTemplatePath = filepath.Join(templatesPath, templateFile)
				}
				templateContent, readErr := os.ReadFile(fullTemplatePath)
				if readErr != nil {
					log.Printf("Site %s [%s]: failed to read template %s: %v", siteName, lang, templateFile, readErr)
					continue
				}

				log.Printf("Site %s [%s]: translating %d strings via AI from %s", siteName, lang, len(stillMissing), templateFile)

				translated, aiErr := aiTranslateTexts(templateFile, string(templateContent), stillMissing, lang, cfg.AiTranslate)
				if cfg.AiTranslate.RequestPause > 0 {
					time.Sleep(time.Duration(cfg.AiTranslate.RequestPause * float64(time.Second)))
				}
				if aiErr != nil {
					log.Printf("Site %s [%s]: AI error for %s: %v", siteName, lang, templateFile, aiErr)
					continue
				}

				for original, translation := range translated {
					existingTranslations.Translations[lang][original] = translation
					// Share freshly translated strings with the global memory, keyed by template basename.
					memory.set(lang, templateBasename, original, translation)
					changed = true
					log.Printf("  %s → %s", truncateString(original, 60), truncateString(translation, 60))
				}
			}

			// Remove orphaned translations (strings no longer present in any template)
			for key := range existingTranslations.Translations[lang] {
				if !allStrings[key] {
					log.Printf("Site %s [%s]: removing orphaned string %q", siteName, lang, key)
					delete(existingTranslations.Translations[lang], key)
					changed = true
				}
			}
		}

		// Remove empty language sections
		for lang := range existingTranslations.Translations {
			if len(existingTranslations.Translations[lang]) == 0 {
				delete(existingTranslations.Translations, lang)
			}
		}

		if !changed {
			log.Printf("Site %s: nothing changed, skipping save", siteName)
			continue
		}

		if saveErr := saveTranslationsFile(translationsPath, existingTranslations); saveErr != nil {
			log.Printf("Site %s: failed to save translations: %v", siteName, saveErr)
		} else {
			log.Printf("Site %s: translations saved to %s", siteName, translationsPath)
		}
	}
}

// scanSourceFiles walks dirPath and returns relative path → unique translate() strings
// for files whose lowercase extension is in exts.
func scanSourceFiles(dirPath string, exts map[string]bool) (map[string][]string, error) {
	result := make(map[string][]string)

	err := filepath.WalkDir(dirPath, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !exts[strings.ToLower(filepath.Ext(d.Name()))] {
			return nil
		}

		content, readErr := os.ReadFile(path)
		if readErr != nil {
			log.Printf("Warning: failed to read %s: %v", path, readErr)
			return nil
		}

		found := findTranslateStrings(string(content))
		if len(found) > 0 {
			relPath, _ := filepath.Rel(dirPath, path)
			result[relPath] = found
		}
		return nil
	})

	return result, err
}

// scanTemplates walks the templates directory and returns a map of
// relative template path → list of unique strings extracted from translate() calls.
func scanTemplates(templatesPath string) (map[string][]string, error) {
	return scanSourceFiles(templatesPath, map[string]bool{".twig": true, ".html": true, ".htm": true})
}

// findTranslateStrings extracts unique strings passed as the first argument to
// translate(), translate_title(), translate_description(), translate_query() calls.
func findTranslateStrings(content string) []string {
	matches := translateCallRegex.FindAllStringSubmatch(content, -1)
	seen := make(map[string]bool)
	result := make([]string, 0)
	for _, m := range matches {
		if !seen[m[1]] {
			seen[m[1]] = true
			result = append(result, m[1])
		}
	}
	return result
}

// determineTranslateLangs returns the target languages for a site, applying filterLangs if set.
// Source language is always assumed to be English; "en" and "default" are excluded from results.
func determineTranslateLangs(config *types.Config, filterLangs map[string]bool, multiLanguage bool) []string {
	defaultLang := config.General.DefaultLanguage
	if defaultLang == "" {
		defaultLang = "en"
	}

	// For non-multi_language sites with a non-English default language,
	// translate only into that default language.
	if !multiLanguage {
		if strings.EqualFold(defaultLang, "en") {
			return nil
		}
		if len(filterLangs) > 0 && !filterLangs[strings.ToLower(defaultLang)] {
			return nil
		}
		return []string{defaultLang}
	}

	seen := make(map[string]bool)
	var langs []string

	add := func(l string) {
		l = strings.TrimSpace(l)
		// Exclude the source (default) language and special keywords.
		if l == "" || strings.EqualFold(l, defaultLang) || strings.EqualFold(l, "default") || seen[strings.ToLower(l)] {
			return
		}
		if len(filterLangs) > 0 && !filterLangs[strings.ToLower(l)] {
			return
		}
		seen[strings.ToLower(l)] = true
		langs = append(langs, l)
	}

	for lang := range config.LanguageDomains {
		add(lang)
	}
	for _, l := range config.General.LanguagesAvailable {
		add(l)
	}

	// Fallback: fetch available languages from minion API
	if len(langs) == 0 {
		apiLangs, err := api.Languages(nil)
		if err != nil {
			log.Printf("Warning: could not get languages from minion API: %v", err)
		} else {
			for _, l := range apiLangs {
				add(l.Id)
			}
		}
	}

	sort.Strings(langs)
	return langs
}

// aiTranslateTexts sends a list of texts to the OpenAI-compatible API for translation
// and returns a map of original → translated string.
// Retries on HTTP 429 with exponential backoff.
func aiTranslateTexts(templateName, templateContent string, texts []string, targetLang string, cfg internal.AiTranslateConfig) (map[string]string, error) {
	prompt := cfg.Prompt
	if prompt == "" {
		return nil, fmt.Errorf("AI translate prompt is not configured in global config (ai_translate.prompt)")
	}

	textsJSON, _ := json.Marshal(texts)
	userContent := fmt.Sprintf(
		"Template file: %s\n\nTemplate content:\n```twig\n%s\n```\n\nTranslate these strings to language code '%s':\n%s\n\nRespond ONLY with a JSON object mapping each original string to its translation.",
		templateName,
		templateContent,
		targetLang,
		string(textsJSON),
	)

	reqBody := openAIRequest{
		Model: cfg.Model,
		Messages: []openAIMessage{
			{Role: "system", Content: prompt},
			{Role: "user", Content: userContent},
		},
		Temperature: cfg.Temperature,
		Stream:      false,
	}

	bodyBytes, marshalErr := json.Marshal(reqBody)
	if marshalErr != nil {
		return nil, fmt.Errorf("failed to marshal AI request: %w", marshalErr)
	}

	apiBase := strings.TrimRight(cfg.ApiBase, "/")
	client := &http.Client{Timeout: 120 * time.Second}

	const maxRetries = 8
	backoff := 5 * time.Second

	for attempt := 0; attempt <= maxRetries; attempt++ {
		req, newReqErr := http.NewRequest(http.MethodPost, apiBase+"/chat/completions", bytes.NewReader(bodyBytes))
		if newReqErr != nil {
			return nil, fmt.Errorf("failed to create HTTP request: %w", newReqErr)
		}
		req.Header.Set("Content-Type", "application/json")
		if cfg.ApiKey != "" {
			req.Header.Set("Authorization", "Bearer "+cfg.ApiKey)
		}

		resp, doErr := client.Do(req)
		if doErr != nil {
			return nil, fmt.Errorf("HTTP request to AI API failed: %w", doErr)
		}

		respBody, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("failed to read AI response body: %w", readErr)
		}

		if resp.StatusCode == http.StatusTooManyRequests {
			if attempt == maxRetries {
				return nil, fmt.Errorf("AI API rate-limited (429) after %d retries", maxRetries)
			}
			// Honour Retry-After header if present
			wait := backoff
			if ra := resp.Header.Get("Retry-After"); ra != "" {
				if secs, parseErr := fmt.Sscanf(ra, "%f", new(float64)); secs == 1 && parseErr == nil {
					var f float64
					fmt.Sscanf(ra, "%f", &f)
					wait = time.Duration(f * float64(time.Second))
				}
			}
			log.Printf("AI API rate-limited (429), retrying in %v (attempt %d/%d)", wait, attempt+1, maxRetries)
			time.Sleep(wait)
			backoff *= 2
			continue
		}

		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("AI API returned status %d: %s", resp.StatusCode, string(respBody))
		}

		var aiResp openAIResponse
		if unmarshalErr := json.Unmarshal(respBody, &aiResp); unmarshalErr != nil {
			return nil, fmt.Errorf("failed to parse AI response JSON: %w (body: %s)", unmarshalErr, string(respBody))
		}
		if aiResp.Error != nil {
			return nil, fmt.Errorf("AI API error: %s", aiResp.Error.Message)
		}
		if len(aiResp.Choices) == 0 {
			return nil, fmt.Errorf("AI API returned no choices")
		}

		jsonContent := extractJSONFromAIResponse(aiResp.Choices[0].Message.Content)
		var result map[string]string
		if parseErr := json.Unmarshal([]byte(jsonContent), &result); parseErr != nil {
			return nil, fmt.Errorf("failed to parse JSON from AI response: %w (content: %s)", parseErr, jsonContent)
		}
		return result, nil
	}

	return nil, fmt.Errorf("AI API rate-limited (429): exhausted all retries")
}

// extractJSONFromAIResponse strips markdown code fences and extracts the JSON object.
func extractJSONFromAIResponse(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if idx := strings.Index(s, "\n"); idx != -1 {
			s = s[idx+1:]
		}
		if idx := strings.LastIndex(s, "```"); idx != -1 {
			s = s[:idx]
		}
		s = strings.TrimSpace(s)
	}
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start != -1 && end != -1 && end > start {
		return s[start : end+1]
	}
	return s
}

// saveTranslationsFile writes translations to path in [translations.lang] TOML format.
func saveTranslationsFile(path string, data *types.ConfigTranslations) error {
	var buf bytes.Buffer

	langs := make([]string, 0, len(data.Translations))
	for lang := range data.Translations {
		langs = append(langs, lang)
	}
	sort.Strings(langs)

	for _, lang := range langs {
		langMap := data.Translations[lang]
		if len(langMap) == 0 {
			continue
		}

		buf.WriteString("[translations.")
		buf.WriteString(lang)
		buf.WriteString("]\n")

		keys := make([]string, 0, len(langMap))
		for k := range langMap {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		for _, k := range keys {
			buf.WriteString(tomlQuoteString(k))
			buf.WriteString(" = ")
			buf.WriteString(tomlQuoteString(langMap[k]))
			buf.WriteString("\n")
		}
		buf.WriteString("\n")
	}

	return os.WriteFile(path, buf.Bytes(), 0644)
}

// truncateString returns s truncated to max runes, with "…" appended if truncated.
// Newlines within s are replaced with spaces for single-line display.
func truncateString(s string, max int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", "")
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}

// tomlQuoteString formats a string as a TOML basic double-quoted string.
func tomlQuoteString(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "\"", "\\\"")
	s = strings.ReplaceAll(s, "\n", "\\n")
	s = strings.ReplaceAll(s, "\r", "\\r")
	s = strings.ReplaceAll(s, "\t", "\\t")
	return "\"" + s + "\""
}
