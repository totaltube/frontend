package main

import (
	"log"
	"os"
	"path/filepath"
	"strings"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/internal"
)

// RunCleanupSitesCommand removes unused site directories from the sites path.
// It queries the minion API for all active sites, collects their domains, then
// walks the sites directory and:
//   - marks symlinks for removal (symlinked site dirs are never canonical)
//   - marks real directories whose basename is not a known domain for removal
//
// By default runs in dry-run mode. Pass apply=true to actually remove entries.
func RunCleanupSitesCommand(apply bool) {
	cfg := internal.Config
	sitesPath := cfg.Frontend.SitesPath
	if !filepath.IsAbs(sitesPath) {
		sitesPath = filepath.Join(cfg.MainPath, sitesPath)
	}

	// 1. Fetch sites from minion API
	sites, err := api.Sites()
	if err != nil {
		log.Fatalf("cleanup-sites: failed to fetch sites from minion API: %v", err)
	}

	// 2. Build set of all known domains (lower-cased)
	knownDomains := make(map[string]struct{})
	for _, site := range sites {
		for _, domain := range site.Domains {
			knownDomains[strings.ToLower(strings.TrimSpace(domain))] = struct{}{}
		}
	}
	log.Printf("cleanup-sites: %d sites fetched, %d unique domains known", len(sites), len(knownDomains))

	// 3. Walk sites directory
	entries, err := os.ReadDir(sitesPath)
	if err != nil {
		log.Fatalf("cleanup-sites: failed to read sites directory %q: %v", sitesPath, err)
	}

	mode := "DRY-RUN"
	if apply {
		mode = "APPLY"
	}

	removed := 0
	for _, entry := range entries {
		fullPath := filepath.Join(sitesPath, entry.Name())

		info, statErr := os.Lstat(fullPath)
		if statErr != nil {
			log.Printf("cleanup-sites [%s]: failed to stat %q: %v", mode, fullPath, statErr)
			continue
		}

		isSymlink := info.Mode()&os.ModeSymlink != 0
		isDir := info.IsDir()

		if !isDir && !isSymlink {
			// Regular file — skip
			continue
		}

		var reason string
		if isSymlink {
			reason = "symlink"
		} else {
			// Regular directory — check if its name is a known domain
			name := strings.ToLower(entry.Name())
			if _, ok := knownDomains[name]; ok {
				// Domain is known — keep it
				continue
			}
			reason = "domain not found in minion API"
		}

		if apply {
			if rmErr := os.RemoveAll(fullPath); rmErr != nil {
				log.Printf("cleanup-sites [%s]: failed to remove %q: %v", mode, fullPath, rmErr)
			} else {
				log.Printf("cleanup-sites [%s]: removed %q (%s)", mode, fullPath, reason)
				removed++
			}
		} else {
			log.Printf("cleanup-sites [%s]: would remove %q (%s)", mode, fullPath, reason)
			removed++
		}
	}

	if apply {
		log.Printf("cleanup-sites [%s]: done, removed %d entries", mode, removed)
	} else {
		log.Printf("cleanup-sites [%s]: done, %d entries would be removed. Use --apply to actually remove them.", mode, removed)
	}
}
