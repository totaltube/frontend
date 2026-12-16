package internal

import (
	"testing"

	"sersh.com/totaltube/frontend/types"
)

func TestModelsMinContentEffectiveConfig(t *testing.T) {
	previous := Config
	t.Cleanup(func() { Config = previous })

	intPtr := func(v int) *int { return &v }

	for _, test := range []struct {
		name     string
		global   int
		site     *int
		expected int
	}{
		{name: "site unset inherits global default", global: 0, site: nil, expected: 0},
		{name: "site unset inherits global threshold", global: 30, site: nil, expected: 30},
		{name: "site explicit zero disables global threshold", global: 30, site: intPtr(0), expected: 0},
		{name: "site explicit threshold overrides global", global: 30, site: intPtr(12), expected: 12},
		{name: "negative global threshold disables filtering", global: -1, site: nil, expected: 0},
		{name: "negative site threshold disables filtering", global: 30, site: intPtr(-5), expected: 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			Config = &ConfigT{General: General{ModelsMinContent: test.global}}
			siteConfig := types.NewConfig()
			siteConfig.General.ModelsMinContent = test.site

			if got := ModelsMinContent(siteConfig); got != test.expected {
				t.Fatalf("ModelsMinContent() = %d, want %d", got, test.expected)
			}
		})
	}
}
