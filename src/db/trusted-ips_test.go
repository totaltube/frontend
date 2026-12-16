package db

import (
	"testing"
)

func TestParseSefinekIPList(t *testing.T) {
	raw := []byte(`[
		{"ip":"87.250.224.221","name":"YandexBot"},
		{"ip":"4.144.182.50/32","name":"DuckDuckBot"},
		{"ip":"","name":"skip"},
		{"name":"no-ip"}
	]`)
	got := parseSefinekIPList(raw)
	if len(got) != 2 || got[0] != "87.250.224.221" || got[1] != "4.144.182.50/32" {
		t.Fatalf("parseSefinekIPList = %#v", got)
	}
}

func TestSeBotFallbackCoversMajorEngines(t *testing.T) {
	var trie botIPTrie
	ok, err := trie.contains("66.249.66.1", func() ([]string, error) { return seBotFallbackCIDRs, nil })
	if err != nil || !ok {
		t.Fatalf("googlebot 66.249.66.1: ok=%v err=%v", ok, err)
	}
	ok, err = trie.contains("157.55.39.10", func() ([]string, error) { return seBotFallbackCIDRs, nil })
	if err != nil || !ok {
		t.Fatalf("bingbot 157.55.39.10: ok=%v err=%v", ok, err)
	}
	ok, err = trie.contains("87.250.224.221", func() ([]string, error) { return seBotFallbackCIDRs, nil })
	if err != nil || !ok {
		t.Fatalf("yandex 87.250.224.221: ok=%v err=%v", ok, err)
	}
	ok, err = trie.contains("220.181.108.10", func() ([]string, error) { return seBotFallbackCIDRs, nil })
	if err != nil || !ok {
		t.Fatalf("baidu 220.181.108.10: ok=%v err=%v", ok, err)
	}
}

func TestBotIPTrieContains(t *testing.T) {
	var trie botIPTrie
	load := func() ([]string, error) {
		return []string{"87.250.224.0/19", "1.2.3.4"}, nil
	}
	ok, err := trie.contains("87.250.224.221", load)
	if err != nil || !ok {
		t.Fatalf("yandex range: ok=%v err=%v", ok, err)
	}
	ok, err = trie.contains("1.2.3.4", load)
	if err != nil || !ok {
		t.Fatalf("host ip: ok=%v err=%v", ok, err)
	}
	ok, err = trie.contains("8.8.4.4", load)
	if err != nil || ok {
		t.Fatalf("outside range should miss: ok=%v err=%v", ok, err)
	}
	ok, err = trie.contains("not-an-ip", load)
	if err != nil || ok {
		t.Fatalf("garbage ip: ok=%v err=%v", ok, err)
	}
}
