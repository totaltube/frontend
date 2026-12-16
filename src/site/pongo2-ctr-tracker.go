package site

import (
	"encoding/json"
	"log"
	"math/rand"
	"strconv"
	"time"

	"github.com/flosch/pongo2/v6"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/helpers"
	"sersh.com/totaltube/frontend/types"
)

// tagCtrTrackerNode — тег {% ctr_tracker %}, который ставится один раз в layout.
//
// Токен страницы зависит от запроса (адрес, группа стран, время), поэтому в
// закэшированный HTML тег пишет только подписанный dynamic-маркер, а сам скрипт
// и токен подставляются при отдаче страницы (см. addDynamicFunctions).
//
// Без аргументов тип страницы определяется по шаблону. Страница, которая сама
// выводит раскладку (обычно кастомная), называет её явно:
// {% ctr_tracker category=<id или slug> %}, {% ctr_tracker top_content %},
// {% ctr_tracker top_categories %}. Slug переводится в id здесь, при сборке
// страницы, так что на запрос это ничего не стоит. Тип и id попадают в
// подписанный маркер, поэтому с клиента их не подменить.
type tagCtrTrackerNode struct {
	pageType string
	listId   pongo2.IEvaluator
}

func (node *tagCtrTrackerNode) Execute(ctx *pongo2.ExecutionContext, writer pongo2.TemplateWriter) *pongo2.Error {
	expression := "ctr_tracker()"
	switch {
	case node.listId != nil:
		v, err := node.listId.Evaluate(ctx)
		if err != nil {
			return err
		}
		id := v.Integer()
		if v.IsString() {
			// Строка — всегда сначала slug: он бывает и из одних цифр
			// ("2026"). Число строкой считаем id, только если такой
			// категории нет.
			if id = ctrTrackerCategoryIdBySlug(ctx, v.String()); id <= 0 {
				id, _ = strconv.Atoi(v.String())
			}
		}
		// Только число: выражение исполняется потом как код шаблона. Ноль
		// (категория не нашлась) оставляет страницу без подсчёта.
		expression = `ctr_tracker("` + node.pageType + `", ` + strconv.Itoa(id) + `)`
	case node.pageType != "":
		expression = `ctr_tracker("` + node.pageType + `")`
	}
	payload := helpers.Base64([]byte(expression + " | safe"))
	_, err := writer.WriteString(`<data class="_dynamic" value="short">` + SignDynamicPayload(payload) + `</data>`)
	if err != nil {
		return &pongo2.Error{Sender: "tag:ctr_tracker", OrigError: err}
	}
	return nil
}

// ctrTrackerCategoryIdBySlug — id категории по её slug на сайте. Ключ кэша
// свой и с именем сайта: slug у сайтов разный, id у миньонов тоже. Алиас даёт id основной категории:
// раскладка у миньона одна, на основной.
func ctrTrackerCategoryIdBySlug(ctx *pongo2.ExecutionContext, slug string) int {
	config, _ := ctx.Public["config"].(*types.Config)
	if config == nil || slug == "" {
		return 0
	}
	langId := "en"
	if lang, ok := ctx.Public["lang"].(*types.Language); ok && lang != nil {
		langId = lang.Id
	}
	ttl := time.Hour*24 + time.Duration(rand.Intn(3600*6))*time.Second
	raw, err := db.GetCachedTimeout("in:ctrcat:"+config.Hostname+":"+langId+":"+slug, ttl, time.Hour*4, func() ([]byte, error) {
		_, rawResponse, err := api.CategoryInfo(config, langId, 0, slug)
		return rawResponse, err
	}, false)
	if err != nil {
		log.Println("ctr_tracker: category", slug, config.Hostname, err)
		return 0
	}
	var info types.CategoryResult
	if err = json.Unmarshal(raw, &info); err != nil {
		return 0
	}
	if info.AliasCategoryId != nil && *info.AliasCategoryId > 0 {
		return int(*info.AliasCategoryId)
	}
	return int(info.Id)
}

func pongo2CtrTracker(_ *pongo2.Parser, _ *pongo2.Token, arguments *pongo2.Parser) (pongo2.INodeTag, *pongo2.Error) {
	node := &tagCtrTrackerNode{}
	typeToken := arguments.MatchType(pongo2.TokenIdentifier)
	if typeToken == nil {
		if arguments.Remaining() > 0 {
			return nil, arguments.Error("Expected category=<id>, top_content or top_categories", nil)
		}
		return node, nil
	}
	node.pageType = typeToken.Val
	switch node.pageType {
	case "category":
		if arguments.Match(pongo2.TokenSymbol, "=") == nil {
			return nil, arguments.Error("Expected category=<id>", typeToken)
		}
		expression, err := arguments.ParseExpression()
		if err != nil {
			return nil, err
		}
		node.listId = expression
	case "top_content", "top_categories":
	default:
		return nil, arguments.Error("Expected category=<id>, top_content or top_categories", typeToken)
	}
	if arguments.Remaining() > 0 {
		return nil, arguments.Error("Unexpected arguments", nil)
	}
	return node, nil
}
