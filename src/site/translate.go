package site

import (
	"fmt"

	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

func deferredTranslate(from string, to string, text any, _ string, _ bool, config *types.Config) (translation any) {
	var readyText string
	switch t := text.(type) {
	case *string:
		if t != nil {
			readyText = *t
		}
	case string:
		readyText = t
	case []string:
		result := make([]string, 0, len(t))
		for _, s := range t {
			if s == "" {
				result = append(result, "")
				continue
			}
			if config != nil {
				if tr, ok := config.Translations[to]; ok {
					if trr, okk := tr[s]; okk {
						result = append(result, trr)
						continue
					}
				}
			}
			if tr, ok := internal.Config.Translations[to]; ok {
				if trr, okk := tr[s]; okk {
					result = append(result, trr)
					continue
				}
			}
			result = append(result, s)
		}
		translation = result
		return
	default:
		readyText = fmt.Sprintf("%v", t)
	}
	if from == to {
		return readyText
	}
	if readyText == "" || readyText == "<nil>" {
		return ""
	}
	if config != nil {
		if tr, ok := config.Translations[to]; ok {
			if trr, okk := tr[readyText]; okk {
				translation = trr
				return
			}
		}
	}
	if tr, ok := internal.Config.Translations[to]; ok {
		if trr, okk := tr[readyText]; okk {
			translation = trr
			return
		}
	}
	return readyText
}
