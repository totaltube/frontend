// Package searchpow implements a proof-of-work gate protecting the Search and
// SearchPagination routes of a site from scraping.
//
// Verified search-engine bots (db.CheckIfSeBot on the trusted context IP) are
// always exempt. Non-SE traffic is evaluated against an ordered rule list
// (first match wins); unmatched traffic falls back to a challenge. Valid
// proofs, exemptions and legacy mode=off traffic still consume the search work
// slot and the global limiter; challenge issuance and proof verification use
// their own pools and never consume global frontend slots. Fresh cached
// Search/SearchPagination pages are served before PoW with only the dedicated
// cached-search slot (see WithCachedSearch).
package pow

import (
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"time"

	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/geoip"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

const (
	// ProofParamName is the reserved query parameter carrying the proof token.
	// It is stripped from the URL before the Search handler and excluded from
	// the URL binding/canonical query.
	ProofParamName = "_sp"
	// VerifyPath is the per-site endpoint that validates a challenge + nonce
	// and returns a proof. It is served per host and is never a search route.
	VerifyPath = "/_sp_verify"
	// SessionCookieName binds challenges/proofs to a browser session (nonce
	// cookie). The IP is intentionally NOT bound.
	SessionCookieName = "ttf_sp_session"

	ModeOff     = "off"
	ModeEnforce = "enforce"

	ActionExempt    = "exempt"
	ActionChallenge = "challenge"

	// DefaultDifficulty is used when the config value is missing. It targets a
	// median solve time of roughly 0.7-0.9s on a desktop browser with the
	// pure-JS worker SHA-256. Measured with the exact worker.js on local V8
	// across random salts: d19 median 158ms/mean 140ms (too cheap for
	// scrapers); d21 median 728ms/mean 900ms; d22 mean 1483ms with high
	// variance. 21 was chosen for the initial rollout; mobile users (~3-9s)
	// stay inside the 2-minute challenge TTL. Tune after browser
	// benchmarking.
	DefaultDifficulty = 21

	// Retry-After values (seconds) for immediate 429 rejections.
	searchRetryAfter       = 5
	challengeRetryAfter    = 2
	verifyRetryAfter       = 2
	cachedSearchRetryAfter = 2
)

// Config is the effective search PoW policy for one site (global defaults
// merged with per-site overrides).
type Config struct {
	Mode         string
	Difficulty   int
	Secret       string
	ChallengeTTL time.Duration
	ProofTTL     time.Duration
	Rules        []types.SearchPowCompiledRule
}

// Resolve merges the global default policy with the per-site overrides.
// Only the mode can be overridden per site; all technical limits, difficulty
// and rules are global.
func Resolve(siteConfig *types.Config) Config {
	cfg := Config{
		Mode:         NormalizeMode(internal.Config.General.SearchPowMode),
		Difficulty:   BoundDifficulty(internal.Config.General.SearchPowDifficulty),
		Secret:       internal.Config.General.SearchPowSecret,
		ChallengeTTL: time.Duration(internal.Config.General.SearchPowChallengeTTL),
		ProofTTL:     time.Duration(internal.Config.General.SearchPowProofTTL),
		Rules:        internal.Config.General.SearchPowCompiledRules,
	}
	if siteConfig != nil && siteConfig.General.SearchPowMode != nil {
		cfg.Mode = NormalizeMode(*siteConfig.General.SearchPowMode)
	}
	if cfg.ChallengeTTL <= 0 {
		cfg.ChallengeTTL = 2 * time.Minute
	}
	if cfg.ProofTTL <= 0 {
		cfg.ProofTTL = 5 * time.Minute
	}
	if cfg.Mode == ModeEnforce && cfg.Secret == "" {
		// Fail open: a missing secret must not break sites. InitConfig logs
		// this condition once at startup.
		cfg.Mode = ModeOff
	}
	return cfg
}

// NormalizeMode maps any input to "off" or "enforce"; anything invalid is off.
func NormalizeMode(mode string) string {
	if strings.EqualFold(strings.TrimSpace(mode), ModeEnforce) {
		return ModeEnforce
	}
	return ModeOff
}

// BoundDifficulty clamps a difficulty value into the safe range so config
// cannot create trivial or absurd work.
func BoundDifficulty(d int) int {
	if d < types.SearchPowMinDifficulty {
		return types.SearchPowMinDifficulty
	}
	if d > types.SearchPowMaxDifficulty {
		return types.SearchPowMaxDifficulty
	}
	return d
}

// Decision is the outcome of the rule policy for non-search-engine traffic.
type Decision struct {
	Action     string // ActionExempt or ActionChallenge
	Difficulty int    // effective difficulty (challenge rule override or base)
	RuleIndex  int    // matched rule index; -1 for the fallback challenge
}

// Lookups are the injectable data sources used by rule evaluation. Only the
// country lookup has a production source; rules can therefore match on
// countries and CIDRs only.
type Lookups struct {
	Country func(net.IP) (string, error)
}

var errLookupUnavailable = errors.New("lookup unavailable")

// prodLookups wires the production data sources.
func prodLookups() Lookups {
	return Lookups{
		Country: geoip.Country,
	}
}

// policyLookups is the lookup provider used by the gate; a variable so tests
// can inject deterministic lookups.
var policyLookups = prodLookups

// Evaluate applies the ordered rule list to a request; the first matching rule
// wins. Empty match fields inside a rule match anything. When no rule is
// configured or matched, the fallback is a challenge with the base difficulty.
func Evaluate(cfg Config, ip string, lk Lookups) Decision {
	if lk.Country == nil {
		lk.Country = func(net.IP) (string, error) { return "", errLookupUnavailable }
	}
	parsedIP := net.ParseIP(ip)
	country, _ := lk.Country(parsedIP)
	for i, rule := range cfg.Rules {
		if !ruleMatches(rule, parsedIP, country) {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(rule.Action), ActionExempt) {
			return Decision{Action: ActionExempt, Difficulty: cfg.Difficulty, RuleIndex: i}
		}
		difficulty := cfg.Difficulty
		if rule.Difficulty >= types.SearchPowMinDifficulty && rule.Difficulty <= types.SearchPowMaxDifficulty {
			difficulty = rule.Difficulty
		}
		return Decision{Action: ActionChallenge, Difficulty: difficulty, RuleIndex: i}
	}
	return Decision{Action: ActionChallenge, Difficulty: cfg.Difficulty, RuleIndex: -1}
}

func ruleMatches(rule types.SearchPowCompiledRule, ip net.IP, country string) bool {
	if len(rule.Countries) > 0 {
		matched := false
		for _, c := range rule.Countries {
			if strings.EqualFold(strings.TrimSpace(c), country) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if len(rule.Prefixes) > 0 {
		if ip == nil {
			return false
		}
		addr, ok := netip.AddrFromSlice(ip)
		if !ok {
			return false
		}
		if addr.Is4In6() {
			// netip prefixes do not treat IPv4-mapped IPv6 as IPv4.
			addr = addr.Unmap()
		}
		matched := false
		for _, prefix := range rule.Prefixes {
			if prefix.Contains(addr) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

// Stats mirrors the counters reported by the minute debug stats log.
type Stats struct {
	ChallengesIssued   uint64
	ChallengesRejected uint64
	VerifyOk           uint64
	VerifyInvalid      uint64
	VerifyExpired      uint64
	VerifyRejected     uint64
	SeExempt           uint64
	RuleExempt         uint64
	ProofAccepted      uint64
	SearchActive       int64
	SearchRejected     uint64
	CachedHits         uint64
	CachedMisses       uint64
	CachedErrors       uint64
	CachedRejected     uint64
	CachedActive       int64
}

var (
	statsChallengesIssued   atomic.Uint64
	statsChallengesRejected atomic.Uint64
	statsVerifyOk           atomic.Uint64
	statsVerifyInvalid      atomic.Uint64
	statsVerifyExpired      atomic.Uint64
	statsVerifyRejected     atomic.Uint64
	statsSeExempt           atomic.Uint64
	statsRuleExempt         atomic.Uint64
	statsProofAccepted      atomic.Uint64
	statsSearchRejected     atomic.Uint64
	statsCachedHits         atomic.Uint64
	statsCachedMisses       atomic.Uint64
	statsCachedErrors       atomic.Uint64
	statsCachedRejected     atomic.Uint64
)

// StatsSnapshot returns a consistent-enough view of all PoW counters.
func StatsSnapshot() Stats {
	return Stats{
		ChallengesIssued:   statsChallengesIssued.Load(),
		ChallengesRejected: statsChallengesRejected.Load(),
		VerifyOk:           statsVerifyOk.Load(),
		VerifyInvalid:      statsVerifyInvalid.Load(),
		VerifyExpired:      statsVerifyExpired.Load(),
		VerifyRejected:     statsVerifyRejected.Load(),
		SeExempt:           statsSeExempt.Load(),
		RuleExempt:         statsRuleExempt.Load(),
		ProofAccepted:      statsProofAccepted.Load(),
		SearchActive:       searchActiveGauge(),
		SearchRejected:     statsSearchRejected.Load(),
		CachedHits:         statsCachedHits.Load(),
		CachedMisses:       statsCachedMisses.Load(),
		CachedErrors:       statsCachedErrors.Load(),
		CachedRejected:     statsCachedRejected.Load(),
		CachedActive:       cachedSearchActiveGauge(),
	}
}

// SeBotLookup is the verified search-engine bot check used for the always-on
// exemption. It is intentionally not configurable and never falls back to UA
// sniffing. It is a package variable so tests can inject a fake.
var SeBotLookup = db.CheckIfSeBot
