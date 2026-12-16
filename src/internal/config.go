package internal

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net/netip"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/samber/lo"

	"sersh.com/totaltube/frontend/types"
)

var Config *ConfigT

type (
	ConfigT struct {
		MainPath      string
		General       General
		Frontend      Frontend
		Database      Database
		Options       *Options
		Mail          Mail
		Comments      Comments
		Related       Related
		CacheTimeouts CacheTimeouts                `toml:"cache_timeouts"`
		Translations  map[string]map[string]string `toml:"translations"`
		Custom        map[string]string            `toml:"custom"`
		AiTranslate   AiTranslateConfig            `toml:"ai_translate"`
		Exclude       types.ConfigExclude          `toml:"exclude"`
	}
	AiTranslateConfig struct {
		ApiBase      string  `toml:"api_base"`
		ApiKey       string  `toml:"api_key"`
		Model        string  `toml:"model"`
		Temperature  float64 `toml:"temperature"`
		Prompt       string  `toml:"prompt"`
		RequestPause float64 `toml:"request_pause"` // seconds to sleep between requests
	}
	ConfigTranslations struct {
		Translations map[string]map[string]string `toml:"translations"`
	}
	General struct {
		Nginx                              bool `toml:"nginx"`
		Port                               uint16
		RealIpHeader                       string                        `toml:"real_ip_header"`
		UseIpV6Network                     bool                          `toml:"use_ipv6_network"`
		ApiUrl                             string                        `toml:"api_url"`
		ApiSecret                          string                        `toml:"api_secret"`
		ApiTimeout                         types.Duration                `toml:"api_timeout"`
		LangCookie                         string                        `toml:"lang_cookie"`
		RecreateWorkers                    uint16                        `toml:"recreate_workers"`
		InnerRecreateWorkers               uint16                        `toml:"inner_recreate_workers"`
		BadgerReadConcurrency              uint16                        `toml:"badger_read_concurrency"`
		MaxInflightRequests                int                           `toml:"max_inflight_requests"`
		MaxInflightBacklog                 int                           `toml:"max_inflight_backlog"`
		MaxInflightBacklogTimeout          types.Duration                `toml:"max_inflight_backlog_timeout"`
		ThrottleLowPriorityBacklog         int                           `toml:"throttle_low_priority_backlog"`
		ThrottleLowPriorityTimeout         types.Duration                `toml:"throttle_low_priority_timeout"`
		ThrottleBotRetryAfter              int                           `toml:"throttle_bot_retry_after"`
		ThrottleLowRetryAfter              int                           `toml:"throttle_low_retry_after"`
		ThrottleNormalRetryAfter           int                           `toml:"throttle_normal_retry_after"`
		FrequentUserThreshold              int                           `toml:"frequent_user_threshold"`
		FrequentUserWindow                 types.Duration                `toml:"frequent_user_window"`
		GeoipUrl                           string                        `toml:"geoip_url"`
		Development                        bool                          `toml:"development"`
		ToplistDataUrl                     string                        `toml:"toplist_data_url"`
		ModelsMinContent                   int                           `toml:"models_min_content"`     // minimum content count for a model to be listed/indexed; 0 disables
		CategoriesMinContent               int                           `toml:"categories_min_content"` // minimum site content count for a category to be listed/indexed; 0 disables
		ChannelsMinContent                 int                           `toml:"channels_min_content"`   // minimum site content count for a channel to be listed/indexed; 0 disables
		ToplistThumbFormats                []string                      `toml:"toplist_thumb_formats"`
		DefaultBlackholeRoute              string                        `toml:"default_blackhole_route"`
		CheckForBots                       bool                          `toml:"check_for_bots"`
		EnableAccessLog                    bool                          `toml:"enable_access_log"`
		DeletedTaxonomiesToSearch          bool                          `toml:"deleted_taxonomies_to_search"`
		DeletedTaxonomiesToSearchPermanent bool                          `toml:"deleted_taxonomies_to_search_permanent"`
		RandomizeRatio                     float64                       `toml:"randomize_ratio"`
		DebugRoute                         string                        `toml:"debug_route"`
		TranslateStreams                   uint16                        `toml:"translate_streams"` // deprecated, kept for config compatibility
		DefaultDomain                      string                        `toml:"default_domain"`
		CanonicalNoPagination              bool                          `toml:"canonical_no_pagination"`
		FrameAncestors                     []string                      `toml:"frame_ancestors"`
		MaxCommentsPerHour                 int                           `toml:"max_comments_per_hour"`
		AuthUrl                            string                        `toml:"auth_url"`
		FastReject                         bool                          `toml:"fast_reject"`
		FastRejectPatterns                 []string                      `toml:"fast_reject_patterns"`
		FastRejectRegexps                  []*regexp.Regexp              `toml:"-"`
		NegativeCacheEnabled               bool                          `toml:"negative_cache_enabled"`
		NegativeCacheContentItemTTL        types.Duration                `toml:"negative_cache_content_item_ttl"`
		TradeGateMode                      string                        `toml:"trade_gate_mode"`
		TradeGateExemptChina               bool                          `toml:"trade_gate_exempt_china"`
		TradeGateExemptSEBots              bool                          `toml:"trade_gate_exempt_se_bots"`
		SearchPowMode                      string                        `toml:"-"`
		SearchPowDifficulty                int                           `toml:"pow_difficulty"`
		SearchPowSecret                    string                        `toml:"pow_secret"`
		SearchPowChallengeInflight         int                           `toml:"pow_challenge_max_inflight"`
		SearchPowVerifyInflight            int                           `toml:"pow_verify_max_inflight"`
		SearchPowSearchInflight            int                           `toml:"-"`
		SearchCachedMaxInflight            int                           `toml:"-"`
		SearchPowChallengeTTL              types.Duration                `toml:"pow_challenge_ttl"`
		SearchPowProofTTL                  types.Duration                `toml:"pow_proof_ttl"`
		SearchPowRules                     []types.SearchPowRule         `toml:"-"`
		SearchPowCompiledRules             []types.SearchPowCompiledRule `toml:"-"`
		// Deprecated aliases kept so existing global-config.toml still loads.
		DeprecatedSearchPowMode              string         `toml:"search_pow_mode"`
		DeprecatedSearchPowDifficulty        int            `toml:"search_pow_difficulty"`
		DeprecatedSearchPowSecret            string         `toml:"search_pow_secret"`
		DeprecatedSearchPowChallengeInflight int            `toml:"search_pow_challenge_max_inflight"`
		DeprecatedSearchPowVerifyInflight    int            `toml:"search_pow_verify_max_inflight"`
		DeprecatedSearchPowChallengeTTL      types.Duration `toml:"search_pow_challenge_ttl"`
		DeprecatedSearchPowProofTTL          types.Duration `toml:"search_pow_proof_ttl"`
	}
	Frontend struct {
		SitesPath                string   `toml:"sites_path"`
		SecretKey                string   `toml:"secret_key"`
		CaptchaKey               string   `toml:"captcha_key"`
		CaptchaSecret            string   `toml:"captcha_secret"`
		MaxDmcaMinute            int64    `toml:"max_dmca_minute"`
		CaptchaWhiteList         []string `toml:"captcha_whitelist"`
		RouteRedirectContentItem string   `toml:"route_redirect_content_item"`
	}
	Database struct {
		Path                    string         `toml:"path"`
		LowMemory               bool           `toml:"low_memory"`
		DebugBadger             bool           `toml:"debug_badger"`
		Engine                  string         `toml:"engine"`
		SyncWrites              bool           `toml:"sync_writes"`
		DetectConflicts         bool           `toml:"detect_conflicts"`
		RedisEnabled            bool           `toml:"redis_enabled"`
		RedisAddr               string         `toml:"redis_addr"`
		RedisUsername           string         `toml:"redis_username"`
		RedisPassword           string         `toml:"redis_password"`
		RedisDB                 int            `toml:"redis_db"`
		RedisPrefix             string         `toml:"redis_prefix"`
		RedisDialTimeout        types.Duration `toml:"redis_dial_timeout"`
		RedisReadTimeout        types.Duration `toml:"redis_read_timeout"`
		RedisWriteTimeout       types.Duration `toml:"redis_write_timeout"`
		RedisPoolSize           int            `toml:"redis_pool_size"`
		RedisCompression        string         `toml:"redis_compression"`
		RedisCompressionMinSize int            `toml:"redis_compression_min_size"`
	}
	Mail struct {
		Secure       bool
		Port         int64
		Hostname     string
		User         string
		Password     string
		Timeout      uint
		AddressFrom  string `toml:"address_from"`
		AddressReply string `toml:"address_reply"`
	}
	Comments struct {
		ApiUrl                 string `toml:"api_url"`
		ApiKey                 string `toml:"api_key"`
		ItemsPerPage           int    `toml:"items_per_page"`
		SeparateCommentsBySite bool   `toml:"separate_comments_by_site"`
		CommentsScssTemplate   string `toml:"comments_scss_template"`
	}
	Related struct {
		TitleTranslated              *bool    `toml:"title_translated"`
		TitleTranslatedMinTermFreq   *int     `toml:"title_translated_min_term_freq"`
		TitleTranslatedMaxQueryTerms *int     `toml:"title_translated_max_query_terms"`
		TitleTranslatedBoost         *float64 `toml:"title_translated_boost"`
		Randomize                    *int     `toml:"randomize"`
		Title                        *bool    `toml:"title"`
		TitleMinTermFreq             *int     `toml:"title_min_term_freq"`
		TitleMaxQueryTerms           *int     `toml:"title_max_query_terms"`
		TitleBoost                   *float64 `toml:"title_boost"`
		Tags                         *bool    `toml:"tags"`
		TagsMinTermFreq              *int     `toml:"tags_min_term_freq"`
		TagsMaxQueryTerms            *int     `toml:"tags_max_query_terms"`
		TagsBoost                    *float64 `toml:"tags_boost"`
	}
	CacheTimeouts struct {
		ContentItem             types.Duration `toml:"content_item"`
		Search                  types.Duration `toml:"search"`
		SearchPagination        types.Duration `toml:"search_pagination"`
		Popular                 types.Duration `toml:"popular"`
		PopularPagination       types.Duration `toml:"popular_pagination"`
		New                     types.Duration `toml:"new"`
		NewPagination           types.Duration `toml:"new_pagination"`
		Long                    types.Duration `toml:"long"`
		LongPagination          types.Duration `toml:"long_pagination"`
		Model                   types.Duration `toml:"model"`
		ModelPagination         types.Duration `toml:"model_pagination"`
		Models                  types.Duration `toml:"models"`
		ModelsPagination        types.Duration `toml:"models_pagination"`
		Channel                 types.Duration `toml:"channel"`
		ChannelPagination       types.Duration `toml:"channel_pagination"`
		Category                types.Duration `toml:"category"`
		CategoryPagination      types.Duration `toml:"category_pagination"`
		TopContent              types.Duration `toml:"top_content"`
		TopContentPagination    types.Duration `toml:"top_content_pagination"`
		TopCategories           types.Duration `toml:"top_categories"`
		TopCategoriesPagination types.Duration `toml:"top_categories_pagination"`
		NotFoundPage            types.Duration `toml:"not_found_page"`
	}
)

var apiVersionRegex = regexp.MustCompile(`^(.*)/v\d+/?$`)

func InitConfig(configPath string) {
	Config = &ConfigT{
		General: General{
			Nginx:                      true,
			LangCookie:                 "lng",
			Development:                runtime.GOOS == "windows",
			GeoipUrl:                   "https://totaltraffictrader.com/geo/country.tar.gz",
			RecreateWorkers:            50,
			InnerRecreateWorkers:       50,
			BadgerReadConcurrency:      64,
			MaxInflightRequests:        3000,
			MaxInflightBacklog:         10000,
			MaxInflightBacklogTimeout:  types.Duration(time.Second * 20),
			ThrottleLowPriorityBacklog: 1000,
			ThrottleLowPriorityTimeout: types.Duration(time.Second * 10),
			ThrottleBotRetryAfter:      60,
			ThrottleLowRetryAfter:      10,
			ThrottleNormalRetryAfter:   5,
			FrequentUserThreshold:      500,
			FrequentUserWindow:         types.Duration(time.Second * 60),
			ToplistDataUrl:             "/_toplist_data.json",
			ApiTimeout:                 types.Duration(time.Second * 20),
			FrameAncestors:             []string{"*"},
			MaxCommentsPerHour:         120,
			FastReject:                 true,
			FastRejectPatterns: []string{
				`(?i)\.php(?:$|[/?#])`,
				`(?i)^/wp(?:-|/|$)`,
				`(?i)^/wordpress(?:/|$)`,
				`(?i)^/xmlrpc\.php$`,
				`(?i)^/wp-login\.php$`,
				`(?i)^/wp-admin(?:/|$)`,
				`(?i)^/wp-content(?:/|$)`,
				`(?i)^/wp-includes(?:/|$)`,
				`(?i)^/admin(?:/|$)`,
				`(?i)^/phpmyadmin(?:/|$)`,
				`(?i)^/pma(?:/|$)`,
				`(?i)^/mysql(?:/|$)`,
				`(?i)^/cgi-bin(?:/|$)`,
				`(?i)^/\.env(?:$|[/?#])`,
				`(?i)^/\.git(?:/|$)`,
				`(?i)^/vendor(?:/|$)`,
				`(?i)^/composer\.(?:json|lock)$`,
				`(?i)^/config\.php$`,
			},
			NegativeCacheEnabled:        true,
			NegativeCacheContentItemTTL: types.Duration(time.Minute * 10),
			TradeGateMode:               "off",
			TradeGateExemptChina:        true,
			TradeGateExemptSEBots:       true,
			// Must stay in sync with pow.DefaultDifficulty (21 targets
			// ~0.7-0.9s with the pure-JS worker on desktop).
			SearchPowMode:              "off",
			SearchPowDifficulty:        21,
			SearchPowChallengeInflight: 0, // unlimited
			SearchPowVerifyInflight:    0, // unlimited
			SearchPowSearchInflight:    10,
			SearchCachedMaxInflight:    100,
			SearchPowChallengeTTL:      types.Duration(time.Minute * 2),
			SearchPowProofTTL:          types.Duration(time.Minute * 5),
		},
		Frontend: Frontend{
			MaxDmcaMinute:            5,
			RouteRedirectContentItem: "/_redirect_content_item",
		},
		Database: Database{
			Engine:                  "badger",
			SyncWrites:              true,
			DetectConflicts:         true,
			RedisEnabled:            false,
			RedisAddr:               "127.0.0.1:6379",
			RedisDB:                 0,
			RedisPrefix:             "ttf:",
			RedisDialTimeout:        types.Duration(time.Second),
			RedisReadTimeout:        types.Duration(time.Second),
			RedisWriteTimeout:       types.Duration(time.Second),
			RedisPoolSize:           100,
			RedisCompression:        "snappy",
			RedisCompressionMinSize: 1024,
		},
		Translations: make(map[string]map[string]string),
		Mail: Mail{
			Secure:  false,
			Timeout: 30,
		},
		Comments: Comments{
			ItemsPerPage:           50,
			SeparateCommentsBySite: true,
			CommentsScssTemplate:   "comments.scss",
		},
		AiTranslate: AiTranslateConfig{
			Temperature: 0.1,
			Prompt: `You are a professional translator for an adult video website. Your task is to translate UI interface strings from English to the specified target language.
Guidelines:
- Translate naturally and idiomatically, not word-for-word
- Keep the same register as the original text (formal/informal); if the register is ambiguous, always prefer informal
- Try to keep the translation the same length or shorter than the original in characters; abbreviations are acceptable
- Preserve any HTML tags, special characters or placeholders exactly as-is
- Adult content terminology should be translated appropriately for the target culture
- The template context shows where these strings are used on the website
- Respond ONLY with a valid JSON object, no explanations or markdown formatting, just raw JSON.`,
			RequestPause: 0.5,
		},
		CacheTimeouts: CacheTimeouts{
			Category:                types.Duration(time.Minute * 3),
			CategoryPagination:      types.Duration(time.Minute * 30),
			TopContent:              types.Duration(time.Minute * 3),
			TopContentPagination:    types.Duration(time.Minute * 30),
			TopCategories:           types.Duration(time.Minute * 3),
			TopCategoriesPagination: types.Duration(time.Minute * 30),
			Channel:                 types.Duration(time.Minute * 60),
			ChannelPagination:       types.Duration(time.Minute * 60),
			Model:                   types.Duration(time.Minute * 60),
			ModelPagination:         types.Duration(time.Minute * 60),
			Models:                  types.Duration(time.Minute * 60),
			ModelsPagination:        types.Duration(time.Minute * 60),
			Search:                  types.Duration(time.Minute * 60),
			SearchPagination:        types.Duration(time.Minute * 60),
			Popular:                 types.Duration(time.Minute * 30),
			PopularPagination:       types.Duration(time.Minute * 30),
			New:                     types.Duration(time.Minute * 30),
			NewPagination:           types.Duration(time.Minute * 30),
			Long:                    types.Duration(time.Minute * 30),
			LongPagination:          types.Duration(time.Minute * 30),
			ContentItem:             types.Duration(time.Minute * 60),
			NotFoundPage:            types.Duration(time.Minute * 30),
		},
	}
	if _, err := toml.DecodeFile(configPath, Config); err != nil {
		log.Fatalln(configPath, ":", err)
	}
	if !lo.Contains([]string{"badger", "bolt", "pebble"}, Config.Database.Engine) {
		log.Fatalln("Unsupported database engine:", Config.Database.Engine)
	}
	if Config.General.RandomizeRatio < 0 {
		Config.General.RandomizeRatio = 0
		log.Println("Randomize ratio can't be negative, set to 0")
	}
	if Config.General.RandomizeRatio > 1 {
		Config.General.RandomizeRatio = 1
		log.Println("Randomize ratio can't be more than 1, set to 1")
	}
	matches := apiVersionRegex.FindStringSubmatch(Config.General.ApiUrl)
	if matches != nil {
		Config.General.ApiUrl = matches[1] + "/"
	}
	Config.MainPath = filepath.Dir(configPath)
	if !lo.Contains([]string{"none", "snappy", "zstd"}, Config.Database.RedisCompression) {
		log.Println("Unsupported redis_compression:", Config.Database.RedisCompression, "using none")
		Config.Database.RedisCompression = "snappy"
	}
	if Config.Database.RedisCompressionMinSize < 0 {
		log.Println("redis_compression_min_size can't be negative, set to 1024")
		Config.Database.RedisCompressionMinSize = 1024
	}
	CompileFastRejectPatterns()
	NormalizeSearchPowConfig()
}

// ModelsMinContent returns the effective minimum amount of content a model
// must have to be listed and indexed. A nil site value inherits the global
// setting; an explicit site value (including 0) overrides it. Negative values
// are treated as disabled.
func ModelsMinContent(siteConfig *types.Config) int {
	var site *int
	if siteConfig != nil {
		site = siteConfig.General.ModelsMinContent
	}
	return effectiveMinContent(Config.General.ModelsMinContent, site)
}

// CategoriesMinContent — эффективный порог categories_min_content (см. ModelsMinContent).
func CategoriesMinContent(siteConfig *types.Config) int {
	var site *int
	if siteConfig != nil {
		site = siteConfig.General.CategoriesMinContent
	}
	return effectiveMinContent(Config.General.CategoriesMinContent, site)
}

// ChannelsMinContent — эффективный порог channels_min_content (см. ModelsMinContent).
func ChannelsMinContent(siteConfig *types.Config) int {
	var site *int
	if siteConfig != nil {
		site = siteConfig.General.ChannelsMinContent
	}
	return effectiveMinContent(Config.General.ChannelsMinContent, site)
}

// Типы страниц для секции [exclude].
const (
	ExcludeTopContent    = "top_content"
	ExcludePopular       = "popular"
	ExcludeCategory      = "category"
	ExcludeTopCategories = "top_categories"
)

// ContentExcludeFor — эффективные исключения для типа страницы: секция сайта, если задана
// (даже пустая — явное отключение), иначе глобальная. Возвращает nil, если исключать нечего.
func ContentExcludeFor(siteConfig *types.Config, pageType string) *types.ContentExclude {
	pick := func(c *types.ConfigExclude) *types.ContentExclude {
		switch pageType {
		case ExcludeTopContent:
			return c.TopContent
		case ExcludePopular:
			return c.Popular
		case ExcludeCategory:
			return c.Category
		case ExcludeTopCategories:
			return c.TopCategories
		}
		return nil
	}
	var e *types.ContentExclude
	if siteConfig != nil {
		e = pick(&siteConfig.Exclude)
	}
	if e == nil && Config != nil {
		e = pick(&Config.Exclude)
	}
	if e.IsEmpty() {
		return nil
	}
	return e
}

func effectiveMinContent(global int, site *int) int {
	minContent := global
	if site != nil {
		minContent = *site
	}
	if minContent < 0 {
		return 0
	}
	return minContent
}

// NormalizeSearchPowConfig validates and normalizes the global search PoW
// settings: mode (fail-open when enforce is configured without a secret),
// difficulty bounds, limit/TTL defaults and CIDR rule compilation.
func NormalizeSearchPowConfig() {
	g := &Config.General
	if g.SearchPowSecret == "" {
		g.SearchPowSecret = g.DeprecatedSearchPowSecret
	}
	if g.SearchPowSecret == "" {
		g.SearchPowSecret = derivePowSecret(Config.Frontend.SecretKey, g.ApiSecret)
	}
	if g.SearchPowDifficulty == 0 {
		g.SearchPowDifficulty = g.DeprecatedSearchPowDifficulty
	}
	if g.SearchPowChallengeTTL == 0 {
		g.SearchPowChallengeTTL = g.DeprecatedSearchPowChallengeTTL
	}
	if g.SearchPowProofTTL == 0 {
		g.SearchPowProofTTL = g.DeprecatedSearchPowProofTTL
	}
	if g.SearchPowMode == "" {
		g.SearchPowMode = g.DeprecatedSearchPowMode
	}
	Config.General.SearchPowMode = strings.ToLower(strings.TrimSpace(Config.General.SearchPowMode))
	if Config.General.SearchPowMode != "enforce" {
		Config.General.SearchPowMode = "off"
	}
	if Config.General.SearchPowSecret == "" {
		// No signing secret: require_pow fails open. Old search_pow_mode=enforce
		// without a secret used to do the same.
		if Config.General.SearchPowMode == "enforce" {
			log.Printf("pow_secret is empty; PoW fails open")
		}
		Config.General.SearchPowMode = "off"
	}
	if Config.General.SearchPowDifficulty < types.SearchPowMinDifficulty {
		log.Printf("search_pow_difficulty %d is below the minimum %d, clamping to %d", Config.General.SearchPowDifficulty, types.SearchPowMinDifficulty, types.SearchPowMinDifficulty)
		Config.General.SearchPowDifficulty = types.SearchPowMinDifficulty
	} else if Config.General.SearchPowDifficulty > types.SearchPowMaxDifficulty {
		log.Printf("search_pow_difficulty %d is above the maximum %d, clamping to %d", Config.General.SearchPowDifficulty, types.SearchPowMaxDifficulty, types.SearchPowMaxDifficulty)
		Config.General.SearchPowDifficulty = types.SearchPowMaxDifficulty
	}
	if Config.General.SearchPowChallengeInflight < 0 {
		Config.General.SearchPowChallengeInflight = 0
	}
	if Config.General.SearchPowVerifyInflight < 0 {
		Config.General.SearchPowVerifyInflight = 0
	}
	if Config.General.SearchPowSearchInflight < 0 {
		Config.General.SearchPowSearchInflight = 10
	}
	if Config.General.SearchCachedMaxInflight < 0 {
		Config.General.SearchCachedMaxInflight = 100
	}
	if Config.General.SearchPowChallengeTTL < 0 {
		Config.General.SearchPowChallengeTTL = types.Duration(time.Minute * 2)
	}
	if Config.General.SearchPowProofTTL < 0 {
		Config.General.SearchPowProofTTL = types.Duration(time.Minute * 5)
	}
	Config.General.SearchPowCompiledRules = Config.General.SearchPowCompiledRules[:0]
	for _, rule := range Config.General.SearchPowRules {
		compiled := types.SearchPowCompiledRule{SearchPowRule: rule}
		for _, raw := range rule.Cidrs {
			prefix, err := netip.ParsePrefix(raw)
			if err != nil {
				log.Printf("invalid search_pow_rule cidr %q skipped: %v", raw, err)
				continue
			}
			compiled.Prefixes = append(compiled.Prefixes, prefix)
		}
		Config.General.SearchPowCompiledRules = append(Config.General.SearchPowCompiledRules, compiled)
	}
}

// derivePowSecret builds a domain-separated HMAC from an existing config
// secret so operators do not have to invent a second key. secret_key wins
// over api_secret. Empty inputs stay empty (require_pow fails open).
func derivePowSecret(secretKey, apiSecret string) string {
	base := secretKey
	if base == "" {
		base = apiSecret
	}
	if base == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(base))
	mac.Write([]byte("totaltube-frontend/pow"))
	return hex.EncodeToString(mac.Sum(nil))
}

func CompileFastRejectPatterns() {
	Config.General.FastRejectRegexps = Config.General.FastRejectRegexps[:0]
	for _, pattern := range Config.General.FastRejectPatterns {
		re, err := regexp.Compile(pattern)
		if err != nil {
			log.Printf("invalid fast_reject_patterns regex %q: %v", pattern, err)
			continue
		}
		Config.General.FastRejectRegexps = append(Config.General.FastRejectRegexps, re)
	}
}
