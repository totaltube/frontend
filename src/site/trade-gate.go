package site

import (
	"github.com/flosch/pongo2/v6"
	"sersh.com/totaltube/frontend/tradegate"
	"sersh.com/totaltube/frontend/types"
)

func addTradeGateFunction(ctx pongo2.Context, config *types.Config, ip string) {
	ctx["trade_gate"] = func() map[string]any {
		result := tradegate.Check(config, ip)
		return map[string]any{
			"mode":   result.Mode,
			"exempt": result.Exempt,
			"reason": result.Reason,
		}
	}
}
