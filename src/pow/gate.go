package pow

import (
	"net/http"
	"time"

	"sersh.com/totaltube/frontend/internal"
)

// Route-level proof-of-work gates (site require_pow) share the challenge
// protocol and the verify endpoint with the search gate but are always active
// and take their difficulty/lifetime from the calling script.

// GateProofTTLFloor is the effective proof lifetime for ttl=0 gates: long
// enough for the solve -> verify -> redirect round-trip, short enough that a
// solved click does not unlock other clicks.
const GateProofTTLFloor = 90 * time.Second

// GateConfig returns the signing configuration for route-level gates. Gates
// ignore the search PoW mode; they share the global secret and challenge TTL.
func GateConfig(proofTTL time.Duration) Config {
	if proofTTL < GateProofTTLFloor {
		proofTTL = GateProofTTLFloor
	}
	challengeTTL := time.Duration(internal.Config.General.SearchPowChallengeTTL)
	if challengeTTL <= 0 {
		challengeTTL = 2 * time.Minute
	}
	return Config{
		Mode:         ModeEnforce,
		Secret:       internal.Config.General.SearchPowSecret,
		ChallengeTTL: challengeTTL,
		ProofTTL:     proofTTL,
	}
}

// GateCheck reports whether the request carries a valid proof token for its
// exact URL solved at >= minDifficulty. The reserved parameter is stripped
// from the URL either way, so it never reaches cache keys or canonical output.
// The proof may arrive either in the query string or stashed in the request
// context when the outer router stripped it before the route could run.
func GateCheck(w http.ResponseWriter, r *http.Request, cfg Config, minDifficulty int) bool {
	proof := r.URL.Query().Get(ProofParamName)
	if proof == "" {
		proof = ProofFromContext(r)
	}
	stripProofParam(r)
	if proof == "" || cfg.Secret == "" {
		return false
	}
	now := time.Now()
	return VerifyGateProof(cfg, proof, requestHost(r), r.URL.Path, r.URL.RawQuery, sessionValue(r), now, minDifficulty) == nil
}

// GateChallenge ensures the browser session cookie exists, sets the response
// headers for the interstitial and returns the solver page HTML bound to the
// current request URL.
func GateChallenge(w http.ResponseWriter, r *http.Request, difficulty int, cfg Config) []byte {
	session := ensureSession(w, r)
	ch := createChallenge(cfg, BoundDifficulty(difficulty), requestHost(r), r.URL.Path, r.URL.RawQuery, session, time.Now())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private,no-store")
	w.Header().Set("X-Robots-Tag", "noindex,nofollow")
	return ChallengePageBytes(ch)
}
