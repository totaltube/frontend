package site

import (
	"net/http"

	"github.com/dop251/goja"
)

// mergeHeaders copies src onto dst (src wins on conflict). Either may be nil.
func mergeHeaders(dst, src http.Header) http.Header {
	if src == nil {
		return dst
	}
	if dst == nil {
		dst = make(http.Header)
	}
	for k, vals := range src {
		for _, v := range vals {
			dst.Set(k, v)
		}
	}
	return dst
}

// interpretRenderValue maps a JS render() return value to an HTTP response.
// undefined/null/false (and a bare true) mean "not handled".
func interpretRenderValue(v goja.Value, extraHeaders http.Header) (ErrSendResponse, bool) {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return ErrSendResponse{}, false
	}
	exp := v.Export()
	if exp == nil {
		return ErrSendResponse{}, false
	}
	if _, ok := exp.(bool); ok {
		return ErrSendResponse{}, false
	}
	switch ret := exp.(type) {
	case string:
		return ErrSendResponse{Data: []byte(ret), Headers: extraHeaders, Code: http.StatusOK}, true
	case []byte:
		return ErrSendResponse{Data: ret, Headers: extraHeaders, Code: http.StatusOK}, true
	case customSendRet:
		code := ret.code
		if code == 0 {
			code = http.StatusOK
		}
		return ErrSendResponse{Data: ret.data, Headers: mergeHeaders(extraHeaders, ret.headers), Code: code}, true
	case redirectRet:
		return ErrSendResponse{Redirect: ret.url, Code: ret.code, Headers: extraHeaders}, true
	case proxyRet:
		return ErrSendResponse{ProxyURL: ret.url, Headers: mergeHeaders(extraHeaders, ret.extraHeaders)}, true
	case map[string]any:
		return ErrSendResponse{JSON: ret, Headers: extraHeaders}, true
	case []any:
		return ErrSendResponse{JSON: ret, Headers: extraHeaders}, true
	default:
		return ErrSendResponse{}, false
	}
}
