package db

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/seancfoley/ipaddress-go/ipaddr"
	"github.com/tidwall/gjson"
	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/helpers"
)

const (
	sefinekCrawlersURL       = "https://raw.githubusercontent.com/sefinek/trusted-ips-whitelist/main/lists/all-crawlers-ips.json"
	sefinekAIIPsURL          = "https://raw.githubusercontent.com/sefinek/trusted-ips-whitelist/main/lists/all-ai-ips.json"
	sefinekMonitoringIPsURL  = "https://raw.githubusercontent.com/sefinek/trusted-ips-whitelist/main/lists/all-monitoring-ips.json"
	sefinekInfrastructureURL = "https://raw.githubusercontent.com/sefinek/trusted-ips-whitelist/main/lists/all-infrastructure-ips.json"
	sefinekIPListCacheTTL    = time.Hour * 24
	sefinekIPListStaleTTL    = time.Hour * 100500
	seBotRangesCacheKey      = "se_bot_sefinek_v1"
	aiBotRangesCacheKey      = "ai_bot_ranges_v1"
	monitoringRangesCacheKey = "monitoring_bot_ranges_v1"
	infrastructureCacheKey   = "infrastructure_bot_ranges_v1"
)

type botIPTrie struct {
	mu     sync.Mutex
	v4     *ipaddr.Trie[*ipaddr.Address]
	v6     *ipaddr.Trie[*ipaddr.Address]
	loaded time.Time
}

var (
	seBotTrie             botIPTrie
	aiBotTrie             botIPTrie
	monitoringBotTrie     botIPTrie
	infrastructureBotTrie botIPTrie
)

func parseSefinekIPList(bt []byte) []string {
	out := make([]string, 0, 1024)
	gjson.ParseBytes(bt).ForEach(func(_, value gjson.Result) bool {
		ip := strings.TrimSpace(value.Get("ip").String())
		if ip != "" {
			out = append(out, ip)
		}
		return true
	})
	return out
}

func fetchSefinekList(u string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "totaltube-frontend/bot-ranges")
	req.Close = true
	client := &http.Client{Timeout: time.Second * 60}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	bt, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", u, resp.StatusCode)
	}
	return bt, nil
}

func cachedIPRanges(cacheKey, url string) (ranges []string, err error) {
	var resultRaw []byte
	resultRaw, err = GetCachedTimeout(cacheKey, sefinekIPListCacheTTL, sefinekIPListStaleTTL, func() ([]byte, error) {
		bt, fetchErr := fetchSefinekList(url)
		if fetchErr != nil {
			return nil, fetchErr // keep the last successful snapshot
		}
		ipRanges := parseSefinekIPList(bt)
		if len(ipRanges) == 0 {
			return nil, fmt.Errorf("%s: empty IP list from %s", cacheKey, url)
		}
		return helpers.ToJSON(ipRanges), nil
	}, false)
	if err != nil {
		log.Println(err)
		return
	}
	arr := gjson.ParseBytes(resultRaw).Array()
	ranges = make([]string, 0, len(arr))
	for _, el := range arr {
		if s := el.String(); s != "" {
			ranges = append(ranges, s)
		}
	}
	return
}

func mergeIPRanges(parts ...[]string) []string {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out := make([]string, 0, n)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func minionWhitelistRanges() []string {
	w, err := api.GetWhitelistBots()
	if err != nil {
		log.Println(err)
		return nil
	}
	return w
}

// GetSEBotRanges merges baked-in Google/Bing/Yandex/Baidu CIDRs with the last
// successful sefinek crawlers snapshot and the minion whitelist. A GitHub
// outage keeps the previous sefinek snapshot (stale cache) and the baked-in
// ranges; it never wipes a good list.
func GetSEBotRanges() ([]string, error) {
	remote, err := cachedIPRanges(seBotRangesCacheKey, sefinekCrawlersURL)
	if err != nil {
		log.Println(err)
		remote = nil
	}
	return mergeIPRanges(seBotFallbackCIDRs, remote, minionWhitelistRanges()), nil
}

func GetAIBotRanges() ([]string, error) {
	return cachedIPRanges(aiBotRangesCacheKey, sefinekAIIPsURL)
}

func GetMonitoringBotRanges() ([]string, error) {
	return cachedIPRanges(monitoringRangesCacheKey, sefinekMonitoringIPsURL)
}

func GetInfrastructureBotRanges() ([]string, error) {
	return cachedIPRanges(infrastructureCacheKey, sefinekInfrastructureURL)
}

func buildBotTries(ranges []string) (v4, v6 *ipaddr.Trie[*ipaddr.Address]) {
	v4 = ipaddr.NewTrie[*ipaddr.Address]()
	v6 = ipaddr.NewTrie[*ipaddr.Address]()
	for _, r := range ranges {
		a := ipaddr.NewIPAddressString(r).GetAddress()
		if a == nil {
			continue
		}
		addr := a.ToAddressBase()
		if addr.IsIPv4() {
			v4.Add(addr)
			continue
		}
		v6.Add(addr)
	}
	if v4.IsEmpty() {
		v4.Add(ipaddr.NewIPAddressString("8.8.8.8").GetAddress().ToAddressBase())
	}
	if v6.IsEmpty() {
		v6.Add(ipaddr.NewIPAddressString("::2").GetAddress().ToAddressBase())
	}
	return
}

func (t *botIPTrie) contains(ip string, load func() ([]string, error)) (ok bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
			log.Println(err)
		}
	}()
	t.mu.Lock()
	initialized := t.v4 != nil
	if t.v4 == nil || time.Since(t.loaded) > time.Hour {
		if initialized {
			t.mu.Unlock()
		}
		var ranges []string
		ranges, err = load()
		if err != nil {
			if !initialized {
				t.mu.Unlock()
			}
			return
		}
		if initialized {
			t.mu.Lock()
		}
		t.v4, t.v6 = buildBotTries(ranges)
		t.loaded = time.Now()
	}
	defer t.mu.Unlock()
	addrStr := ipaddr.NewIPAddressString(ip).GetAddress()
	if addrStr == nil {
		return false, nil
	}
	addr := addrStr.ToAddressBase()
	var triePath *ipaddr.ContainmentPath[*ipaddr.Address]
	if addr.IsIPv4() {
		triePath = t.v4.ElementsContaining(addr)
	} else {
		triePath = t.v6.ElementsContaining(addr)
	}
	ok = triePath.Count() > 0
	return
}

func CheckIfSeBot(ip string) (bool, error) {
	return seBotTrie.contains(ip, GetSEBotRanges)
}

func CheckIfAIBot(ip string) (bool, error) {
	return aiBotTrie.contains(ip, GetAIBotRanges)
}

func CheckIfMonitoringBot(ip string) (bool, error) {
	return monitoringBotTrie.contains(ip, GetMonitoringBotRanges)
}

func CheckIfInfrastructureBot(ip string) (bool, error) {
	return infrastructureBotTrie.contains(ip, GetInfrastructureBotRanges)
}
