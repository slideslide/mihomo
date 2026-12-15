package outboundgroup

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/metacubex/mihomo/common/callback"
	N "github.com/metacubex/mihomo/common/net"
	"github.com/metacubex/mihomo/common/utils"
	C "github.com/metacubex/mihomo/constant"
	P "github.com/metacubex/mihomo/constant/provider"
)

type FallbackOption struct {
	RetryProviders bool `group:"retry-providers,omitempty"`
}

type Fallback struct {
	*GroupBase
	disableUDP     bool
	testUrl        string
	selectionMu    sync.Mutex
	selected       string
	retryProviders bool
	expectedStatus string
}

func (f *Fallback) Now() string {
	proxy := f.findAliveProxy(false)
	return proxy.Name()
}

// DialContext implements C.ProxyAdapter
func (f *Fallback) DialContext(ctx context.Context, metadata *C.Metadata) (C.Conn, error) {
	proxies := f.GetProxies(true)
	proxy := f.choose(proxies)
	var c C.Conn
	var err error
	if f.retryProviders {
		proxy, c, err = dialProviders(ctx, metadata, proxy, proxies, f.testUrl)
	} else {
		c, err = proxy.DialContext(ctx, metadata)
	}
	if err == nil {
		c.AppendToChains(f)
	} else {
		f.onDialFailed(proxy.Type(), err, f.healthCheck)
	}

	if N.NeedHandshake(c) {
		c = callback.NewFirstWriteCallBackConn(c, func(err error) {
			if err == nil {
				f.onDialSuccess()
			} else {
				f.onDialFailed(proxy.Type(), err, f.healthCheck)
			}
		})
	}

	return c, err
}

// ListenPacketContext implements C.ProxyAdapter
func (f *Fallback) ListenPacketContext(ctx context.Context, metadata *C.Metadata) (C.PacketConn, error) {
	proxy := f.findAliveProxy(true)
	pc, err := proxy.ListenPacketContext(ctx, metadata)
	if err == nil {
		pc.AppendToChains(f)
	}

	return pc, err
}

// SupportUDP implements C.ProxyAdapter
func (f *Fallback) SupportUDP() bool {
	if f.disableUDP {
		return false
	}

	proxy := f.findAliveProxy(false)
	return proxy.SupportUDP()
}

// IsL3Protocol implements C.ProxyAdapter
func (f *Fallback) IsL3Protocol(metadata *C.Metadata) bool {
	return f.findAliveProxy(false).IsL3Protocol(metadata)
}

// MarshalJSON implements C.ProxyAdapter
func (f *Fallback) MarshalJSON() ([]byte, error) {
	all := []string{}
	for _, proxy := range f.GetProxies(false) {
		all = append(all, proxy.Name())
	}
	return json.Marshal(map[string]any{
		"type":           f.Type().String(),
		"now":            f.Now(),
		"all":            all,
		"testUrl":        f.testUrl,
		"expectedStatus": f.expectedStatus,
		"retryProviders": f.retryProviders,
		"fixed":          f.fixedName(),
		"hidden":         f.Hidden(),
		"icon":           f.Icon(),
		"emptyFallback":  f.EmptyFallback().Name(),
	})
}

// Unwrap implements C.ProxyAdapter
func (f *Fallback) Unwrap(metadata *C.Metadata, touch bool) C.Proxy {
	proxy := f.findAliveProxy(touch)
	return proxy
}

func (f *Fallback) findAliveProxy(touch bool) C.Proxy {
	return f.choose(f.GetProxies(touch))
}

func (f *Fallback) fixedName() string {
	f.selectionMu.Lock()
	defer f.selectionMu.Unlock()
	return f.selected
}

func (f *Fallback) choose(proxies []C.Proxy) C.Proxy {
	f.selectionMu.Lock()
	defer f.selectionMu.Unlock()
	var pending C.Proxy
	var first C.Proxy
	for _, proxy := range proxies {
		if !proxy.AliveForTestUrl(f.testUrl) {
			continue
		}
		if f.selected != "" && proxy.Name() == f.selected {
			return proxy
		}
		if pending == nil {
			pending = proxy
		}
		if first == nil && (!f.retryProviders || proxy.LastDelayForTestUrl(f.testUrl) != 0xffff) {
			first = proxy
			if f.selected == "" {
				return first
			}
		}
	}
	f.selected = ""
	if first != nil {
		return first
	}
	if pending != nil {
		return pending
	}
	return proxies[0]
}

func dialProviders(ctx context.Context, metadata *C.Metadata, first C.Proxy, proxies []C.Proxy, testURL string) (C.Proxy, C.Conn, error) {
	if err := ctx.Err(); err != nil {
		return first, nil, err
	}
	const maxProviders = 4
	candidates := make([]C.Proxy, 1, maxProviders)
	candidates[0] = first
	seen := map[string]bool{first.ProxyInfo().ProviderName: true}
	for _, proxy := range proxies {
		providerName := proxy.ProxyInfo().ProviderName
		if providerName == "" || seen[providerName] || !proxy.AliveForTestUrl(testURL) || proxy.LastDelayForTestUrl(testURL) == 0xffff {
			continue
		}
		seen[providerName] = true
		candidates = append(candidates, proxy)
		if len(candidates) == maxProviders {
			break
		}
	}
	last := first
	var err error
	for index, proxy := range candidates {
		if cancelErr := ctx.Err(); cancelErr != nil {
			return last, nil, cancelErr
		}
		if index > 0 && (!proxy.AliveForTestUrl(testURL) || proxy.LastDelayForTestUrl(testURL) == 0xffff) {
			continue
		}
		last = proxy
		attempt := ctx
		var cancel context.CancelFunc
		remaining := len(candidates) - index
		if deadline, ok := ctx.Deadline(); ok && remaining > 1 {
			attempt, cancel = context.WithTimeout(ctx, time.Until(deadline)/time.Duration(remaining))
		}
		var conn C.Conn
		conn, err = proxy.DialContext(attempt, metadata.Clone())
		if cancel != nil {
			cancel()
		}
		if err == nil || conn != nil || ctx.Err() != nil || errors.Is(err, C.ErrNotSupport) {
			return proxy, conn, err
		}
	}
	return last, nil, err
}

func (f *Fallback) Set(name string) error {
	var p C.Proxy
	for _, proxy := range f.GetProxies(false) {
		if proxy.Name() == name {
			p = proxy
			break
		}
	}

	if p == nil {
		return errors.New("proxy not exist")
	}

	f.ForceSet(name)
	if !p.AliveForTestUrl(f.testUrl) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond*time.Duration(5000))
		defer cancel()
		expectedStatus, _ := utils.NewUnsignedRanges[uint16](f.expectedStatus)
		_, _ = p.URLTest(ctx, f.testUrl, expectedStatus)
	}

	return nil
}

func (f *Fallback) ForceSet(name string) {
	f.selectionMu.Lock()
	defer f.selectionMu.Unlock()
	f.selected = name
}

func (f *Fallback) Providers() []P.ProxyProvider {
	return f.providers
}

func (f *Fallback) Proxies() []C.Proxy {
	return f.GetProxies(false)
}

func NewFallback(option GroupCommonOption, fallbackOption FallbackOption, emptyFallback C.Proxy, providers []P.ProxyProvider) (*Fallback, error) {
	return &Fallback{
		GroupBase: NewGroupBase(GroupBaseOption{
			Name:           option.Name,
			Type:           C.Fallback,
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
		retryProviders: fallbackOption.RetryProviders,
		testUrl:        option.URL,
		expectedStatus: option.ExpectedStatus,
	}, nil
}
