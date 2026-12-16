package types

type (
	ConfigTranslations struct {
		Translations map[string]map[string]string `toml:"translations"`
	}
	Config struct {
		Routes          ConfigRoutes
		General         ConfigGeneral
		Sitemap         ConfigSitemap
		Params          ConfigParams
		Related         ConfigRelated
		CacheTimeouts   CacheTimeouts                `toml:"cache_timeouts"`
		LanguageDomains map[string]string            `toml:"language_domains"`
		Translations    map[string]map[string]string `toml:"translations"`
		Exclude         ConfigExclude                `toml:"exclude"`
		Javascript      ConfigJs                     `json:"-"`
		Scss            ConfigScss                   `json:"-"`
		Custom          map[string]string            `json:"-"`
		Hostname        string                       `json:"-"`
		SiteId          int32                        `json:"-"`
	}
	// ConfigExclude — исключения контента для индексных листингов по типам страниц.
	// nil — наследовать из глобального конфига; пустая секция — явно отключить.
	ConfigExclude struct {
		TopContent    *ContentExclude `toml:"top_content"`
		Popular       *ContentExclude `toml:"popular"`
		Category      *ContentExclude `toml:"category"`
		TopCategories *ContentExclude `toml:"top_categories"`
	}
	// ContentExclude — что исключить из листинга: слаги категорий, точные теги,
	// ключи булевых индексируемых кастомных полей сайта (исключается контент, где поле true).
	ContentExclude struct {
		Categories []string `toml:"categories" json:"categories,omitempty"`
		Tags       []string `toml:"tags" json:"tags,omitempty"`
		Custom     []string `toml:"custom" json:"custom,omitempty"`
	}
	ConfigRelated struct {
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
	ConfigSitemap struct {
		Route             string   `toml:"route"`
		AdditionalLinks   []string `toml:"additional_links"`
		MaxLinks          int64    `toml:"max_links"` // max links for one sitemap file
		CategoriesAmount  int64    `toml:"categories_amount"`
		ModelsAmount      int64    `toml:"models_amount"`
		ChannelsAmount    int64    `toml:"channels_amount"`
		SearchesAmount    int64    `toml:"searches_amount"`
		LastVideosAmount  int64    `toml:"last_videos_amount"`
		StaticPagesAmount int64    `toml:"static_pages_amount"`
	}
	ConfigRoutes struct {
		TopCategories           string `toml:"top_categories"`
		TopCategoriesPagination string `toml:"top_categories_pagination"`
		TopContent              string `toml:"top_content"`
		TopContentPagination    string `toml:"top_content_pagination"`
		Autocomplete            string
		Search                  string
		SearchPagination        string `toml:"search_pagination"`
		Popular                 string
		PopularPagination       string `toml:"popular_pagination"`
		New                     string
		NewPagination           string `toml:"new_pagination"`
		Long                    string
		LongPagination          string `toml:"long_pagination"`
		Model                   string
		ModelPagination         string `toml:"model_pagination"`
		Models                  string
		ModelsPagination        string `toml:"models_pagination"`
		Category                string
		CategoryPagination      string `toml:"category_pagination"`
		Channel                 string
		ChannelPagination       string `toml:"channel_pagination"`
		ContentItem             string `toml:"content_item"`
		StaticPage              string `toml:"static_page"`
		StaticPages             string `toml:"static_pages"`
		StaticPagesPagination   string `toml:"static_pages_pagination"`
		FakePlayer              string `toml:"fake_player"`
		Out                     string
		Dmca                    string
		VideoEmbed              string            `toml:"video_embed"`
		LanguageTemplate        string            `toml:"language_template"`
		Blackhole               string            `toml:"blackhole"`
		Rating                  string            `toml:"rating"`
		Custom                  map[string]string `toml:"custom"`
		IdXorKey                int64             `toml:"id_xor_key"`
		// CtrScript — адрес скрипта-трекера показов и кликов (GET/HEAD). Пусто —
		// значение по умолчанию, "-" (здесь или в CtrApi) — трекер выключен.
		CtrScript string `toml:"ctr_script"`
		// CtrApi — адрес API трекера: только POST, принимает пачку показов и
		// кликов. Пусто — значение по умолчанию, "-" (здесь или в CtrScript) —
		// трекер выключен.
		CtrApi string `toml:"ctr_api"`
	}
	ConfigParams struct {
		ContentSlug            string `toml:"content_slug"`
		ContentId              string `toml:"content_id"`
		CountView              string `toml:"count_view"`
		CategorySlug           string `toml:"category_slug"`
		CategoryId             string `toml:"category_id"`
		ModelSlug              string `toml:"model_slug"`
		ModelId                string `toml:"model_id"`
		Like                   string `toml:"like"`
		ChannelSlug            string `toml:"channel_slug"`
		ChannelId              string `toml:"channel_id"`
		DurationGte            string `toml:"duration_gte"`
		DurationLt             string `toml:"duration_lt"`
		SearchQuery            string `toml:"search_query"`
		SearchNatural          string `toml:"search_natural"`
		SortBy                 string `toml:"sort_by"`
		SortByViews            string `toml:"sort_by_views"`
		SortByViewsTimeframe   string `toml:"sort_by_views_timeframe"`
		SortByDuration         string `toml:"sort_by_duration"`
		SortByDate             string `toml:"sort_by_date"`
		SortByRand             string `toml:"sort_by_rand"`
		Page                   string `toml:"page"`
		CountType              string `toml:"count_type"`
		CountRedirect          string `toml:"count_redirect"`
		CountTypeCategory      string `toml:"count_type_category"`
		CountTypeTopCategories string `toml:"count_type_top_categories"`
		CountTypeTopContent    string `toml:"count_type_top_content"`
		CountTypeCategoryView  string `toml:"count_type_category_view"`
		CountThumbId           string `toml:"count_thumb_id"`
		CountPosition          string `toml:"count_position"`
		Nocache                string `toml:"nocache" json:"-"`
		Rotation               string `toml:"rotation"`
		RotationTrade          string `toml:"rotation_trade"`
		Skim                   string `toml:"skim"`
		CommentPage            string `toml:"comment_page"`
	}
	ConfigJs struct {
		Entries     []string `toml:"entries"`
		Destination string   `toml:"destination"`
		Minify      bool     `toml:"minify"`
	}
	ConfigScss struct {
		Entries     []string `toml:"entries"`
		Destination string   `toml:"destination"`
		ImagesPath  string   `toml:"images_path"`
		FontsPath   string   `toml:"fonts_path"`
		Minify      bool     `toml:"minify"`
	}
	ConfigGeneral struct {
		CanonicalUrl                       string   `toml:"canonical_url"`
		TradeUrlTemplate                   string   `toml:"trade_url_template"`
		LocalTradeUrlTemplate              string   `toml:"local_trade_url_template"`
		TradeGateMode                      *string  `toml:"trade_gate_mode"`
		TradeGateExemptChina               *bool    `toml:"trade_gate_exempt_china"`
		TradeGateExemptSEBots              *bool    `toml:"trade_gate_exempt_se_bots"`
		SearchPowMode                      *string  `toml:"search_pow_mode"`
		ModelsPerPage                      int      `toml:"models_per_page"`
		ModelsMinContent                   *int     `toml:"models_min_content"`     // minimum content count for a model to be listed/indexed; nil inherits global, 0 disables
		CategoriesMinContent               *int     `toml:"categories_min_content"` // same for categories (site content count); nil inherits global, 0 disables
		ChannelsMinContent                 *int     `toml:"channels_min_content"`   // same for channels (site content count); nil inherits global, 0 disables
		DefaultResultsPerPage              int64    `toml:"default_results_per_page"`
		SearchResultsPerPage               int64    `toml:"search_results_per_page"`
		CategoryResultsPerPage             int64    `toml:"category_results_per_page"`
		ChannelResultsPerPage              int64    `toml:"channel_results_per_page"`
		ModelResultsPerPage                int64    `toml:"model_results_per_page"`
		TopContentResultsPerPage           int64    `toml:"top_content_results_per_page"`
		TopCategoriesResultsPerPage        int64    `toml:"top_categories_results_per_page"`
		ContentRelatedAmount               int      `toml:"content_related_amount"`
		FakeVideoPage                      bool     `toml:"fake_video_page"`
		MultiLanguage                      bool     `toml:"multi_language"`
		DefaultLanguage                    string   `toml:"default_language"`
		NoRedirectDefaultLanguage          bool     `toml:"no_redirect_default_language"`
		NoDetectLanguage                   bool     `toml:"no_detect_language"`
		LanguagesAvailable                 []string `toml:"languages_available"`
		LanguagesAvailableInSitemap        []string `toml:"languages_available_in_sitemap"`
		MinifyHtml                         bool     `toml:"minify_html" json:"-"`
		PaginationMaxRenderedLinks         int      `toml:"pagination_max_rendered_links"`
		DisableCategoriesRedirect          bool     `toml:"disable_categories_redirect"`
		Debug                              bool     `toml:"debug"`
		ApiUrl                             string   `toml:"api_url"`
		ApiSecret                          string   `toml:"api_secret"`
		ToplistDataUrl                     string   `toml:"toplist_data_url"`                 // url to json file with toplist data for trade scripts
		ToplistThumbFormats                []string `toml:"toplist_thumb_formats"`            // preferred thumb formats for toplist data, first available format wins
		IncludeToplistLanguageLinks        bool     `toml:"include_toplist_language_links"`   // if true, language links will be included in toplist data
		RouteForToplistLanguageLinks       string   `toml:"route_for_toplist_language_links"` // route to use for toplist language links
		DeletedTaxonomiesToSearch          bool     `toml:"deleted_taxonomies_to_search"`
		DeletedTaxonomiesToSearchPermanent bool     `toml:"deleted_taxonomies_to_search_permanent"`
		RandomizeRatio                     float64  `toml:"randomize_ratio"`
		CacheKeyQueryParams                []string `toml:"cache_key_query_params"` // query params to mention in cache key
		CanonicalNoPagination              *bool    `toml:"canonical_no_pagination"`
		FrameAncestors                     []string `toml:"frame_ancestors"`
		AuthUrl                            string   `toml:"auth_url"`
		SeparateCommentsByLang             bool     `toml:"separate_comments_by_lang"`
		SeparateCommentsBySite             *bool    `toml:"separate_comments_by_site"`
	}
	CacheTimeouts struct {
		ContentItem             *Duration `toml:"content_item"`
		StaticPage              *Duration `toml:"static_page"`
		StaticPages             *Duration `toml:"static_pages"`
		StaticPagesPagination   *Duration `toml:"static_pages_pagination"`
		Search                  *Duration `toml:"search"`
		SearchPagination        *Duration `toml:"search_pagination"`
		Popular                 *Duration `toml:"popular"`
		PopularPagination       *Duration `toml:"popular_pagination"`
		New                     *Duration `toml:"new"`
		NewPagination           *Duration `toml:"new_pagination"`
		Long                    *Duration `toml:"long"`
		LongPagination          *Duration `toml:"long_pagination"`
		Model                   *Duration `toml:"model"`
		ModelPagination         *Duration `toml:"model_pagination"`
		Models                  *Duration `toml:"models"`
		ModelsPagination        *Duration `toml:"models_pagination"`
		Category                *Duration `toml:"category"`
		CategoryPagination      *Duration `toml:"category_pagination"`
		Channel                 *Duration `toml:"channel"`
		ChannelPagination       *Duration `toml:"channel_pagination"`
		TopContent              *Duration `toml:"top_content"`
		TopContentPagination    *Duration `toml:"top_content_pagination"`
		TopCategories           *Duration `toml:"top_categories"`
		TopCategoriesPagination *Duration `toml:"top_categories_pagination"`
	}
)

func NewConfig() *Config {
	var n = Config{
		Routes: ConfigRoutes{
			TopCategories:         "/",
			TopContent:            "",
			Autocomplete:          "/autocomplete",
			Search:                "/search/{query}",
			Popular:               "/best",
			New:                   "/new",
			Long:                  "/long",
			Model:                 "/model/{slug}",
			Models:                "/models-list",
			Category:              "/category/{slug}",
			Channel:               "/channel/{slug}",
			ContentItem:           "/content/{category}/{slug}",
			StaticPage:            "/blog-page/{slug}",
			StaticPages:           "/blog-pages",
			StaticPagesPagination: "/blog-pages/{page}",
			FakePlayer:            "/player/{data}/{hash}",
			Dmca:                  "/dmca",
			Out:                   "/c",
			Rating:                "/rating/{id}",
			CtrScript:             "/_s/v.js",
			CtrApi:                "/_s/v",
			LanguageTemplate:      "/{lang}{route}",
		},
		Sitemap: ConfigSitemap{
			Route:             "/sitemap.xml",
			MaxLinks:          100,
			CategoriesAmount:  100,
			ModelsAmount:      100,
			ChannelsAmount:    100,
			SearchesAmount:    100,
			LastVideosAmount:  500,
			StaticPagesAmount: 0,
		},
		General: ConfigGeneral{
			MinifyHtml:                  true,
			PaginationMaxRenderedLinks:  10,
			ModelsPerPage:               200,
			ContentRelatedAmount:        16,
			DefaultLanguage:             "en",
			RandomizeRatio:              -1,
			CanonicalNoPagination:       nil,
			ToplistDataUrl:              "/_toplist_data.json",
			IncludeToplistLanguageLinks: true,
		},
		Javascript: ConfigJs{
			Entries: []string{"main.ts"},
			Minify:  true,
		},
		Scss: ConfigScss{
			Entries:    []string{"main.scss"},
			ImagesPath: "images",
			FontsPath:  "fonts",
			Minify:     true,
		},
		Params: ConfigParams{
			ContentId:              "id",
			ContentSlug:            "slug",
			CategorySlug:           "category",
			CategoryId:             "cid",
			ModelSlug:              "model",
			ModelId:                "model_id",
			ChannelSlug:            "channel",
			ChannelId:              "channel_id",
			DurationGte:            "duration_from",
			DurationLt:             "duration_to",
			SearchQuery:            "q",
			SearchNatural:          "natural",
			SortBy:                 "sort",
			SortByViews:            "views",
			SortByViewsTimeframe:   "timeframe",
			SortByDate:             "date",
			SortByDuration:         "duration",
			SortByRand:             "rand",
			Page:                   "page",
			CountRedirect:          "r",
			CountType:              "t",
			CountTypeCategory:      "c",
			CountTypeTopContent:    "tc",
			CountTypeTopCategories: "tca",
			CountTypeCategoryView:  "ccv",
			CountThumbId:           "tid",
			CountPosition:          "pos",
			Nocache:                "nocache",
			CountView:              "cv",
			Like:                   "like",
			Rotation:               "rot",
			RotationTrade:          "tr",
			Skim:                   "s",
		},
		LanguageDomains: make(map[string]string),
		Translations:    make(map[string]map[string]string),
	}
	return &n
}
