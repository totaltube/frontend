package site

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"

	"sersh.com/totaltube/frontend/types"

	"github.com/evanw/esbuild/pkg/api"
)

var rebuildJSMutex sync.Mutex

func RebuildJS(path string, config *types.Config) error {
	rebuildJSMutex.Lock()
	defer rebuildJSMutex.Unlock()
	var entryFiles = make([]string, 0, len(config.Javascript.Entries))
	for _, e := range config.Javascript.Entries {
		entryFile := filepath.Join(path, e)
		if _, err := os.Stat(entryFile); err != nil {
			err := fmt.Errorf("can't access entry file %s: %s", entryFile, err.Error())
			return err
		}
		entryFiles = append(entryFiles, entryFile)
	}
	outDir := filepath.Join(path, "../public")
	if config.Javascript.Destination != "" {
		outDir = filepath.Join(outDir, config.Javascript.Destination)
	}
	if err := os.MkdirAll(outDir, 0755); err != nil {
		err := fmt.Errorf("can't create out directory for javascript bundle: %s", err.Error())
		return err
	}
	configJson, err := json.MarshalIndent(config, "", "   ")
	if err != nil {
		log.Println(err)
	}
	configJson, err = json.Marshal(string(configJson))
	if err != nil {
		log.Println(err)
	}
	result := api.Build(api.BuildOptions{
		EntryPoints:       entryFiles,
		Outdir:            outDir,
		Define:            map[string]string{"CONFIG": string(configJson), "process.env.NODE_ENV": "production"},
		Bundle:            true,
		Write:             false,
		LogLevel:          api.LogLevelInfo,
		Target:            api.ES2019,
		Platform:          api.PlatformBrowser,
		MinifyWhitespace:  config.Javascript.Minify,
		MinifyIdentifiers: config.Javascript.Minify,
		MinifySyntax:      config.Javascript.Minify,
		Loader: map[string]api.Loader{
			".gif":   api.LoaderFile,
			".jpg":   api.LoaderFile,
			".jpeg":  api.LoaderFile,
			".webp":  api.LoaderFile,
			".png":   api.LoaderFile,
			".svg":   api.LoaderText,
			".woff2": api.LoaderFile,
			".woff":  api.LoaderFile,
			".ttf":   api.LoaderFile,
		},
	})
	for _, m := range result.Errors {
		if m.Location != nil {
			log.Println("Error in", m.Location.File, m.Location.Line, ":", m.Text)
		} else {
			log.Println("Error:", m.Text)
		}
	}
	for _, m := range result.Warnings {
		if m.Location != nil {
			log.Println("Warning in", m.Location.File, m.Location.Line, ":", m.Text)
		} else {
			log.Println("Warning:", m.Text)
		}
	}
	if len(result.Errors) > 0 {
		return fmt.Errorf("javascript build failed with %d error(s), keeping previous bundle", len(result.Errors))
	}
	for _, f := range result.OutputFiles {
		if err := os.MkdirAll(filepath.Dir(f.Path), 0755); err != nil {
			return fmt.Errorf("can't create directory for %s: %s", f.Path, err.Error())
		}
		if err := writeFileAtomic(f.Path, f.Contents, 0644); err != nil {
			return fmt.Errorf("can't write javascript bundle %s: %s", f.Path, err.Error())
		}
	}
	return nil
}
