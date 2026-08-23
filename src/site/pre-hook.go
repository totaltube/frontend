package site

import (
	"log"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dop251/goja"
	"github.com/flosch/pongo2/v6"

	"sersh.com/totaltube/frontend/types"
)

// RunPreHooks executes matching extensions/prehook-*.js scripts for routeName.
// The first script whose render() produces a response wins; the rest are
// skipped. Missing files, JS errors and unknown return types fail open
// (handled = false) so a broken hook can never take the page down.
func RunPreHooks(w http.ResponseWriter, r *http.Request, routeName, path string, config *types.Config, customContext pongo2.Context) (resp ErrSendResponse, handled bool) {
	if routeName == "" || path == "" {
		return ErrSendResponse{}, false
	}
	matches, err := filepath.Glob(filepath.Join(path, "extensions", "prehook-*.js"))
	if err != nil || len(matches) == 0 {
		return ErrSendResponse{}, false
	}
	nocache := false
	if config != nil && config.Params.Nocache != "" {
		nocache, _ = strconv.ParseBool(r.URL.Query().Get(config.Params.Nocache))
	}
	for _, file := range matches {
		source := getJsSource(file)
		if len(source) == 0 {
			continue
		}
		fileRoute := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(file), "prehook-"), ".js")
		if !prehookAppliesTo(source, fileRoute, routeName, config, nocache, customContext) {
			continue
		}
		resp, handled = runPrehookRender(file, source, routeName, path, config, nocache, customContext, w, r)
		if handled {
			return resp, true
		}
	}
	return ErrSendResponse{}, false
}

func prehookAppliesTo(source []byte, fileRoute, routeName string, config *types.Config, nocache bool, customContext pongo2.Context) bool {
	v, err := runJsWithContext(map[string]any(customContext), config, nocache, false,
		"prehook:"+fileRoute+":routes",
		string(source)+"\n;(typeof routes === 'function' ? routes() : null)",
		"prehook routes() "+fileRoute)
	if err != nil {
		log.Println("prehook routes():", fileRoute, err)
		return fileRoute == routeName
	}
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return fileRoute == routeName
	}
	switch names := v.Export().(type) {
	case []any:
		if len(names) == 0 {
			return fileRoute == routeName
		}
		for _, item := range names {
			if s, ok := item.(string); ok && s == routeName {
				return true
			}
		}
		return false
	case string:
		if names == "" {
			return fileRoute == routeName
		}
		return names == routeName
	default:
		return fileRoute == routeName
	}
}

func runPrehookRender(file string, source []byte, routeName, path string, config *types.Config, nocache bool, customContext pongo2.Context, w http.ResponseWriter, r *http.Request) (ErrSendResponse, bool) {
	ctx := generateContext("prehook/"+routeName, path, customContext)
	addRouteScriptFunctions(ctx, w, r)
	addCustomFunctions(ctx, "prehook/"+routeName, path, config, nocache)
	v, err := runJsWithContext(map[string]any(ctx), config, nocache, true,
		"prehook:"+filepath.Base(file)+":render",
		string(source)+"\nrender()",
		"prehook render() "+filepath.Base(file))
	if err != nil {
		if gojaErr, ok := err.(*goja.Exception); ok {
			if sendErr, isSendErr := gojaErr.Value().Export().(ErrSendResponse); isSendErr {
				return sendErr, true
			}
		}
		log.Println("prehook render():", file, err)
		return ErrSendResponse{}, false
	}
	headers, _ := ctx["_headers"].(http.Header)
	return interpretRenderValue(v, headers)
}
