package db

import (
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/seancfoley/ipaddress-go/ipaddr"
	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/helpers"
)

var botTrieIpv4 *ipaddr.Trie[*ipaddr.Address]
var botTrieIpv6 *ipaddr.Trie[*ipaddr.Address]
var botCheckMutex sync.Mutex
var lastBotTrieUpdate = time.Now().Add(-time.Hour * 24)

// CheckIfBadBot checks if the IP is a bad bot
func CheckIfBadBot(ip string, userAgent string) (isBadBot bool, err error) {
	botCheckMutex.Lock()
	if lastBotTrieUpdate.Before(time.Now().Add(-time.Minute*5)) || botTrieIpv4 == nil {
		lastBotTrieUpdate = time.Now()
		var initialized = botTrieIpv4 != nil
		if initialized {
			// если уже инициализированы боты какими-либо значениями, то используем их временно в других горутинах,
			// пока обновляем
			botCheckMutex.Unlock()
		}
		cacheKey := fmt.Sprintf("bad_bots_list:%s:%s", ip, userAgent)
		var cached []byte
		cached, err = GetCachedTimeout(cacheKey, time.Minute*10, time.Hour*100500, func() (result []byte, err error) {
			var bots []string
			bots, err = api.GetBadBots()
			if err != nil {
				log.Println(err)
				return
			}
			result = helpers.ToJSON(bots)
			return
		}, false)
		if err != nil {
			log.Println(err)
			if !initialized {
				botCheckMutex.Unlock()
			}
			return
		}
		var bots []string
		helpers.FromJSON(cached, &bots)
		if initialized {
			botCheckMutex.Lock()
		}
		botTrieIpv4 = ipaddr.NewTrie[*ipaddr.Address]()
		botTrieIpv6 = ipaddr.NewTrie[*ipaddr.Address]()
		for _, r := range bots {
			addr := ipaddr.NewIPAddressString(r).GetAddress().ToAddressBase()
			if addr.IsIPv4() {
				botTrieIpv4.Add(addr)
			} else {
				botTrieIpv6.Add(addr)
			}
		}
		if botTrieIpv4.IsEmpty() {
			botTrieIpv4.Add(ipaddr.NewIPAddressString("127.0.0.3").GetAddress().ToAddressBase())
		}
		if botTrieIpv6.IsEmpty() {
			botTrieIpv6.Add(ipaddr.NewIPAddressString("::3").GetAddress().ToAddressBase())
		}
	}
	addr := ipaddr.NewIPAddressString(ip).GetAddress().ToAddressBase()
	var triePath *ipaddr.ContainmentPath[*ipaddr.Address]
	if addr.IsIPv4() {
		triePath = botTrieIpv4.ElementsContaining(addr)
	} else {
		triePath = botTrieIpv6.ElementsContaining(addr)
	}
	if triePath.Count() > 0 {
		isBadBot = true
	}
	botCheckMutex.Unlock()
	return
}
