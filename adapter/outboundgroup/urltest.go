package outboundgroup

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/metacubex/mihomo/common/callback"
	N "github.com/metacubex/mihomo/common/net"
	"github.com/metacubex/mihomo/common/utils"
	C "github.com/metacubex/mihomo/constant"
	P "github.com/metacubex/mihomo/constant/provider"
)

type URLTestOption struct {
	Tolerance      uint16 `group:"tolerance,omitempty"`
	RetryProviders bool   `group:"retry-providers,omitempty"`
}

type URLTest struct {
	*GroupBase
	stateMux       sync.RWMutex
	selected       string
	testUrl        string
	expectedStatus string
	tolerance      uint16
	disableUDP     bool
	fastName       string
	retryProviders bool
}

func (u *URLTest) Now() string {
	return u.fast(false).Name()
}

func (u *URLTest) Set(name string) error {
	var p C.Proxy
	for _, proxy := range u.GetProxies(false) {
		if proxy.Name() == name {
			p = proxy
			break
		}
	}
	if p == nil {
		return errors.New("proxy not exist")
	}
	u.ForceSet(name)
	return nil
}

func (u *URLTest) getSelected() string {
	u.stateMux.RLock()
	defer u.stateMux.RUnlock()
	return u.selected
}

func (u *URLTest) ForceSet(name string) {
	u.stateMux.Lock()
	u.selected = name
	u.stateMux.Unlock()
}

// DialContext implements C.ProxyAdapter
func (u *URLTest) DialContext(ctx context.Context, metadata *C.Metadata) (c C.Conn, err error) {
	proxies := u.GetProxies(true)
	proxy, fixed := u.choose(proxies)
	if u.retryProviders && !fixed && proxy.ProxyInfo().ProviderName != "" {
		proxy, c, err = dialProviders(ctx, metadata, proxy, proxies, u.testUrl)
	} else {
		c, err = proxy.DialContext(ctx, metadata)
	}
	if err == nil {
		c.AppendToChains(u)
	} else {
		u.onDialFailed(proxy.Type(), err, u.healthCheck)
	}

	if N.NeedHandshake(c) {
		c = callback.NewFirstWriteCallBackConn(c, func(err error) {
			if err == nil {
				u.onDialSuccess()
			} else {
				u.onDialFailed(proxy.Type(), err, u.healthCheck)
			}
		})
	}

	return c, err
}

// ListenPacketContext implements C.ProxyAdapter
func (u *URLTest) ListenPacketContext(ctx context.Context, metadata *C.Metadata) (C.PacketConn, error) {
	proxy := u.fast(true)
	pc, err := proxy.ListenPacketContext(ctx, metadata)
	if err == nil {
		pc.AppendToChains(u)
	} else {
		u.onDialFailed(proxy.Type(), err, u.healthCheck)
	}

	return pc, err
}

// Unwrap implements C.ProxyAdapter
func (u *URLTest) Unwrap(metadata *C.Metadata, touch bool) C.Proxy {
	return u.fast(touch)
}

func (u *URLTest) fast(touch bool) C.Proxy {
	proxy, _ := u.choose(u.GetProxies(touch))
	return proxy
}

func (u *URLTest) choose(proxies []C.Proxy) (C.Proxy, bool) {
	u.stateMux.Lock()
	defer u.stateMux.Unlock()

	var best, current C.Proxy
	var bestDelay, currentDelay uint16
	for _, proxy := range proxies {
		if !proxy.AliveForTestUrl(u.testUrl) {
			continue
		}
		name := proxy.Name()
		if u.selected != "" && name == u.selected {
			u.fastName = name
			return proxy, true
		}
		delay := proxy.LastDelayForTestUrl(u.testUrl)
		if name == u.fastName && current == nil {
			current, currentDelay = proxy, delay
		}
		if best == nil || delay < bestDelay {
			best, bestDelay = proxy, delay
		}
	}
	if best == nil {
		best = proxies[0]
	} else if current != nil && (bestDelay == 0xffff ||
		(currentDelay != 0xffff && uint32(currentDelay) <= uint32(bestDelay)+uint32(u.tolerance))) {
		best = current
	}
	u.fastName = best.Name()
	return best, false
}

// SupportUDP implements C.ProxyAdapter
func (u *URLTest) SupportUDP() bool {
	if u.disableUDP {
		return false
	}
	return u.fast(false).SupportUDP()
}

// IsL3Protocol implements C.ProxyAdapter
func (u *URLTest) IsL3Protocol(metadata *C.Metadata) bool {
	return u.fast(false).IsL3Protocol(metadata)
}

// MarshalJSON implements C.ProxyAdapter
func (u *URLTest) MarshalJSON() ([]byte, error) {
	all := []string{}
	for _, proxy := range u.GetProxies(false) {
		all = append(all, proxy.Name())
	}
	return json.Marshal(map[string]any{
		"type":           u.Type().String(),
		"now":            u.Now(),
		"all":            all,
		"testUrl":        u.testUrl,
		"expectedStatus": u.expectedStatus,
		"retryProviders": u.retryProviders,
		"fixed":          u.getSelected(),
		"hidden":         u.Hidden(),
		"icon":           u.Icon(),
		"emptyFallback":  u.EmptyFallback().Name(),
	})
}

func (u *URLTest) Providers() []P.ProxyProvider {
	return u.providers
}

func (u *URLTest) Proxies() []C.Proxy {
	return u.GetProxies(false)
}

func (u *URLTest) URLTest(ctx context.Context, url string, expectedStatus utils.IntRanges[uint16]) (map[string]uint16, error) {
	return u.GroupBase.URLTest(ctx, u.testUrl, expectedStatus)
}

func NewURLTest(option GroupCommonOption, urlTestOption URLTestOption, emptyFallback C.Proxy, providers []P.ProxyProvider) (*URLTest, error) {
	if emptyFallback == nil {
		return nil, errors.New("empty fallback proxy not exist")
	}
	urlTest := &URLTest{
		GroupBase: NewGroupBase(GroupBaseOption{
			Name:           option.Name,
			Type:           C.URLTest,
			Hidden:         option.Hidden,
			Icon:           option.Icon,
			Filter:         option.Filter,
			ExcludeFilter:  option.ExcludeFilter,
			ExcludeType:    option.ExcludeType,
			TestTimeout:    option.TestTimeout,
			MaxFailedTimes: option.MaxFailedTimes,
			EmptyFallback:  emptyFallback,
			Providers:      providers,
		}),
		disableUDP:     option.DisableUDP,
		testUrl:        option.URL,
		expectedStatus: option.ExpectedStatus,
		tolerance:      urlTestOption.Tolerance,
		retryProviders: urlTestOption.RetryProviders,
	}

	return urlTest, nil
}
