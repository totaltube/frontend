package handlers

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

var RobotsTxt = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	config := r.Context().Value(types.ContextKeyConfig).(*types.Config)
	path := r.Context().Value(types.ContextKeyPath).(string)
	hostName := r.Context().Value(types.ContextKeyHostName).(string)

	robotsPath := filepath.Join(path, "public", "robots.txt")
	if _, err := os.Stat(robotsPath); os.IsNotExist(err) {
		http.NotFound(w, r)
		return
	}

	content, err := os.ReadFile(robotsPath)
	if err != nil {
		http.Error(w, "Error reading robots.txt", http.StatusInternalServerError)
		return
	}

	txt := string(content)

	// Check for Sitemap directive substitution
	if config.Sitemap.Route != "" {
		// Determine default domain (from config or Hostname)
		defaultDomain := config.Hostname
		if target, ok := internal.GetDefaultLanguageDomainTarget(config); ok && target.Host != "" {
			defaultDomain = target.Host
		}

		lines := strings.Split(txt, "\n")
		changed := false
		for i, line := range lines {
			lowerLine := strings.ToLower(strings.TrimSpace(line))
			if strings.HasPrefix(lowerLine, "sitemap:") {
				parts := strings.SplitN(line, ":", 2)
				if len(parts) == 2 {
					val := strings.TrimSpace(parts[1])
					// Case 1: Relative Path - make absolute with current host
					if strings.HasPrefix(val, "/") {
						lines[i] = fmt.Sprintf("Sitemap: https://%s%s", hostName, val)
						changed = true
						continue
					}
					// Case 2: Absolute Path matching default domain - replace if on mirror
					if internal.NormalizeHost(hostName) != internal.NormalizeHost(defaultDomain) {
						if strings.Contains(line, defaultDomain) && strings.Contains(line, config.Sitemap.Route) {
							lines[i] = strings.Replace(line, defaultDomain, hostName, 1)
							changed = true
						}
					}
				}
			}
		}
		if changed {
			txt = strings.Join(lines, "\n")
		}
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprint(w, txt)
})
