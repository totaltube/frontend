package main

import (
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"time"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

func resolvePrimaryHost(cfg *types.Config, sitePath string) string {
	if def, ok := internal.GetDefaultLanguageDomainTarget(cfg); ok && def.NormalizedHost != "" {
		return def.NormalizedHost
	}
	return internal.NormalizeHost(filepath.Base(sitePath))
}

func collectConfigHosts(cfg *types.Config, sitePath string, strict bool) ([]string, error) {
	seen := make(map[string]string)
	hosts := make([]string, 0, 1+len(cfg.LanguageDomains))
	addHost := func(host, source string) error {
		host = internal.NormalizeHost(host)
		if host == "" {
			return nil
		}
		if prev, exists := seen[host]; exists {
			if strict {
				return fmt.Errorf("duplicate host %q in config (%s and %s)", host, prev, source)
			}
			return nil
		}
		seen[host] = source
		hosts = append(hosts, host)
		return nil
	}

	primaryHost := resolvePrimaryHost(cfg, sitePath)
	if primaryHost == "" {
		return nil, fmt.Errorf("empty primary host for site %q", sitePath)
	}
	if err := addHost(primaryHost, "primary"); err != nil {
		return nil, err
	}

	for lang, raw := range cfg.LanguageDomains {
		target, ok := internal.ParseLanguageDomainTarget(raw)
		if !ok || target == nil || target.NormalizedHost == "" {
			continue
		}
		// `language_domains.default` is another way to define the primary host.
		// Treat it as the same host source and do not flag it as an internal duplicate.
		if lang == "default" && target.NormalizedHost == primaryHost {
			continue
		}
		if err := addHost(target.NormalizedHost, "language_domains."+lang); err != nil {
			return nil, err
		}
	}

	return hosts, nil
}

func latestTreeModTime(root string) (time.Time, error) {
	var latest time.Time
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			return infoErr
		}
		if mt := info.ModTime(); mt.After(latest) {
			latest = mt
		}
		return nil
	})
	return latest, err
}

func waitForPathQuiet(root string, quietFor, maxWait time.Duration) bool {
	deadline := time.Now().Add(maxWait)
	for {
		latest, err := latestTreeModTime(root)
		if err == nil && !latest.IsZero() && time.Since(latest) >= quietFor {
			return true
		}
		if err != nil && !os.IsNotExist(err) {
			log.Printf("warning: unable to inspect path quiet state %q: %v", root, err)
			return false
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func isConfigStableForHotAdd(configPath string, stabilizationLag time.Duration) (bool, error) {
	stat, err := os.Stat(configPath)
	if err != nil {
		return false, err
	}
	return time.Since(stat.ModTime()) >= stabilizationLag, nil
}

type siteConfigEntry struct {
	sitePath   string
	configPath string
}

func listSiteConfigs(sitesRoot string) ([]siteConfigEntry, error) {
	matches, err := filepath.Glob(filepath.Join(sitesRoot, "*"))
	if err != nil {
		return nil, err
	}

	sort.Strings(matches)
	entries := make([]siteConfigEntry, 0, len(matches))

	for _, sitePath := range matches {
		info, err := os.Lstat(sitePath)
		if err != nil {
			if !os.IsNotExist(err) {
				log.Printf("warning: failed to stat site path %q: %v", sitePath, err)
			}
			continue
		}

		isSymlink := info.Mode()&os.ModeSymlink != 0
		if !info.IsDir() || isSymlink {
			continue
		}

		configPath := filepath.Join(sitePath, "config.toml")
		if _, err := os.Stat(configPath); err != nil {
			continue
		}

		entries = append(entries, siteConfigEntry{
			sitePath:   sitePath,
			configPath: configPath,
		})
	}

	return entries, nil
}

type siteSymlinkAlias struct {
	sitePath string
	realPath string
	host     string
}

func listSiteSymlinkAliases(sitesRoot string) ([]siteSymlinkAlias, error) {
	matches, err := filepath.Glob(filepath.Join(sitesRoot, "*"))
	if err != nil {
		return nil, err
	}

	sort.Strings(matches)
	aliases := make([]siteSymlinkAlias, 0, len(matches))

	for _, sitePath := range matches {
		info, err := os.Lstat(sitePath)
		if err != nil {
			if !os.IsNotExist(err) {
				log.Printf("warning: failed to stat site symlink %q: %v", sitePath, err)
			}
			continue
		}
		if info.Mode()&os.ModeSymlink == 0 {
			continue
		}

		configPath := filepath.Join(sitePath, "config.toml")
		if _, err := os.Stat(configPath); err != nil {
			continue
		}

		realPath, err := filepath.EvalSymlinks(sitePath)
		if err != nil || realPath == "" {
			continue
		}

		host := internal.NormalizeHost(filepath.Base(sitePath))
		if host == "" {
			continue
		}

		aliases = append(aliases, siteSymlinkAlias{
			sitePath: sitePath,
			realPath: realPath,
			host:     host,
		})
	}

	return aliases, nil
}
