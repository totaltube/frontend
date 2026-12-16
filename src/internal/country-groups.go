package internal

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/samber/lo"

	"sersh.com/totaltube/frontend/geoip"
	"sersh.com/totaltube/frontend/types"
)

const (
	// Сколько байт заголовка Accept-Language и сколько диапазонов из него смотрим.
	maxAcceptLanguageBytes  = 512
	maxAcceptLanguageRanges = 16
	maxLanguageTagLength    = 35
)

// countryGroupsSnapshot — неизменяемый набор групп стран. Обновление
// (раз в 10 минут) публикует новый снимок целиком, запросы читают его без блокировок.
type countryGroupsSnapshot struct {
	groups       []types.CountryGroup
	all          types.CountryGroup
	byLanguage   map[string]int // язык (lower-case, "-") -> индекс в groups
	hasLanguages bool
}

// countryGroups — снимок миньона из глобального конфига (миньон по умолчанию).
var countryGroups atomic.Pointer[countryGroupsSnapshot]

// minionCountryGroups — снимки остальных миньонов: адрес миньона -> снимок.
// id групп у каждого миньона свои, поэтому сайт на другом миньоне берёт группы
// своего миньона. Карта неизменяемая: запись копирует её под minionCountryGroupsMu,
// чтение без блокировок.
var minionCountryGroups atomic.Pointer[map[string]*countryGroupsSnapshot]
var minionCountryGroupsMu sync.Mutex

// emptyCountryGroups — состояние до первой успешной загрузки групп.
var emptyCountryGroups = &countryGroupsSnapshot{all: types.CountryGroup{Name: "_all"}}

// countryLookup подменяется в тестах.
var countryLookup = geoip.Country

func loadCountryGroups() *countryGroupsSnapshot {
	if s := countryGroups.Load(); s != nil {
		return s
	}
	return emptyCountryGroups
}

// countryGroupsMinionKey — адрес миньона сайта: свой api_url или глобальный
// (то же правило, что siteMinionKey в пакете main).
func countryGroupsMinionKey(cfg *types.Config) string {
	if cfg != nil && cfg.General.ApiUrl != "" {
		return cfg.General.ApiUrl
	}
	if Config != nil {
		return Config.General.ApiUrl
	}
	return ""
}

// loadSiteCountryGroups — снимок миньона сайта. Пока у него нет снимка — без групп
// (_all с id 0, миньон сам подставит свою _all): id групп у каждого миньона свои, и
// чужой id мог бы совпасть с другой группой этого миньона — посетитель получил бы её
// раскладку и учился бы в её оценках.
func loadSiteCountryGroups(minionKey string) *countryGroupsSnapshot {
	if minionKey == countryGroupsMinionKey(nil) {
		return loadCountryGroups()
	}
	if m := minionCountryGroups.Load(); m != nil {
		if s, ok := (*m)[minionKey]; ok {
			return s
		}
	}
	return emptyCountryGroups
}

// SetSiteCountryGroups сохраняет группы миньона, на который смотрит конфиг сайта.
// Некорректный список (без _all) возвращает ошибку, прежний снимок этого миньона
// остаётся. Для миньона по умолчанию запись не используется: его снимок обновляют
// InitCountryGroups/RefreshCountryGroups.
func SetSiteCountryGroups(cfg *types.Config, groups []types.CountryGroup) error {
	s, err := buildCountryGroupsSnapshot(groups)
	if err != nil {
		return err
	}
	key := countryGroupsMinionKey(cfg)
	minionCountryGroupsMu.Lock()
	defer minionCountryGroupsMu.Unlock()
	next := make(map[string]*countryGroupsSnapshot)
	if m := minionCountryGroups.Load(); m != nil {
		for k, v := range *m {
			next[k] = v
		}
	}
	next[key] = s
	minionCountryGroups.Store(&next)
	return nil
}

func buildCountryGroupsSnapshot(groups []types.CountryGroup) (*countryGroupsSnapshot, error) {
	all, exists := lo.Find(groups, func(c types.CountryGroup) bool { return c.Name == "_all" })
	if !exists {
		return nil, errors.New("_all group not defined for country groups")
	}
	s := &countryGroupsSnapshot{
		groups:     slices.Clone(groups),
		all:        all,
		byLanguage: make(map[string]int),
	}
	for i, g := range s.groups {
		// В группу с ignore попадают только по IP: язык не должен отправлять
		// посетителей других стран туда, где клики не считаются.
		if g.Ignore {
			continue
		}
		for _, language := range g.Languages {
			language = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(language)), "_", "-")
			if language == "" {
				continue
			}
			// Язык, указанный в нескольких группах, достаётся первой из них.
			if _, ok := s.byLanguage[language]; !ok {
				s.byLanguage[language] = i
			}
		}
	}
	s.hasLanguages = len(s.byLanguage) > 0
	return s, nil
}

func InitCountryGroups(groups []types.CountryGroup) {
	s, err := buildCountryGroupsSnapshot(groups)
	if err != nil {
		log.Fatalln(err)
	}
	countryGroups.Store(s)
}

// RefreshCountryGroups заменяет снимок групп. При ошибке остаётся прежний снимок,
// процесс не падает.
func RefreshCountryGroups(groups []types.CountryGroup) error {
	s, err := buildCountryGroupsSnapshot(groups)
	if err != nil {
		return err
	}
	countryGroups.Store(s)
	return nil
}

func GetCountryGroup(country string) types.CountryGroup {
	s := loadCountryGroups()
	for _, c := range s.groups {
		if c.Name == country {
			return c
		}
	}
	return s.all
}

// DetectCountryGroup определяет группу только по IP (geoip).
func DetectCountryGroup(ip net.IP) types.CountryGroup {
	return loadCountryGroups().ipGroup(ip)
}

// countryGroupMemo запоминает группу, определённую для запроса, чтобы все вызовы
// RequestCountryGroup в одном запросе видели один снимок групп (ключ кэша, данные
// миньона и токен трекера не разъезжаются при обновлении групп).
type countryGroupMemo struct {
	mu     sync.Mutex
	done   bool
	ip     string
	header string
	minion string
	group  types.CountryGroup
}

// WithCountryGroupMemo возвращает контекст с пустой памятью группы для нового запроса.
func WithCountryGroupMemo(ctx context.Context) context.Context {
	return context.WithValue(ctx, types.ContextKeyCountryGroupMemo, &countryGroupMemo{})
}

// RequestCountryGroup определяет группу посетителя: сначала по языкам браузера
// (Accept-Language), затем по IP, по группам миньона сайта из конфига в контексте.
// С памятью в контексте группа определяется один раз; копия запроса с другим IP,
// заголовком или миньоном (sanitize404Request, вызов до появления конфига сайта)
// считается отдельно.
func RequestCountryGroup(r *http.Request) types.CountryGroup {
	ip, _ := r.Context().Value(types.ContextKeyIp).(string)
	header := r.Header.Get("Accept-Language")
	config, _ := r.Context().Value(types.ContextKeyConfig).(*types.Config)
	minion := countryGroupsMinionKey(config)
	memo, _ := r.Context().Value(types.ContextKeyCountryGroupMemo).(*countryGroupMemo)
	if memo == nil {
		return countryGroupFor(loadSiteCountryGroups(minion), net.ParseIP(ip), header)
	}
	memo.mu.Lock()
	defer memo.mu.Unlock()
	if memo.done {
		if memo.ip == ip && memo.header == header && memo.minion == minion {
			return memo.group
		}
		// Другие входные данные: считаем заново, запомненное не трогаем.
		return countryGroupFor(loadSiteCountryGroups(minion), net.ParseIP(ip), header)
	}
	memo.group = countryGroupFor(loadSiteCountryGroups(minion), net.ParseIP(ip), header)
	memo.ip, memo.header, memo.minion, memo.done = ip, header, minion, true
	return memo.group
}

func (s *countryGroupsSnapshot) ipGroup(ip net.IP) types.CountryGroup {
	countryCode, _ := countryLookup(ip)
	for _, c := range s.groups {
		if lo.Contains(c.Countries, countryCode) {
			return c
		}
	}
	return s.all
}

func countryGroupFor(s *countryGroupsSnapshot, ip net.IP, acceptLanguage string) types.CountryGroup {
	ipGroup := s.ipGroup(ip)
	// Для групп с ignore решает IP.
	if ipGroup.Ignore || !s.hasLanguages || acceptLanguage == "" {
		return ipGroup
	}
	if idx, ok := s.languageGroup(acceptLanguage); ok {
		return s.groups[idx]
	}
	return ipGroup
}

type languageRange struct {
	tag string
	q   float64
}

// languageGroup разбирает Accept-Language вручную (без x/text: тот переписывает теги)
// и возвращает группу первого совпавшего языка в порядке предпочтения.
func (s *countryGroupsSnapshot) languageGroup(header string) (int, bool) {
	if len(header) > maxAcceptLanguageBytes {
		header = header[:maxAcceptLanguageBytes]
		// Обрезанный хвост — неполный диапазон, отбрасываем его.
		if i := strings.LastIndexByte(header, ','); i >= 0 {
			header = header[:i]
		} else {
			return 0, false
		}
	}
	var buf [maxAcceptLanguageRanges]languageRange
	ranges := buf[:0]
	for i := 0; i < maxAcceptLanguageRanges && header != ""; i++ {
		var part string
		part, header, _ = strings.Cut(header, ",")
		tagPart, params, _ := strings.Cut(part, ";")
		tag, ok := normalizeLanguageTag(strings.TrimSpace(tagPart))
		if !ok {
			continue
		}
		q := 1.0
		for params != "" {
			var param string
			param, params, _ = strings.Cut(params, ";")
			key, value, found := strings.Cut(param, "=")
			if !found || !strings.EqualFold(strings.TrimSpace(key), "q") {
				continue
			}
			if v, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil && v >= 0 && v <= 1 {
				q = v
			}
		}
		if q == 0 {
			continue
		}
		ranges = append(ranges, languageRange{tag: tag, q: q})
	}
	// Стабильная сортировка: при равном q сохраняется порядок заголовка.
	slices.SortStableFunc(ranges, func(a, b languageRange) int {
		switch {
		case a.q > b.q:
			return -1
		case a.q < b.q:
			return 1
		}
		return 0
	})
	for _, lr := range ranges {
		if idx, ok := s.byLanguage[lr.tag]; ok {
			return idx, true
		}
		if primary, _, found := strings.Cut(lr.tag, "-"); found {
			if idx, ok := s.byLanguage[primary]; ok {
				return idx, true
			}
		}
	}
	return 0, false
}

// normalizeLanguageTag приводит тег к нижнему регистру и заменяет "_" на "-".
// "*" и некорректные теги отбрасываются.
func normalizeLanguageTag(tag string) (string, bool) {
	if tag == "" || len(tag) > maxLanguageTagLength {
		return "", false
	}
	var b [maxLanguageTagLength]byte
	for i := 0; i < len(tag); i++ {
		c := tag[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-':
		case c >= 'A' && c <= 'Z':
			c += 'a' - 'A'
		case c == '_':
			c = '-'
		default:
			return "", false
		}
		// Пустая часть тега ("-hi", "hi-", "hi--in") — тег некорректен.
		if c == '-' && (i == 0 || i == len(tag)-1 || b[i-1] == '-') {
			return "", false
		}
		b[i] = c
	}
	return string(b[:len(tag)]), true
}
