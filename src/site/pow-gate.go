package site

import (
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/flosch/pongo2/v6"

	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/pow"
)

// addPowGateFunction exposes require_pow(options) to custom-route scripts and
// the is_se_bot() crawler-range check used to exempt search engines from it.
//
//	var pending = require_pow({bits: 26, ttl: 0})
//	if (pending) return pending
//
// It returns nil when the request already carries a valid proof; otherwise it
// returns a custom_send payload (403 + no-store + noindex + solver HTML) that
// render() must return verbatim. The proof travels in the reserved _sp query
// parameter after the browser solves the challenge.
//
// Options:
//   - bits: PoW difficulty, clamped to [8..28]; higher means a slower solve.
//     Defaults to pow.DefaultDifficulty when missing or invalid.
//   - ttl:  seconds the proof stays valid; 0 (default) limits the proof to
//     the current click (short floor window for the solve round-trip).
//
// Intended for dynamic custom routes and prehooks (cacheTtl = 0): a challenge
// page must never be stored in the page cache. An empty global PoW secret
// fails open so misconfiguration can never take routes down.
func addPowGateFunction(ctx pongo2.Context, w http.ResponseWriter, r *http.Request, ip string) {
	ctx["require_pow"] = func(options map[string]any) any {
		bits := 0
		ttl := 0
		if options != nil {
			bits, _ = strconv.Atoi(fmt.Sprintf("%v", options["bits"]))
			ttl, _ = strconv.Atoi(fmt.Sprintf("%v", options["ttl"]))
		}
		cfg := pow.GateConfig(time.Duration(ttl) * time.Second)
		if cfg.Secret == "" {
			log.Println("require_pow: search_pow_secret is not configured, gate skipped")
			return nil
		}
		if bits <= 0 {
			bits = pow.DefaultDifficulty
		}
		if pow.GateCheck(w, r, cfg, pow.BoundDifficulty(bits)) {
			return nil
		}
		html := pow.GateChallenge(w, r, bits, cfg)
		h := make(http.Header)
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Cache-Control", "private,no-store")
		h.Set("X-Robots-Tag", "noindex,nofollow")
		return customSendRet{data: html, headers: h, code: http.StatusForbidden}
	}
	// IP-range checks against sefinek trusted-ips-whitelist feeds (plus the
	// minion whitelist for is_se_bot). Errors fail closed (false) so a
	// lookup hiccup never skips a calling gate.
	bindIPCheck := func(name string, check func(string) (bool, error)) {
		ctx[name] = func() bool {
			ok, err := check(ip)
			return err == nil && ok
		}
	}
	bindIPCheck("is_se_bot", db.CheckIfSeBot)
	bindIPCheck("is_ai_bot", db.CheckIfAIBot)
	bindIPCheck("is_monitoring_bot", db.CheckIfMonitoringBot)
	bindIPCheck("is_infrastructure_bot", db.CheckIfInfrastructureBot)
}
