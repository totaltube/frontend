//go:build linux || darwin || freebsd
// +build linux darwin freebsd

package main

var CLI struct {
	Install   struct{} `cmd:"" help:"install totaltube-frontend"`
	Start     struct{} `cmd:"" help:"Start totaltube-frontend" hidden:""`
	Child     struct{} `cmd:"" help:"Internal command to spawn the worker" hidden:""`
	Translate struct {
		Domains []string `name:"domains" short:"d" help:"Domains to translate, can be specified multiple times (default: all multi-language sites)"`
		Langs   []string `name:"langs" short:"l" help:"Languages to translate to, can be specified multiple times (default: all from site config)"`
		Force   bool     `name:"force" short:"f" help:"Force translation even if site is not multi-language; skip translation memory. Requires --domains."`
	} `cmd:"" help:"Translate site template strings using AI"`
	CleanupSites struct {
		Apply bool `name:"apply" help:"Actually remove unused site directories and symlinks (default: dry-run)"`
	} `cmd:"" name:"cleanup-sites" help:"Remove unused site directories and symlinks from the sites path"`
	Config string `name:"config" short:"c" type:"path" help:"location of totaltube frontend config.toml" env:"TTF_CONFIG_PATH" default:"/var/lib/totaltube-frontend/config.toml" predictor:"toml"`
}
