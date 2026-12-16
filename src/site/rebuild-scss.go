package site

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/tdewolff/minify/v2"
	"github.com/tdewolff/minify/v2/css"
	"github.com/wellington/go-libsass"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

var rebuildSCSSMutex sync.Mutex
var cssMinifier *minify.M

// compileSCSS compiles entry into memory; outDir is used only for image build paths.
func compileSCSS(entry string, outDir string, path string, config *types.Config) ([]byte, error) {
	reader, err := os.Open(entry)
	if err != nil {
		return nil, fmt.Errorf("can't open scss entry file %s: %s", entry, err.Error())
	}
	defer reader.Close()
	var out bytes.Buffer
	compilation, err := libsass.New(&out, reader,
		libsass.IncludePaths([]string{path}),
		libsass.ImgDir(filepath.Join(path, config.Scss.ImagesPath)),
		libsass.ImgBuildDir(filepath.Join(outDir, config.Scss.ImagesPath)),
	)
	if err != nil {
		return nil, fmt.Errorf("error compiling scss %s: %s", entry, err.Error())
	}
	if err := compilation.Run(); err != nil {
		return nil, fmt.Errorf("error compiling scss %s: %s", entry, err.Error())
	}
	return out.Bytes(), nil
}

func minifyCSS(data []byte) ([]byte, error) {
	if cssMinifier == nil {
		cssMinifier = minify.New()
		cssMinifier.AddFunc("text/css", css.Minify)
	}
	out := bytes.NewBuffer(make([]byte, 0, len(data)))
	if err := cssMinifier.Minify("text/css", out, bytes.NewReader(data)); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func RebuildSCSS(path string, config *types.Config) error {
	rebuildSCSSMutex.Lock()
	defer rebuildSCSSMutex.Unlock()
	commentsEntry := strings.TrimSpace(internal.Config.Comments.CommentsScssTemplate)
	if commentsEntry != "" {
		commentsPath := filepath.Join(path, commentsEntry)
		if _, err := os.Stat(commentsPath); err == nil {
			cssBytes, err := compileSCSS(commentsPath, os.TempDir(), path, config)
			if err != nil {
				log.Println(err)
				return err
			}
			go internal.SyncCommentsThemeConfig(config.Hostname, string(cssBytes))
		} else if !os.IsNotExist(err) {
			log.Println(err)
			return err
		}
	}

	for _, entryBase := range config.Scss.Entries {
		entry := filepath.Join(path, entryBase)
		outName := strings.TrimSuffix(entryBase, filepath.Ext(entryBase)) + ".css"
		outDir := filepath.Join(path, "../public", config.Scss.Destination)
		outFile := filepath.Join(outDir, outName)
		if err := os.MkdirAll(outDir, 0755); err != nil {
			return fmt.Errorf("can't create out directory %s for compiled css: %s", outDir, err.Error())
		}
		cssBytes, err := compileSCSS(entry, outDir, path, config)
		if err != nil {
			log.Println(err)
			return err
		}
		if config.Scss.Minify {
			if cssBytes, err = minifyCSS(cssBytes); err != nil {
				return errors.New("can't minify " + outFile + ": " + err.Error())
			}
		}
		// ponytail: an empty result is treated as a failed build so the previous CSS keeps being served;
		// an entry that legitimately compiles to nothing would need an explicit opt-out.
		if len(bytes.TrimSpace(cssBytes)) == 0 {
			return fmt.Errorf("compiled css for %s is empty, keeping previous %s", entry, outFile)
		}
		if err := writeFileAtomic(outFile, cssBytes, 0644); err != nil {
			return fmt.Errorf("can't write compiled css %s: %s", outFile, err.Error())
		}
	}
	return nil
}
