package internal

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"sersh.com/totaltube/frontend/types"
)

func TestCompileFastRejectPatternsSkipsInvalid(t *testing.T) {
	old := Config
	defer func() { Config = old }()

	Config = &ConfigT{General: General{FastRejectPatterns: []string{`(?i)^/wp-admin`, `[`}}}
	CompileFastRejectPatterns()

	if got := len(Config.General.FastRejectRegexps); got != 1 {
		t.Fatalf("compiled regexps = %d, want 1", got)
	}
	if !Config.General.FastRejectRegexps[0].MatchString("/WP-ADMIN") {
		t.Fatal("compiled regexp does not match expected path")
	}
}

func TestDefaultFastRejectPatternsMatchIncidentPaths(t *testing.T) {
	old := Config
	defer func() { Config = old }()

	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(configPath, []byte(""), 0600); err != nil {
		t.Fatal(err)
	}
	InitConfig(configPath)

	if !Config.General.FastReject {
		t.Fatal("FastReject default = false, want true")
	}
	paths := []string{"/test.php", "/wp-admin", "/wordpress", "/xmlrpc.php", "/.env", "/.git/config", "/composer.json", "/config.php"}
	for _, path := range paths {
		matched := false
		for _, re := range Config.General.FastRejectRegexps {
			if re.MatchString(path) {
				matched = true
				break
			}
		}
		if !matched {
			t.Fatalf("default fast reject patterns did not match %q", path)
		}
	}
}

func TestDefaultGlobalThrottleCapacity(t *testing.T) {
	old := Config
	defer func() { Config = old }()

	configPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(configPath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	InitConfig(configPath)

	if got := Config.General.MaxInflightRequests; got != 3000 {
		t.Fatalf("MaxInflightRequests default = %d, want 3000", got)
	}
	if got := Config.General.MaxInflightBacklog; got != 10000 {
		t.Fatalf("MaxInflightBacklog default = %d, want 10000", got)
	}
}

func TestNormalizeSearchPowInvalidMode(t *testing.T) {
	old := Config
	defer func() { Config = old }()

	Config = &ConfigT{General: General{SearchPowMode: "sometimes", SearchPowDifficulty: 21, SearchPowSecret: "s"}}
	NormalizeSearchPowConfig()
	if Config.General.SearchPowMode != "off" {
		t.Fatalf("invalid mode must normalize to off, got %q", Config.General.SearchPowMode)
	}
}

func TestNormalizeSearchPowModeCaseInsensitive(t *testing.T) {
	old := Config
	defer func() { Config = old }()

	Config = &ConfigT{General: General{SearchPowMode: "  Enforce  ", SearchPowDifficulty: 21, SearchPowSecret: "s"}}
	NormalizeSearchPowConfig()
	if Config.General.SearchPowMode != "enforce" {
		t.Fatalf("mode must be normalized case/space-insensitively, got %q", Config.General.SearchPowMode)
	}
}

func TestNormalizeSearchPowDifficultyClamped(t *testing.T) {
	old := Config
	defer func() { Config = old }()

	Config = &ConfigT{General: General{SearchPowDifficulty: 100, SearchPowSecret: "s"}}
	NormalizeSearchPowConfig()
	if Config.General.SearchPowDifficulty != types.SearchPowMaxDifficulty {
		t.Fatalf("difficulty must clamp to max, got %d", Config.General.SearchPowDifficulty)
	}
	Config = &ConfigT{General: General{SearchPowDifficulty: 2, SearchPowSecret: "s"}}
	NormalizeSearchPowConfig()
	if Config.General.SearchPowDifficulty != types.SearchPowMinDifficulty {
		t.Fatalf("difficulty must clamp to min, got %d", Config.General.SearchPowDifficulty)
	}
}

func TestNormalizeSearchPowFailOpenWithoutSecret(t *testing.T) {
	old := Config
	defer func() { Config = old }()

	Config = &ConfigT{General: General{SearchPowMode: "enforce", SearchPowDifficulty: 21, SearchPowSecret: ""}}
	NormalizeSearchPowConfig()
	if Config.General.SearchPowMode != "off" {
		t.Fatalf("enforce without secret must fail open, got %q", Config.General.SearchPowMode)
	}
}

func TestNormalizePowSecretDerivedFromSecretKey(t *testing.T) {
	old := Config
	defer func() { Config = old }()

	Config = &ConfigT{
		Frontend: Frontend{SecretKey: "frontend-secret"},
		General:  General{ApiSecret: "api-secret"},
	}
	NormalizeSearchPowConfig()
	want := derivePowSecret("frontend-secret", "api-secret")
	if Config.General.SearchPowSecret != want {
		t.Fatalf("derived pow secret = %q, want %q", Config.General.SearchPowSecret, want)
	}
	if Config.General.SearchPowSecret == "frontend-secret" || Config.General.SearchPowSecret == "api-secret" {
		t.Fatal("derived pow secret must not be the raw config secret")
	}

	Config = &ConfigT{
		Frontend: Frontend{SecretKey: "frontend-secret"},
		General:  General{SearchPowSecret: "explicit", ApiSecret: "api-secret"},
	}
	NormalizeSearchPowConfig()
	if Config.General.SearchPowSecret != "explicit" {
		t.Fatalf("explicit pow_secret must win, got %q", Config.General.SearchPowSecret)
	}
}

func TestNormalizeSearchPowNegativeLimitsGetDefaults(t *testing.T) {
	old := Config
	defer func() { Config = old }()

	Config = &ConfigT{General: General{
		SearchPowMode:              "enforce",
		SearchPowSecret:            "s",
		SearchPowDifficulty:        21,
		SearchPowChallengeInflight: -3,
		SearchPowVerifyInflight:    -3,
		SearchPowSearchInflight:    -3,
		SearchCachedMaxInflight:    -3,
		SearchPowChallengeTTL:      -1,
		SearchPowProofTTL:          -1,
	}}
	NormalizeSearchPowConfig()
	g := Config.General
	if g.SearchPowChallengeInflight != 0 || g.SearchPowVerifyInflight != 0 || g.SearchPowSearchInflight != 10 {
		t.Fatalf("negative limits must get defaults, got %d/%d/%d", g.SearchPowChallengeInflight, g.SearchPowVerifyInflight, g.SearchPowSearchInflight)
	}
	if g.SearchCachedMaxInflight != 100 {
		t.Fatalf("negative cached-search limit must get the default 100, got %d", g.SearchCachedMaxInflight)
	}
	if g.SearchPowChallengeTTL != types.Duration(2*time.Minute) || g.SearchPowProofTTL != types.Duration(5*time.Minute) {
		t.Fatalf("negative TTLs must get defaults, got %v/%v", g.SearchPowChallengeTTL, g.SearchPowProofTTL)
	}
}

func TestNormalizeSearchCachedMaxInflightZeroMeansUnlimited(t *testing.T) {
	old := Config
	defer func() { Config = old }()

	// Zero is a deliberate "unlimited" value: the cached-search inflight pool
	// primitive (NewInflightLimiter) treats 0 as unlimited, exactly like the
	// other search PoW pools — normalization must not touch it.
	Config = &ConfigT{General: General{SearchCachedMaxInflight: 0}}
	NormalizeSearchPowConfig()
	if Config.General.SearchCachedMaxInflight != 0 {
		t.Fatalf("zero cached-search limit must stay zero (unlimited), got %d", Config.General.SearchCachedMaxInflight)
	}
}

func TestNormalizeSearchPowSkipsInvalidCidrs(t *testing.T) {
	old := Config
	defer func() { Config = old }()

	Config = &ConfigT{General: General{
		SearchPowMode:       "enforce",
		SearchPowSecret:     "s",
		SearchPowDifficulty: 21,
		SearchPowRules: []types.SearchPowRule{
			{Action: "exempt", Cidrs: []string{"10.0.0.0/8", "not-a-cidr", "2001:db8::/32"}},
		},
	}}
	NormalizeSearchPowConfig()
	compiled := Config.General.SearchPowCompiledRules
	if len(compiled) != 1 {
		t.Fatalf("compiled rules = %d, want 1", len(compiled))
	}
	if len(compiled[0].Prefixes) != 2 {
		t.Fatalf("invalid cidr must be skipped, got %d prefixes", len(compiled[0].Prefixes))
	}
}

func TestInitConfigSearchPowDefaults(t *testing.T) {
	old := Config
	defer func() { Config = old }()

	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(configPath, []byte(""), 0600); err != nil {
		t.Fatal(err)
	}
	InitConfig(configPath)

	if Config.General.SearchPowMode != "off" {
		t.Fatalf("default search_pow_mode = %q, want off", Config.General.SearchPowMode)
	}
	if Config.General.SearchPowDifficulty != 21 {
		t.Fatalf("default difficulty = %d, want 21", Config.General.SearchPowDifficulty)
	}
	if Config.General.SearchPowChallengeInflight != 0 || Config.General.SearchPowVerifyInflight != 0 || Config.General.SearchPowSearchInflight != 10 {
		t.Fatal("default inflight limits differ from spec")
	}
	if Config.General.SearchPowChallengeTTL != types.Duration(2*time.Minute) || Config.General.SearchPowProofTTL != types.Duration(5*time.Minute) {
		t.Fatal("default TTLs differ from spec")
	}
}
