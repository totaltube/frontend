package site

import (
	"fmt"
	"log"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja/parser"

	"github.com/brianvoe/gofakeit/v6"
	"github.com/dop251/goja"
	"github.com/dop251/goja_nodejs/console"
	"github.com/dop251/goja_nodejs/require"
	url2 "github.com/dop251/goja_nodejs/url"

	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/helpers"
	"sersh.com/totaltube/frontend/types"
)

var gojaVmPool = sync.Pool{
	New: func() any {
		vm := goja.New()
		vm.SetParserOptions(parser.WithDisableSourceMaps)
		var gojaRegistry = new(require.Registry)
		gojaRegistry.Enable(vm)
		console.Enable(vm)
		url2.Enable(vm)
		var err error
		err = vm.Set("cache", func(cacheKey string, timeout string, recreate func() string) string {
			if !strings.HasPrefix(cacheKey, "in:") {
				cacheKey = "in:goja:" + cacheKey
			}
			timeoutDuration := types.ParseHumanDuration(timeout)
			var res []byte
			res, err = db.GetCachedTimeout(cacheKey, timeoutDuration, 0, func() (res []byte, err error) {
				defer func() {
					if err1 := recover(); err1 != nil {
						log.Println(err1)
						res = []byte{}
						err = err1.(error)
					}
				}()
				recreateRes := recreate()
				res = []byte(recreateRes)
				return
			}, false)
			if err != nil {
				log.Println(err)
				return ""
			}
			return string(res)
		})
		if err != nil {
			panic(err)
		}
		err = vm.Set("faker", faker)
		if err != nil {
			panic(err)
		}
		return vm
	},
}

var jsSourceMutex sync.RWMutex
var jsProgramMutex sync.RWMutex

var jsPrograms = make(map[string]*goja.Program)

var jsSources = make(map[string]struct {
	Source       []byte
	LastModified time.Time
})

func getJsSource(path string) []byte {
	jsSourceMutex.RLock()
	existing, ok := jsSources[path]
	jsSourceMutex.RUnlock()

	if ok {
		if info, err := os.Stat(path); err != nil {
			log.Println("can't open", path, ":", err)
			return []byte{}
		} else if !info.ModTime().After(existing.LastModified) {
			return existing.Source
		}
	}

	jsSourceMutex.Lock()
	defer jsSourceMutex.Unlock()

	// Double check after acquiring write lock
	if existing, ok = jsSources[path]; ok {
		if info, err := os.Stat(path); err != nil {
			log.Println("can't open", path, ":", err)
			return []byte{}
		} else if !info.ModTime().After(existing.LastModified) {
			return existing.Source
		}
	}

	var n = struct {
		Source       []byte
		LastModified time.Time
	}{}
	if info, err := os.Stat(path); err != nil {
		log.Println("can't open", path, ":", err)
		return []byte{}
	} else {
		n.LastModified = info.ModTime()
	}
	n.Source, _ = os.ReadFile(path)
	jsSources[path] = n
	return n.Source
}

var faker = gofakeit.NewCrypto()

func getJsProgram(name string, code string) (program *goja.Program, err error) {
	hash := helpers.Md5Hash(code)
	key := name + ":" + hash

	jsProgramMutex.RLock()
	program, ok := jsPrograms[key]
	jsProgramMutex.RUnlock()
	if ok {
		return program, nil
	}

	program, err = goja.Compile(name, code, false)
	if err != nil {
		log.Println("Failed to compile JS program:", err)
		return nil, err
	}

	jsProgramMutex.Lock()
	defer jsProgramMutex.Unlock()

	// Double check
	if p, ok := jsPrograms[key]; ok {
		return p, nil
	}

	jsPrograms[key] = program
	return program, nil
}

func runJsProgram(vm *goja.Runtime, program *goja.Program, scope string) (v goja.Value, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("js panic in %s: %v", scope, r)
			log.Printf("%v\nStack: %s", err, debug.Stack())
			v = nil
		}
	}()
	return vm.RunProgram(program)
}

// makeContextProxy creates a goja Proxy that lazily resolves context variables.
// data is the primary lookup map; config/fetch/nocache are always available.
// If withRedirect is true, the "redirect" variable resolves to doRedirect.
func makeContextProxy(vm *goja.Runtime, data map[string]any, config *types.Config, nocache bool, withRedirect bool) goja.Proxy {
	return vm.NewProxy(vm.NewObject(), &goja.ProxyTrapConfig{
		Get: func(target *goja.Object, property string, receiver goja.Value) goja.Value {
			if val, ok := data[property]; ok {
				return vm.ToValue(val)
			}
			switch property {
			case "config":
				return vm.ToValue(config)
			case "fetch":
				return vm.ToValue(helpers.SiteFetch(config))
			case "nocache":
				return vm.ToValue(nocache)
			case "redirect":
				if withRedirect {
					return vm.ToValue(doRedirect)
				}
			case "proxy":
				if withRedirect {
					return vm.ToValue(doProxy)
				}
			}
			return goja.Undefined()
		},
		Has: func(target *goja.Object, property string) bool {
			if _, ok := data[property]; ok {
				return true
			}
			if property == "config" || property == "fetch" || property == "nocache" {
				return true
			}
			return withRedirect && (property == "redirect" || property == "proxy")
		},
	})
}

// runJsWithContextArgs gets a VM from pool, sets up a lazy-loading proxy over data,
// binds positional args as arg0/arg1/..., runs code wrapped in with(ctx){...}, returns VM to pool.
func runJsWithContextArgs(data map[string]any, config *types.Config, nocache bool, withRedirect bool,
	programKey, code, scope string, args []any) (v goja.Value, err error) {
	vm := gojaVmPool.Get().(*goja.Runtime)
	defer func() {
		_ = vm.Set("ctx", goja.Undefined())
		for i := range args {
			_ = vm.Set(fmt.Sprintf("arg%d", i), goja.Undefined())
		}
		gojaVmPool.Put(vm)
	}()
	proxy := makeContextProxy(vm, data, config, nocache, withRedirect)
	_ = vm.Set("ctx", proxy)
	for i, arg := range args {
		_ = vm.Set(fmt.Sprintf("arg%d", i), arg)
	}
	var program *goja.Program
	program, err = getJsProgram(programKey, "with(ctx) { "+code+" }")
	if err != nil {
		return
	}
	return runJsProgram(vm, program, scope)
}

// runJsWithContext is like runJsWithContextArgs with no positional arguments.
func runJsWithContext(data map[string]any, config *types.Config, nocache bool, withRedirect bool,
	programKey, code, scope string) (goja.Value, error) {
	return runJsWithContextArgs(data, config, nocache, withRedirect, programKey, code, scope, nil)
}
