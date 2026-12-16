package site

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

func newScssTestSite(t *testing.T, mainScss string) (scssDir string, outFile string, config *types.Config) {
	t.Helper()
	oldConfig := internal.Config
	internal.Config = &internal.ConfigT{}
	t.Cleanup(func() { internal.Config = oldConfig })
	root := t.TempDir()
	scssDir = filepath.Join(root, "scss")
	if err := os.MkdirAll(scssDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scssDir, "main.scss"), []byte(mainScss), 0644); err != nil {
		t.Fatal(err)
	}
	config = &types.Config{}
	config.Scss = types.ConfigScss{Entries: []string{"main.scss"}, ImagesPath: "images", Minify: true}
	return scssDir, filepath.Join(root, "public", "main.css"), config
}

func TestRebuildSCSSWritesCSS(t *testing.T) {
	scssDir, outFile, config := newScssTestSite(t, "$c: red;\nbody { color: $c; }\n")
	if err := RebuildSCSS(scssDir, config); err != nil {
		t.Fatalf("RebuildSCSS: %v", err)
	}
	got, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "color:red") {
		t.Fatalf("unexpected css: %q", got)
	}
	leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(outFile), ".main.css.tmp-*"))
	if len(leftovers) != 0 {
		t.Fatalf("temp files left behind: %v", leftovers)
	}
}

func TestRebuildSCSSFailureKeepsPreviousCSS(t *testing.T) {
	for name, src := range map[string]string{
		"syntax error": "body { color: red;\n",
		"empty output": "// nothing here\n",
	} {
		t.Run(name, func(t *testing.T) {
			scssDir, outFile, config := newScssTestSite(t, src)
			if err := os.MkdirAll(filepath.Dir(outFile), 0755); err != nil {
				t.Fatal(err)
			}
			previous := []byte("body{color:blue}")
			if err := os.WriteFile(outFile, previous, 0644); err != nil {
				t.Fatal(err)
			}
			if err := RebuildSCSS(scssDir, config); err == nil {
				t.Fatal("expected error")
			}
			got, err := os.ReadFile(outFile)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(previous) {
				t.Fatalf("previous css was modified: %q", got)
			}
		})
	}
}
