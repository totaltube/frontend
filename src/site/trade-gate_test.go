package site

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/flosch/pongo2/v6"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/types"
)

func TestTradeGateFunctionIsCallableFromRouteJSContext(t *testing.T) {
	oldConfig := internal.Config
	defer func() { internal.Config = oldConfig }()
	internal.Config = &internal.ConfigT{General: internal.General{TradeGateMode: "off"}}

	config := types.NewConfig()
	ctx := pongo2.Context{}
	addTradeGateFunction(ctx, config, "203.0.113.10")
	value, err := runJsWithContext(map[string]any(ctx), config, false, false,
		"test:trade-gate", `JSON.stringify(trade_gate())`, "trade_gate test")
	if err != nil {
		t.Fatal(err)
	}
	// Key order in JSON.stringify of a Go-map-backed object is not
	// deterministic, so compare the parsed payload instead of the string.
	var got map[string]any
	if err := json.Unmarshal([]byte(value.String()), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"mode": "off", "exempt": false, "reason": ""}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected trade_gate() result: %s", value.String())
	}
}
