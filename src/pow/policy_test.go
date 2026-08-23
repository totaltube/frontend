package pow

import (
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

// TestMain pins the global config defaults used by every test in this package.
func TestMain(m *testing.M) {
	internal.Config = &internal.ConfigT{}
	internal.Config.General.SearchPowMode = ModeOff
	internal.Config.General.SearchPowDifficulty = 21
	internal.Config.General.SearchPowSecret = "test-secret"
	internal.Config.General.SearchPowChallengeInflight = 200
	internal.Config.General.SearchPowVerifyInflight = 50
	internal.Config.General.SearchPowSearchInflight = 10
	internal.Config.General.SearchPowChallengeTTL = types.Duration(2 * time.Minute)
	internal.Config.General.SearchPowProofTTL = types.Duration(5 * time.Minute)
	internal.Config.General.SearchPowCompiledRules = nil
	// Stub the SE-bot lookup so tests never touch the real bot-ranges DB
	// (which would trigger a multi-second cache recreation on first use).
	SeBotLookup = func(string) (bool, error) { return false, nil }
	os.Exit(m.Run())
}

func staticCountry(code string, err error) Lookups {
	return Lookups{Country: func(net.IP) (string, error) { return code, err }}
}

func rule(action string, difficulty int, countries, cidrs []string) types.SearchPowCompiledRule {
	r := types.SearchPowCompiledRule{SearchPowRule: types.SearchPowRule{
		Action:     action,
		Difficulty: difficulty,
		Countries:  countries,
		Cidrs:      cidrs,
	}}
	for _, raw := range cidrs {
		if p, err := netip.ParsePrefix(raw); err == nil {
			r.Prefixes = append(r.Prefixes, p)
		}
	}
	return r
}

func TestEvaluateFirstMatchWins(t *testing.T) {
	cfg := Config{Mode: ModeEnforce, Difficulty: 21, Rules: []types.SearchPowCompiledRule{
		rule("exempt", 0, []string{"CN"}, nil),
		rule("challenge", 22, nil, nil),
	}}
	d := Evaluate(cfg, "1.1.1.1", staticCountry("CN", nil))
	if d.Action != ActionExempt || d.RuleIndex != 0 {
		t.Fatalf("CN should be exempt by first rule, got %+v", d)
	}
	d = Evaluate(cfg, "8.8.8.8", staticCountry("US", nil))
	if d.Action != ActionChallenge || d.Difficulty != 22 || d.RuleIndex != 1 {
		t.Fatalf("US should hit the second (challenge, difficulty 22) rule, got %+v", d)
	}
}

func TestEvaluateFallbackChallenge(t *testing.T) {
	cfg := Config{Mode: ModeEnforce, Difficulty: 21}
	d := Evaluate(cfg, "8.8.8.8", staticCountry("US", nil))
	if d.Action != ActionChallenge || d.Difficulty != 21 || d.RuleIndex != -1 {
		t.Fatalf("no rules => fallback challenge with base difficulty, got %+v", d)
	}
}

func TestEvaluateEmptyRuleIsCatchAll(t *testing.T) {
	cfg := Config{Mode: ModeEnforce, Difficulty: 21, Rules: []types.SearchPowCompiledRule{
		rule("challenge", 0, nil, nil),
	}}
	d := Evaluate(cfg, "8.8.8.8", staticCountry("US", nil))
	if d.Action != ActionChallenge || d.Difficulty != 21 || d.RuleIndex != 0 {
		t.Fatalf("empty match fields must match everything, got %+v", d)
	}
}

func TestEvaluateCidr(t *testing.T) {
	cfg := Config{Mode: ModeEnforce, Difficulty: 21, Rules: []types.SearchPowCompiledRule{
		rule("exempt", 0, nil, []string{"1.2.3.0/24"}),
	}}
	if d := Evaluate(cfg, "1.2.3.4", staticCountry("US", nil)); d.Action != ActionExempt {
		t.Fatalf("IP inside CIDR should be exempt, got %+v", d)
	}
	if d := Evaluate(cfg, "1.2.4.4", staticCountry("US", nil)); d.Action != ActionChallenge {
		t.Fatalf("IP outside CIDR should be challenged, got %+v", d)
	}
	// IPv4-mapped IPv6 form of the same address
	if d := Evaluate(cfg, "::ffff:1.2.3.4", staticCountry("US", nil)); d.Action != ActionExempt {
		t.Fatalf("IPv4-mapped address inside CIDR should be exempt, got %+v", d)
	}
}

func TestEvaluateAllFieldsMustMatch(t *testing.T) {
	cfg := Config{Mode: ModeEnforce, Difficulty: 21, Rules: []types.SearchPowCompiledRule{
		rule("exempt", 0, []string{"CN"}, []string{"1.2.3.0/24"}),
	}}
	// Country matches but CIDR does not: rule must not match.
	if d := Evaluate(cfg, "8.8.8.8", staticCountry("CN", nil)); d.Action != ActionChallenge {
		t.Fatalf("country matches but CIDR does not: rule must not match, got %+v", d)
	}
	// CIDR matches but country does not: rule must not match.
	if d := Evaluate(cfg, "1.2.3.4", staticCountry("US", nil)); d.Action != ActionChallenge {
		t.Fatalf("CIDR matches but country does not: rule must not match, got %+v", d)
	}
	// Both match: exempt.
	if d := Evaluate(cfg, "1.2.3.4", staticCountry("CN", nil)); d.Action != ActionExempt {
		t.Fatalf("country and CIDR both match: rule must match, got %+v", d)
	}
}

func TestEvaluateRuleDifficultyBounds(t *testing.T) {
	base := Config{Mode: ModeEnforce, Difficulty: 21, Rules: []types.SearchPowCompiledRule{
		rule("challenge", 0, nil, nil),
	}}
	if d := Evaluate(base, "8.8.8.8", staticCountry("US", nil)); d.Difficulty != 21 {
		t.Fatalf("rule without difficulty must fall back to base difficulty, got %d", d.Difficulty)
	}
	over := base
	over.Rules = []types.SearchPowCompiledRule{rule("challenge", 100, nil, nil)}
	if d := Evaluate(over, "8.8.8.8", staticCountry("US", nil)); d.Difficulty != 21 {
		t.Fatalf("absurd rule difficulty must fall back to base, got %d", d.Difficulty)
	}
	low := base
	low.Rules = []types.SearchPowCompiledRule{rule("challenge", 3, nil, nil)}
	if d := Evaluate(low, "8.8.8.8", staticCountry("US", nil)); d.Difficulty != 21 {
		t.Fatalf("trivial rule difficulty must fall back to base, got %d", d.Difficulty)
	}
	ok := base
	ok.Rules = []types.SearchPowCompiledRule{rule("challenge", 8, nil, nil)}
	if d := Evaluate(ok, "8.8.8.8", staticCountry("US", nil)); d.Difficulty != 8 {
		t.Fatalf("in-range rule difficulty must be honored, got %d", d.Difficulty)
	}
}

func TestNormalizeMode(t *testing.T) {
	for in, want := range map[string]string{
		"":        ModeOff,
		"off":     ModeOff,
		"OFF":     ModeOff,
		"enforce": ModeEnforce,
		"Enforce": ModeEnforce,
		"bogus":   ModeOff,
		"  off  ": ModeOff,
	} {
		if got := NormalizeMode(in); got != want {
			t.Errorf("NormalizeMode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBoundDifficulty(t *testing.T) {
	if BoundDifficulty(0) != types.SearchPowMinDifficulty {
		t.Fatal("0 must clamp to min")
	}
	if BoundDifficulty(3) != types.SearchPowMinDifficulty {
		t.Fatal("below min must clamp to min")
	}
	if BoundDifficulty(100) != types.SearchPowMaxDifficulty {
		t.Fatal("above max must clamp to max")
	}
	if BoundDifficulty(21) != 21 {
		t.Fatal("in-range value must be kept")
	}
}

func TestResolveSiteModeOverride(t *testing.T) {
	internal.Config.General.SearchPowMode = ModeOff
	internal.Config.General.SearchPowSecret = "test-secret"

	// No site override: global mode wins.
	if cfg := Resolve(nil); cfg.Mode != ModeOff {
		t.Fatalf("expected global off, got %q", cfg.Mode)
	}
	// Site override to enforce.
	site := types.NewConfig()
	enforce := "enforce"
	site.General.SearchPowMode = &enforce
	if cfg := Resolve(site); cfg.Mode != ModeEnforce {
		t.Fatalf("expected site enforce, got %q", cfg.Mode)
	}
	// Invalid site override falls back to global (off).
	bad := "sometimes"
	site.General.SearchPowMode = &bad
	if cfg := Resolve(site); cfg.Mode != ModeOff {
		t.Fatalf("invalid site mode must fall back to off, got %q", cfg.Mode)
	}
}

func TestResolveMissingSecretFailsOpen(t *testing.T) {
	internal.Config.General.SearchPowMode = ModeEnforce
	internal.Config.General.SearchPowSecret = ""
	if cfg := Resolve(nil); cfg.Mode != ModeOff {
		t.Fatalf("enforce without secret must fail open (off), got %q", cfg.Mode)
	}
	internal.Config.General.SearchPowSecret = "test-secret"
	if cfg := Resolve(nil); cfg.Mode != ModeEnforce {
		t.Fatalf("enforce with secret must stay enforce, got %q", cfg.Mode)
	}
}

func TestResolveTTLs(t *testing.T) {
	internal.Config.General.SearchPowChallengeTTL = 0
	internal.Config.General.SearchPowProofTTL = 0
	cfg := Resolve(nil)
	if cfg.ChallengeTTL != 2*time.Minute || cfg.ProofTTL != 5*time.Minute {
		t.Fatalf("zero TTLs must get defaults, got %v/%v", cfg.ChallengeTTL, cfg.ProofTTL)
	}
	internal.Config.General.SearchPowChallengeTTL = types.Duration(2 * time.Minute)
	internal.Config.General.SearchPowProofTTL = types.Duration(5 * time.Minute)
}
