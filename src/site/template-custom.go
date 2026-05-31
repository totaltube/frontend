package site

import (
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dop251/goja"
	"sersh.com/totaltube/frontend/geoip"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"

	"github.com/flosch/pongo2/v6"
	"github.com/pkg/errors"

	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/helpers"
)

type redirectRet struct {
	url  string
	code int
}

type proxyRet struct {
	url          string
	extraHeaders http.Header
}

func doProxy(url string, extraHeaders ...string) (r proxyRet) {
	r.url = url
	if len(extraHeaders) >= 2 {
		r.extraHeaders = make(http.Header)
		for i := 0; i+1 < len(extraHeaders); i += 2 {
			r.extraHeaders.Set(extraHeaders[i], extraHeaders[i+1])
		}
	}
	return
}

type customSendRet struct {
	data    []byte
	headers http.Header
	code    int
}

func doRedirect(url string, code ...int) (r redirectRet) {
	r.url = url
	r.code = 302
	if len(code) > 0 && code[0] == 301 {
		r.code = code[0]
	}
	return
}

type ErrSendResponse struct {
	Redirect string
	ProxyURL string
	JSON     any
	Text     string
	Code     int
	Data     []byte
	Headers  http.Header
}

func (e ErrSendResponse) Error() string {
	return "custom response"
}

func ParseCustomTemplate(name, path string, config *types.Config,
	customContext pongo2.Context, nocache bool, w http.ResponseWriter, r *http.Request) (parsed []byte, err error) {
	extensionFile := filepath.Join(path, "extensions/route-"+name+".js")
	var source = getJsSource(extensionFile)
	if len(source) == 0 {
		err = errors.New("source template " + extensionFile + " is empty or not exists")
		return
	}

	var v goja.Value
	v, err = runJsWithContext(map[string]any(customContext), config, nocache, true,
		name+":cacheKey", string(source)+" cacheKey()", name+":cacheKey")
	if err != nil {
		log.Println(err)
		return
	}
	hostName := customContext["host"].(string)
	cacheKey := "custom:" + hostName + ":" + name + ":" + v.String()
	v, err = runJsWithContext(map[string]any(customContext), config, nocache, true,
		name+":cacheTtl", string(source)+" cacheTtl()", name+":cacheTtl")
	if err != nil {
		log.Println(err)
		return
	}
	cacheTtl := time.Duration(v.ToInteger()) * time.Second
	var addDynamicFunctions = func(ctx pongo2.Context) {
		ctx["set_cookie"] = func(name string, value any, expire any) {
			var expires = time.Now().Add(time.Minute * 60)
			if e, ok := expire.(time.Time); ok {
				expires = e
			}
			if e, ok := expire.(time.Duration); ok {
				expires = time.Now().Add(e)
			}
			if e, ok := expire.(int64); ok {
				expires = time.Now().Add(time.Hour * 24 * time.Duration(e))
			}
			if e, ok := expire.(int); ok {
				expires = time.Now().Add(time.Hour * 24 * time.Duration(e))
			}
			var cookie = &http.Cookie{
				Path:    "/",
				Name:    name,
				Value:   fmt.Sprintf("%v", value),
				Expires: expires,
			}
			http.SetCookie(w, cookie)
		}
		headers := make(map[string]string)
		for k := range r.Header {
			headers[k] = r.Header.Get(k)
		}
		cookies := make(map[string]string)
		for _, cookie := range r.Cookies() {
			cookies[cookie.Name] = cookie.Value
		}
		ctx["cookies"] = cookies
		ctx["headers"] = headers
		ip := r.Context().Value(types.ContextKeyIp).(string)
		ctx["ip"] = ip

		ctx["country"] = func() string {
			country, _ := geoip.Country(net.ParseIP(ip))
			return country
		}
		ctx["country_group"] = func() types.CountryGroup {
			return internal.DetectCountryGroup(net.ParseIP(ip))
		}
		ctx["redirect_to"] = func(params ...any) {
			var url string
			var code = http.StatusFound
			if len(params) == 0 {
				return
			}
			if len(params) >= 1 {
				url = fmt.Sprintf("%v", params[0])
			}
			if len(params) >= 2 {
				code1, _ := strconv.ParseInt(fmt.Sprintf("%v", params[1]), 10, 32)
				code = int(code1)
				if code < 300 || code > 399 {
					code = http.StatusFound
				}
			}
			http.Redirect(w, r, url, code)
			if internal.Config.General.EnableAccessLog {
				log.Println("Redirected ", code, url)
			}
		}
		ctx["custom_send"] = func(params ...any) customSendRet {
			if len(params) == 0 {
				return customSendRet{code: http.StatusOK, data: []byte("")}
			}
			var data []byte
			var code = http.StatusOK
			var headers = make(map[string]string)
			if len(params) >= 1 {
				if data1, ok := params[0].([]byte); ok {
					data = data1
				} else {
					data = fmt.Appendf(nil, "%v", params[0])
				}
			}
			k := ""
			v := ""
			for i := 1; i < len(params); i += 2 {
				if i+1 < len(params) {
					k = fmt.Sprintf("%v", params[i])
					v = fmt.Sprintf("%v", params[i+1])
					if k == "status" {
						code1, _ := strconv.ParseInt(v, 10, 32)
						code = int(code1)
						continue
					}
					headers[k] = v
				}
			}
			// Вместо прямой записи, создаем ErrSendResponse и выбрасываем его как исключение Goja
			var h http.Header
			if len(headers) > 0 {
				h = make(http.Header)
				for k, v := range headers {
					h.Set(k, v)
				}
			}
			return customSendRet{data: data, headers: h, code: code}
		}
	}
	addDynamicFunctions(customContext)
	// Adding custom functions to context
	var addCustomFunctions = func(c pongo2.Context) {
		c["add_header"] = func(name, value string) {
			if h, ok := c["_headers"].(http.Header); ok {
				h.Add(name, value)
				c["_headers"] = h
			} else {
				h := http.Header{}
				h.Add(name, value)
				c["_headers"] = h
			}
		}
		funcs := siteTemplates.getCustomFunctions(path)
		for funcName, funcSource := range funcs {
			fName := funcName
			fSource := funcSource
			c[fName] = func(args ...any) any {
				argsNames := make([]string, len(args))
				for i := range args {
					argsNames[i] = fmt.Sprintf("arg%d", i)
				}
				code := fSource + " " + fName + "(" + strings.Join(argsNames, ",") + ")"
				val, err := runJsWithContextArgs(map[string]any(c), config, nocache, false,
					"function:"+fName, code, "custom function "+fName+" for "+name+" "+path, args)
				if err != nil {
					log.Println(err)
					return nil
				}
				return val.Export()
			}
		}
	}

	var ctx pongo2.Context
	recreate := func() (parsed []byte, err error) {
		var prepareCtx map[string]any
		prepareCtx, err = func() (prepareCtx map[string]any, err error) {
			pv, err := runJsWithContext(map[string]any(customContext), config, nocache, true,
				name+":prepare", string(source)+" prepare()", name+":prepare")
			if err != nil {
				log.Println(err)
				return
			}
			if m, ok := pv.Export().(map[string]any); ok {
				prepareCtx = m
			}
			return
		}()
		if err != nil {
			return
		}
		if prepareCtx != nil {
			customContext.Update(prepareCtx)
		}
		ctx = generateContext(name, path, customContext)
		addCustomFunctions(ctx)
		//addDynamicFunctions(ctx)
		v, err = runJsWithContext(map[string]any(ctx), config, nocache, true,
			name+":render", string(source)+" render()", name+":render")
		if err != nil {
			// Перехватываем Goja-исключение, если оно является ErrSendResponse
			if gojaErr, ok := err.(*goja.Exception); ok {
				if sendErr, isSendErr := gojaErr.Value().Export().(ErrSendResponse); isSendErr {
					err = sendErr // Пробрасываем нашу кастомную ошибку дальше
					return
				}
			}
			log.Println(err)
			return
		}
		if ret, ok := v.Export().(map[string]any); ok {
			// if render() returns object - output it as json
			e := ErrSendResponse{JSON: ret}
			if h, ok := ctx["_headers"].(http.Header); ok {
				e.Headers = h
			}
			err = e
			return
		}
		if ret, ok := v.Export().(string); ok {
			// if render() returns string - output it as is
			parsed = []byte(ret)
			e := ErrSendResponse{Text: ret}
			if h, ok := ctx["_headers"].(http.Header); ok {
				e.Headers = h
			}
			err = e
			return
		}
		if ret, ok := v.Export().([]byte); ok {
			parsed = ret
			e := ErrSendResponse{Data: ret}
			if h, ok := ctx["_headers"].(http.Header); ok {
				e.Headers = h
			}
			err = e
			return
		}
		if ret, ok := v.Export().(customSendRet); ok {
			e := ErrSendResponse{Data: ret.data, Headers: ret.headers, Code: ret.code}
			err = e
			return
		}
		if ret, ok := v.Export().([]any); ok {
			e := ErrSendResponse{JSON: ret}
			if h, ok := ctx["_headers"].(http.Header); ok {
				e.Headers = h
			}
			err = e
			return
		}
		if ret, ok := v.Export().(redirectRet); ok {
			e := ErrSendResponse{Redirect: ret.url, Code: ret.code}
			if h, ok := ctx["_headers"].(http.Header); ok {
				e.Headers = h
			}
			err = e
			return
		}
		if ret, ok := v.Export().(proxyRet); ok {
			e := ErrSendResponse{ProxyURL: ret.url, Headers: ret.extraHeaders}
			err = e
			return
		}
		var template *pongo2.Template
		template, err = GetTemplate("custom-"+name, path)
		if err != nil {
			return
		}
		parsed, err = template.ExecuteBytes(ctx)
		if err != nil {
			return
		}
		if config.General.MinifyHtml {
			parsed, err = helpers.MinifyBytes(parsed)
			if err != nil {
				log.Println("can't minify html:", err, name, path, config.Hostname)
			}
		}
		return
	}

	if cacheTtl > 0 {
		if parsed, err = db.GetCachedTimeout(cacheKey, cacheTtl, time.Duration(math.Max(float64(time.Second*5), float64(cacheTtl/2))), recreate, nocache); err != nil {
			return
		}
		c := generateContext(name, path, customContext)
		addCustomFunctions(c)
		//addDynamicFunctions(c)
		parsed = InsertDynamic(parsed, path, c)
		parsed = postHook(parsed, name, path, config, c, nocache)
		return
	}
	if parsed, err = recreate(); err != nil {
		return
	}
	addDynamicFunctions(ctx)
	parsed = InsertDynamic(parsed, path, ctx)
	parsed = postHook(parsed, name, path, config, ctx, nocache)
	return
}
