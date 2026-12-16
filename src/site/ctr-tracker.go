package site

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"html"
	"log"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/evanw/esbuild/pkg/api"

	"github.com/flosch/pongo2/v6"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

// CTR-трекер (этап 1): реальные показы и клики тумб.
//
// Старый учёт считает «показом» первый клик с IP в категории, поэтому тумбы,
// до которых посетитель не доскроллил, получают фиктивные показы. Здесь показ —
// это реально увиденная тумба (её прислал IntersectionObserver в браузере).
//
// Токен страницы (сайт, тип страницы, список, группа стран, случайный id
// просмотра) и метка тумбы (id контента) подписаны общим с миньоном секретом,
// поэтому их можно положить в HTML или отдать в JSON без обращения к базе.
// Миньон проверяет подписи и считает статистику.

const (
	ctrTrackerTokenVersion = 1
	// ctrTrackerTokenTTL должен совпадать с TTL на миньоне: он ограничивает
	// окно, в котором повтор позиции не засчитывается дважды.
	ctrTrackerTokenTTL = 30 * time.Minute
	// ctrTrackerTokenMargin — запас до TTL миньона: токен на самой границе
	// срока не принимаем, иначе он пройдёт здесь и отскочит от миньона.
	ctrTrackerTokenMargin = time.Minute
)

//go:embed ctr-tracker.js
var ctrTrackerScriptSource string

type ctrTrackerTokenT struct {
	V int    `json:"v"`
	S int32  `json:"s"`
	P string `json:"p"`
	L int32  `json:"l"`
	G int    `json:"g"`
	T int64  `json:"t"`
	N string `json:"n"`
	I string `json:"i"`
	// Pg — номер страницы листинга, только для страниц 2+. Миньон его не
	// читает (позиции у него считаются внутри страницы, по типу страницы);
	// поле нужно сторонним счётчикам, которые разбирают токен.
	Pg int32 `json:"pg,omitempty"`
}

// ctrTrackerSecret — общий секрет фронта и миньона. У сайта может быть свой
// api_secret, тогда он и используется.
func ctrTrackerSecret(config *types.Config) []byte {
	secret := ""
	if config != nil {
		secret = config.General.ApiSecret
	}
	if secret == "" && internal.Config != nil {
		secret = internal.Config.General.ApiSecret
	}
	return []byte(secret)
}

func ctrTrackerSign(config *types.Config, body string) string {
	mac := hmac.New(sha256.New, ctrTrackerSecret(config))
	mac.Write([]byte(body))
	return body + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// ctrTrackerNormalizeIp: IPv6 сводим к подсети /64 — один клиент владеет ею
// целиком, и предел токенов на адрес иначе обходится перебором адресов.
// Миньон повторяет тот же алгоритм.
func ctrTrackerNormalizeIp(ip string) string {
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return ip
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is6() {
		if p, perr := addr.Prefix(64); perr == nil {
			return p.Addr().String()
		}
	}
	return addr.String()
}

func ctrTrackerIpHash(config *types.Config, ip string) string {
	mac := hmac.New(sha256.New, ctrTrackerSecret(config))
	mac.Write([]byte("ctr-ip:" + ctrTrackerNormalizeIp(ip)))
	return hex.EncodeToString(mac.Sum(nil)[:8])
}

// ctrTrackerPageType — тип страницы трекера по шаблону. Страницы с раскладкой
// популярного (category, top-content, top-categories) миньон ранжирует по
// этим данным. У остальных раскладки нет: их показы и клики идут только в
// оценку тумбы по сайту, со своей кликабельностью позиций. Кастомные страницы
// (custom/*) считаются одним типом custom, если шаблон не назвал тип сам
// (см. ctrTrackerExplicit). Прочие шаблоны дают пустую строку.
func ctrTrackerPageType(templateName string) string {
	switch templateName {
	case "category":
		return "category"
	case "top-content":
		return "top_content"
	case "top-categories":
		return "top_categories"
	case "content-item":
		return "related"
	case "search", "new", "popular", "long", "model", "channel":
		return templateName
	}
	if strings.HasPrefix(templateName, "custom/") {
		return "custom"
	}
	return ""
}

// ctrTrackerLayoutPage — страницы, раскладку которых миньон ранжирует.
func ctrTrackerLayoutPage(pageType string) bool {
	return pageType == "category" || pageType == "top_content" || pageType == "top_categories"
}

// ctrTrackerKnownPage — все типы страниц, которые принимает миньон.
func ctrTrackerKnownPage(pageType string) bool {
	switch pageType {
	case "category", "top_content", "top_categories",
		"search", "related", "new", "popular", "long", "model", "channel", "custom",
		"category_next", "top_content_next", "top_categories_next":
		return true
	}
	return false
}

// ctrTrackerNextSuffix — страницы 2+ листингов с раскладкой: миньон ранжирует
// только первую страницу, остальные считаются отдельным типом без раскладки
// (со своей кликабельностью позиций) и идут в оценку тумбы по сайту.
const ctrTrackerNextSuffix = "_next"

// ctrTrackerSidePage — страницы без списка и раскладки.
func ctrTrackerSidePage(pageType string) bool {
	return ctrTrackerKnownPage(pageType) && !ctrTrackerLayoutPage(pageType)
}

// ctrTrackerFirstPage — первая ли это страница листинга. Без номера страницы
// в контексте считаем, что первая.
func ctrTrackerFirstPage(c map[string]any) bool {
	page, ok := c["page"].(int64)
	return !ok || page <= 1
}

// ctrTrackerListingPageType — тип страницы для HTML или пустая строка, если
// страница не считается. Листинги без раскладки считаются на всех страницах
// одним типом. У category, top-content и top-categories первая страница — это
// раскладка миньона, страницы 2+ — отдельный тип *_next; категория — только
// нефильтрованная.
func ctrTrackerListingPageType(c map[string]any, templateName string) string {
	pageType := ctrTrackerPageType(templateName)
	if pageType == "" {
		return ""
	}
	if pageType == "related" {
		// Страница видео: страниц у блока похожих нет.
		return pageType
	}
	if _, ok := c["page"].(int64); !ok {
		return ""
	}
	first := ctrTrackerFirstPage(c)
	if !ctrTrackerLayoutPage(pageType) {
		// Листинги без раскладки считаются на всех страницах одним типом.
		return pageType
	}
	// count ставят хендлеры category (нефильтрованный листинг, любая
	// страница) и top-content (только первая страница).
	if counted, _ := c["count"].(bool); !counted && (pageType == "category" || (pageType == "top_content" && first)) {
		return ""
	}
	if !first {
		return pageType + ctrTrackerNextSuffix
	}
	return pageType
}

// ctrTrackerExplicit разбирает аргументы {% ctr_tracker category=id %},
// {% ctr_tracker top_content %} и {% ctr_tracker top_categories %}: шаблон
// (обычно кастомная страница, которая сама выводит раскладку) называет,
// как какую страницу её считать. ok=false — аргументы негодные, страница не
// считается вовсе. Первая страница считается как сама раскладка, страницы
// 2+ — как её тип *_next (id категории остаётся в токене, миньон его для
// *_next обнуляет сам).
func ctrTrackerExplicit(c map[string]any, args []any) (pageType string, listId int32, ok bool) {
	if len(args) == 0 {
		return "", 0, false
	}
	pageType, _ = args[0].(string)
	defer func() {
		if ok && !ctrTrackerFirstPage(c) {
			pageType += ctrTrackerNextSuffix
		}
	}()
	switch pageType {
	case "top_content", "top_categories":
		return pageType, 0, true
	case "category":
		if len(args) < 2 {
			return "", 0, false
		}
		switch v := args[1].(type) {
		case int:
			listId = int32(v)
		case int32:
			listId = v
		case int64:
			listId = int32(v)
		case float64:
			listId = int32(v)
		}
		return pageType, listId, listId > 0
	}
	return "", 0, false
}

// ctrTrackerListId берёт id списка (категории, модели, канала) из контекста
// страницы: он же попадает в оценку тумбы на миньоне.
func ctrTrackerListId(c map[string]any) int32 {
	for _, k := range []string{"category", "channel", "model"} {
		switch v := c[k].(type) {
		case *types.CategoryResult:
			if v != nil {
				return v.Id
			}
		case *types.ChannelResult:
			if v != nil {
				return v.Id
			}
		case *types.ModelResult:
			if v != nil {
				return v.Id
			}
		}
	}
	return 0
}

// CtrTrackerRoutes — адреса скрипта и API трекера. Трекер включён, только
// если включены оба адреса и есть секрет: иначе ни маршрутов, ни токенов, ни
// меток. Общий помощник для роутера и шаблонов, чтобы они не разошлись.
func CtrTrackerRoutes(config *types.Config) (script, api string, ok bool) {
	if config == nil || len(ctrTrackerSecret(config)) == 0 {
		return "", "", false
	}
	defaults := types.NewConfig().Routes
	script = config.Routes.CtrScript
	if script == "" {
		script = defaults.CtrScript
	}
	api = config.Routes.CtrApi
	if api == "" {
		api = defaults.CtrApi
	}
	if script == "-" || api == "-" {
		return "", "", false
	}
	return script, api, true
}

// ctrTrackerEnabled — включён ли трекер у сайта (см. CtrTrackerRoutes) и
// известен ли id сайта на миньоне. Пока id не загружен (миньон сайта не
// ответил), токенов и меток нет: миньон отвергает нулевой id. Такие страницы
// кэшируются под отдельным ключом (см. HTMLCacheKey).
func ctrTrackerEnabled(config *types.Config) bool {
	_, _, ok := CtrTrackerRoutes(config)
	return ok && config.SiteId > 0
}

// ctrTrackerWaitsSiteId — трекер сайта включён, но id сайта ещё неизвестен.
func ctrTrackerWaitsSiteId(config *types.Config) bool {
	_, _, ok := CtrTrackerRoutes(config)
	return ok && config.SiteId <= 0
}

func ctrTrackerSignToken(config *types.Config, token ctrTrackerTokenT) string {
	nonce := make([]byte, 8)
	if _, err := rand.Read(nonce); err != nil {
		nonce = []byte(strconv.FormatInt(time.Now().UnixNano(), 10))
	}
	token.T = time.Now().Unix()
	token.N = hex.EncodeToString(nonce)[:16]
	raw, err := json.Marshal(token)
	if err != nil {
		return ""
	}
	return ctrTrackerSign(config, base64.RawURLEncoding.EncodeToString(raw))
}

// CtrTrackerToken — токен страницы по параметрам. pageType — один из типов
// ctrTrackerKnownPage. Пустая строка —
// трекер выключен в конфиге сайта или страница не считается.
func CtrTrackerToken(config *types.Config, pageType string, listId, groupId int32, ip string) string {
	return ctrTrackerPageToken(config, pageType, listId, groupId, 0, ip)
}

// ctrTrackerPageToken — то же с номером страницы листинга (пишется в токен
// только для страниц 2+).
func ctrTrackerPageToken(config *types.Config, pageType string, listId, groupId, page int32, ip string) string {
	if page < 2 {
		page = 0
	}
	if !ctrTrackerEnabled(config) {
		return ""
	}
	if !ctrTrackerKnownPage(pageType) {
		return ""
	}
	return ctrTrackerSignToken(config, ctrTrackerTokenT{
		V:  ctrTrackerTokenVersion,
		S:  config.SiteId,
		P:  pageType,
		L:  listId,
		G:  int(groupId),
		I:  ctrTrackerIpHash(config, ip),
		Pg: page,
	})
}

// CtrTrackerCheckToken проверяет токен страницы тем же секретом, что и
// миньон: подпись, версия, сайт, тип страницы и возраст. Новых токенов здесь
// не выдаётся: токен появляется только вместе с HTML страницы.
//
// IP запроса с хэшем адреса в токене не сверяем: тот же токен всегда даёт тот
// же nonce и то же состояние дедупликации на миньоне, хэш адреса в токене —
// лишь ключ бюджета миньона, а мобильные клиенты законно меняют адрес, не
// уходя со страницы.
func CtrTrackerCheckToken(config *types.Config, token string) bool {
	if !ctrTrackerEnabled(config) {
		return false
	}
	body, sig, ok := strings.Cut(token, ".")
	if !ok || body == "" || sig == "" || len(token) > 1024 {
		return false
	}
	if !hmac.Equal([]byte(ctrTrackerSign(config, body)), []byte(token)) {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return false
	}
	var payload ctrTrackerTokenT
	if err = json.Unmarshal(raw, &payload); err != nil {
		return false
	}
	if payload.V != ctrTrackerTokenVersion || payload.S != config.SiteId || payload.T <= 0 {
		return false
	}
	if !ctrTrackerKnownPage(payload.P) {
		// Тип страницы, который трекер не считает.
		return false
	}
	// Не больше минуты в будущем (расхождение часов) и не старше срока жизни
	// за вычетом запаса.
	age := time.Since(time.Unix(payload.T, 0))
	return age >= -time.Minute && age <= ctrTrackerTokenTTL-ctrTrackerTokenMargin
}

// CtrTrackerLabel — подписанная метка тумбы для атрибута data-ct. Метка не
// зависит от страницы, но привязана к сайту: метку одного сайта нельзя
// прислать с токеном другого, даже если у них общий секрет.
func CtrTrackerLabel(config *types.Config, contentId int64) string {
	if !ctrTrackerEnabled(config) || contentId <= 0 {
		return ""
	}
	body := base64.RawURLEncoding.EncodeToString([]byte("i" + strconv.FormatInt(contentId, 10)))
	mac := hmac.New(sha256.New, ctrTrackerSecret(config))
	mac.Write([]byte("ctr-label:" + strconv.FormatInt(int64(config.SiteId), 10) + ":" + body))
	return body + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// CtrTrackerLabelByArg — ctr(item) из шаблона: принимает тумбу (контент,
// категорию, модель, канал) или её числовой id. В шаблон аргумент приходит
// обёрнутым в *pongo2.Value, внутри которого лежит объект из контекста.
func CtrTrackerLabelByArg(config *types.Config, arg any) string {
	if v, ok := arg.(*pongo2.Value); ok {
		if v.IsInteger() {
			return CtrTrackerLabel(config, int64(v.Integer()))
		}
		return CtrTrackerLabelByArg(config, v.Interface())
	}
	var id int64
	switch v := arg.(type) {
	case int64:
		id = v
	case int32:
		id = int64(v)
	case int:
		id = int64(v)
	case float64:
		id = int64(v)
	case *types.ContentResult:
		if v != nil {
			id = v.Id
		}
	case *types.ContentItemResult:
		if v != nil {
			id = v.Id
		}
	case *types.CategoryResult:
		if v != nil {
			id = int64(v.Id)
		}
	case *types.ChannelResult:
		if v != nil {
			id = int64(v.Id)
		}
	case *types.ModelResult:
		if v != nil {
			id = int64(v.Id)
		}
	}
	if id <= 0 {
		log.Println("ctr(): wrong item argument")
		return ""
	}
	return CtrTrackerLabel(config, id)
}

var (
	ctrTrackerScriptOnce     sync.Once
	ctrTrackerScriptMinified []byte
)

// CtrTrackerScriptBytes — встроенный в бинарник скрипт трекера: сайту не
// нужен ни отдельный билд, ни общедоступный файл. Отдаётся минифицированным
// (без комментариев, с короткими локальными именами); при ошибке минификации —
// исходник.
func CtrTrackerScriptBytes() []byte {
	ctrTrackerScriptOnce.Do(func() {
		res := api.Transform(ctrTrackerScriptSource, api.TransformOptions{
			Loader:            api.LoaderJS,
			Target:            api.ES2015,
			MinifyWhitespace:  true,
			MinifyIdentifiers: true,
			MinifySyntax:      true,
			LegalComments:     api.LegalCommentsNone,
		})
		if len(res.Errors) > 0 {
			log.Println("ctr tracker script minify error:", res.Errors[0].Text)
			ctrTrackerScriptMinified = []byte(ctrTrackerScriptSource)
			return
		}
		ctrTrackerScriptMinified = res.Code
	})
	return ctrTrackerScriptMinified
}

// CtrTrackerScriptURL — адрес скрипта трекера из конфига сайта. Пусто —
// трекер выключен (см. CtrTrackerRoutes).
func CtrTrackerScriptURL(config *types.Config) string {
	script, _, ok := CtrTrackerRoutes(config)
	if !ok {
		return script
	}
	return ctrTrackerVersionedScript(config, script)
}

// ctrTrackerVersionedScript добавляет к адресу скрипта метку версии:
// Cloudflare и браузеры держат скрипт часами, а с новым адресом новая версия
// доходит сразу после выкладки. Метка — подпись секретом от (сайт, версия
// бинарника): у каждого сайта своя, меняется с версией, а саму версию по ней
// не узнать.
func ctrTrackerVersionedScript(config *types.Config, script string) string {
	sep := "?"
	if strings.Contains(script, "?") {
		sep = "&"
	}
	var siteId int32
	if config != nil {
		siteId = config.SiteId
	}
	mac := hmac.New(sha256.New, ctrTrackerSecret(config))
	mac.Write([]byte("ctr-script:" + strconv.FormatInt(int64(siteId), 10) + ":" + internal.Version))
	return script + sep + "v=" + hex.EncodeToString(mac.Sum(nil)[:4])
}

// CtrTrackerApiURL — адрес API трекера (POST принимает события). Пусто —
// трекер выключен (см. CtrTrackerRoutes).
func CtrTrackerApiURL(config *types.Config) string {
	_, api, _ := CtrTrackerRoutes(config)
	return api
}

// CtrTrackerTokenHTML — вставка для страницы: токен, адрес API и срок жизни
// токена, а также подключение скрипта. Токен подписывается на каждый запрос,
// поэтому он не может попасть в кэш страницы: тег {% ctr_tracker %} пишет здесь
// dynamic-маркер.
//
// args — аргументы тега (см. ctrTrackerExplicit); без них тип страницы
// определяется по шаблону.
func CtrTrackerTokenHTML(c map[string]any, config *types.Config, ip string, args ...any) string {
	block, script := ctrTrackerTokenParts(c, config, ip, args...)
	return block + script
}

// CtrTrackerTag — функция ctr_tracker для одной отдачи страницы. Тегов на
// странице бывает два: общий в layout и явный в шаблоне кастомной страницы.
// Скрипт подключается один раз, а общий тег после явного не пишет ничего:
// его токен всё равно не используется.
func CtrTrackerTag(c map[string]any, ip string) func(args ...any) string {
	var scriptDone, explicitDone bool
	return func(args ...any) string {
		if len(args) == 0 && explicitDone {
			return ""
		}
		config, _ := c["config"].(*types.Config)
		block, script := ctrTrackerTokenParts(c, config, ip, args...)
		if block == "" {
			return ""
		}
		explicitDone = explicitDone || len(args) > 0
		if scriptDone {
			return block
		}
		scriptDone = true
		return block + script
	}
}

// ctrTrackerTokenParts — блок с токеном и тег скрипта по отдельности.
func ctrTrackerTokenParts(c map[string]any, config *types.Config, ip string, args ...any) (string, string) {
	script, api, ok := CtrTrackerRoutes(config)
	if !ok {
		return "", ""
	}
	var pageType string
	var listId int32
	if len(args) > 0 {
		if pageType, listId, ok = ctrTrackerExplicit(c, args); !ok {
			return "", ""
		}
	} else {
		templateName, _ := c["page_template"].(string)
		pageType = ctrTrackerListingPageType(c, templateName)
		if pageType == "" {
			// Страница не считается: ни токена, ни скрипта.
			return "", ""
		}
		// У category_next id категории миньону не нужен (он его обнуляет),
		// но остаётся в токене для сторонних счётчиков.
		if !ctrTrackerSidePage(pageType) || pageType == "category"+ctrTrackerNextSuffix {
			listId = ctrTrackerListId(c)
		}
	}
	var page int32
	if p, ok := c["page"].(int64); ok {
		page = int32(p)
	}
	// group_id в контексте шаблона может быть разного целого типа.
	var groupId int32
	switch g := c["group_id"].(type) {
	case int32:
		groupId = g
	case int64:
		groupId = int32(g)
	case int:
		groupId = int32(g)
	case float64:
		groupId = int32(g)
	}
	token := ctrTrackerPageToken(config, pageType, listId, groupId, page, ip)
	if token == "" {
		return "", ""
	}
	payload, err := json.Marshal(map[string]any{
		"token": token,
		"api":   api,
		// Срок жизни токена в секундах: токен не обновляется, поэтому скрипт
		// сам замолкает незадолго до конца срока.
		"ttl": int64(ctrTrackerTokenTTL / time.Second),
	})
	if err != nil {
		return "", ""
	}
	// У явного тега свой id: скрипт берёт его первым, поэтому тег кастомной
	// страницы перебивает общий тег из layout.
	id := "_ct"
	if len(args) > 0 {
		id = "_ctl"
	}
	return `<script id="` + id + `" type="application/json">` + string(payload) + `</script>`,
		`<script defer src="` + html.EscapeString(ctrTrackerVersionedScript(config, script)) + `"></script>`
}
