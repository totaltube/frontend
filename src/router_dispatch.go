package main

import (
	"net"
	"net/http"
	"strings"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/pow"
)

func normalizeHostHeader(hostHeader string) string {
	hostHeader = strings.TrimSpace(hostHeader)
	if hostHeader == "" {
		return ""
	}
	normalizedHost := internal.NormalizeHost(hostHeader)
	// Prefer proper host parsing if a port is present (handles IPv6 like "[::1]:8080")
	if _, _, err := net.SplitHostPort(hostHeader); err == nil {
		if h, _, err2 := net.SplitHostPort(hostHeader); err2 == nil {
			normalizedHost = internal.NormalizeHost(h)
		}
	}
	return normalizedHost
}

func extractClientIP(r *http.Request) string {
	ip := strings.TrimSpace(r.Header.Get(internal.Config.General.RealIpHeader))
	if ip == "" {
		ip = strings.TrimSpace(r.RemoteAddr)
	}
	if ip == "" {
		return "127.0.0.1"
	}
	// X-Forwarded-For may contain a list. We always use the first hop.
	if comma := strings.Index(ip, ","); comma >= 0 {
		ip = strings.TrimSpace(ip[:comma])
	}
	// RemoteAddr is often in host:port form.
	if host, _, err := net.SplitHostPort(ip); err == nil {
		ip = host
	}
	ip = strings.Trim(ip, "[]")
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return "127.0.0.1"
	}
	if parsed.IsLoopback() {
		return "127.0.0.1"
	}
	return parsed.String()
}

func isOutRoutePath(path, outRoute string) bool {
	outRoute = strings.TrimSpace(outRoute)
	if outRoute == "" || outRoute == "-" {
		return false
	}
	if path == outRoute {
		return true
	}
	if outRoute != "/" && strings.TrimRight(path, "/") == outRoute {
		return true
	}
	return false
}

// dispatchHostRequest routes a request to its host handler. The PoW verify
// endpoint bypasses the outer global throttle (it has its own pool).
// Everything else — including search — goes through the global throttle.
// A leftover _sp proof param is stripped (and stashed) so require_pow / prehooks
// can still read it and it cannot leak into caches or canonical URLs.
func dispatchHostRequest(w http.ResponseWriter, r *http.Request, normalizedHost string,
	hostsMap map[string]http.Handler, outRoutes map[string]string, specs map[string]*hostPowSpec,
	globalThrottle func(http.Handler) http.Handler) {
	handler := hostsMap[normalizedHost]
	if handler == nil {
		http.NotFound(w, r)
		return
	}
	outRoute := outRoutes[normalizedHost]
	if isOutRoutePath(r.URL.Path, outRoute) {
		handler.ServeHTTP(w, r)
		return
	}
	if spec := specs[normalizedHost]; spec != nil && r.URL.Path == spec.verifyPath {
		handler.ServeHTTP(w, r)
		return
	}
	pow.StripProofParam(r)
	if globalThrottle != nil {
		globalThrottle(handler).ServeHTTP(w, r)
	} else {
		handler.ServeHTTP(w, r)
	}
}
