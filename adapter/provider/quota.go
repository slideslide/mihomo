package provider

import (
	"strconv"
	"strings"
	"time"

	"github.com/metacubex/mihomo/component/profile/cachefile"
)

type subscriptionQuota struct {
	expires   int64
	exhausted bool
}

func parseSubscriptionQuota(userinfo string) subscriptionQuota {
	values := make(map[string]int64, 4)
	for _, field := range strings.Split(userinfo, ";") {
		name, value, ok := strings.Cut(field, "=")
		if !ok {
			continue
		}
		name = strings.ToLower(strings.TrimSpace(name))
		switch name {
		case "upload", "download", "total", "expire":
			parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			if err != nil || parsed < 0 {
				delete(values, name)
				continue
			}
			values[name] = parsed
		}
	}
	capacity := values["total"]
	upload, hasUpload := values["upload"]
	download, hasDownload := values["download"]
	return subscriptionQuota{
		expires: values["expire"],
		exhausted: capacity > 0 && hasUpload && hasDownload &&
			(upload >= capacity || download >= capacity-upload),
	}
}

func (pp *proxySetProvider) getSubscriptionInfo() *SubscriptionInfo {
	pp.mutex.RLock()
	defer pp.mutex.RUnlock()
	return pp.subscriptionInfo
}

func (pp *proxySetProvider) setSubscriptionInfo(userinfo string, persist bool) {
	var info *SubscriptionInfo
	if userinfo != "" {
		info = NewSubscriptionInfo(userinfo)
	}
	quota := parseSubscriptionQuota(userinfo)
	pp.mutex.Lock()
	defer pp.mutex.Unlock()
	pp.subscriptionInfo = info
	pp.quota = quota
	if persist {
		cachefile.Cache().SetSubscriptionInfo(pp.Name(), userinfo)
	}
}

func (pp *proxySetProvider) SubscriptionExhausted(now time.Time) bool {
	pp.mutex.RLock()
	quota := pp.quota
	pp.mutex.RUnlock()
	return quota.exhausted || (quota.expires > 0 && now.Unix() >= quota.expires)
}
