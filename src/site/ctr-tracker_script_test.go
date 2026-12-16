package site

import (
	"bytes"
	"strings"
	"testing"
	"unicode"

	"sersh.com/totaltube/frontend/internal"
)

// Скрипт отдаётся минифицированным: без комментариев (в исходнике они
// русские), заметно короче исходника, с публичным API window._ct.observe.
func TestCtrTrackerScriptMinified(t *testing.T) {
	out := CtrTrackerScriptBytes()
	if len(out) == 0 || len(out) > len(ctrTrackerScriptSource)/2 {
		t.Fatalf("minified size = %d, source = %d", len(out), len(ctrTrackerScriptSource))
	}
	for _, r := range string(out) {
		if unicode.Is(unicode.Cyrillic, r) {
			t.Fatalf("minified script still contains Cyrillic text")
		}
	}
	for _, keep := range []string{"_ct", "observe", "isTrusted", "data-ct"} {
		if !bytes.Contains(out, []byte(keep)) {
			t.Fatalf("minified script lost %q", keep)
		}
	}
}

// Метка версии в адресе скрипта своя у каждого сайта, меняется с версией и не
// раскрывает её.
func TestCtrTrackerScriptVersionLabel(t *testing.T) {
	config := ctrTrackerTestConfig(t)
	previous := internal.Version
	t.Cleanup(func() { internal.Version = previous })
	internal.Version = "1.2.3"

	a := ctrTrackerVersionedScript(config, "/_s/v.js")
	if !strings.HasPrefix(a, "/_s/v.js?v=") || strings.Contains(a, "1.2.3") || len(a) != len("/_s/v.js?v=")+8 {
		t.Fatalf("label url = %q", a)
	}
	if again := ctrTrackerVersionedScript(config, "/_s/v.js"); again != a {
		t.Fatalf("label must be stable: %q vs %q", again, a)
	}
	if got := ctrTrackerVersionedScript(config, "/_s/v.js?x=1"); !strings.HasPrefix(got, "/_s/v.js?x=1&v=") {
		t.Fatalf("label with query = %q", got)
	}
	config.SiteId = 8
	if other := ctrTrackerVersionedScript(config, "/_s/v.js"); other == a {
		t.Fatalf("another site must get another label")
	}
	config.SiteId = 7
	internal.Version = "1.2.4"
	if next := ctrTrackerVersionedScript(config, "/_s/v.js"); next == a {
		t.Fatalf("another version must get another label")
	}
}
