package types

import "net/netip"

// Search PoW difficulty bounds. Values outside this range are rejected at
// config load and at token verification, so a misconfiguration can neither
// make the proof trivially easy nor hang browsers with absurd work.
const (
	SearchPowMinDifficulty = 8
	SearchPowMaxDifficulty = 28
)

// SearchPowRule is one ordered rule of the search PoW policy. The first
// matching rule wins. Empty match fields mean "match anything" (fallback rule);
// a rule with several fields matches only when all of them match.
type SearchPowRule struct {
	Action     string   `toml:"action"`
	Countries  []string `toml:"countries"`
	Cidrs      []string `toml:"cidrs"`
	Difficulty int      `toml:"difficulty"`
}

// SearchPowCompiledRule carries the same rule with CIDRs pre-parsed once at
// config load, so request-time evaluation stays allocation-light.
type SearchPowCompiledRule struct {
	SearchPowRule
	Prefixes []netip.Prefix `toml:"-"`
}
