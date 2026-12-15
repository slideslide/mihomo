package outboundgroup

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/metacubex/mihomo/common/utils"
	C "github.com/metacubex/mihomo/constant"
	P "github.com/metacubex/mihomo/constant/provider"
)

type retryTestProxy struct {
	urlTestProxy
	provider string
	attempts *[]string
	result   C.Conn
	stall    bool
}

func (proxy *retryTestProxy) ProxyInfo() C.ProxyInfo {
	return C.ProxyInfo{ProviderName: proxy.provider}
}

func (proxy *retryTestProxy) Adapter() C.ProxyAdapter {
	return nil
}

func (proxy *retryTestProxy) DialContext(ctx context.Context, metadata *C.Metadata) (C.Conn, error) {
	*proxy.attempts = append(*proxy.attempts, proxy.name+metadata.Host)
	metadata.Host = "changed"
	if proxy.stall {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if proxy.result == nil {
		return nil, errors.New("dial failed")
	}
	return proxy.result, nil
}

type retryTestConn struct{ C.Conn }

func (*retryTestConn) AppendToChains(C.ProxyAdapter) {}

type retryTestProvider struct {
	P.ProxyProvider
	name    string
	proxies []C.Proxy
}

func (provider *retryTestProvider) Name() string                                                 { return provider.name }
func (provider *retryTestProvider) VehicleType() P.VehicleType                                   { return P.HTTP }
func (provider *retryTestProvider) Proxies() []C.Proxy                                           { return provider.proxies }
func (provider *retryTestProvider) Count() int                                                   { return len(provider.proxies) }
func (provider *retryTestProvider) Version() uint32                                              { return 1 }
func (*retryTestProvider) Touch()                                                                {}
func (*retryTestProvider) HealthCheck()                                                          {}
func (*retryTestProvider) HealthCheckURL() string                                                { return "" }
func (*retryTestProvider) RegisterHealthCheckTask(string, utils.IntRanges[uint16], string, uint) {}

func TestURLTestRetryProviders(t *testing.T) {
	var attempts []string
	fast := &retryTestProxy{urlTestProxy: urlTestProxy{name: "fast", alive: true, delay: 5}, provider: "two", attempts: &attempts}
	reserve := &retryTestProxy{urlTestProxy: urlTestProxy{name: "reserve", alive: true, delay: 20}, provider: "one", attempts: &attempts, result: &retryTestConn{}}
	providers := map[string]P.ProxyProvider{
		"one": &retryTestProvider{name: "one", proxies: []C.Proxy{reserve}},
		"two": &retryTestProvider{name: "two", proxies: []C.Proxy{fast}},
	}
	parsed, err := ParseProxyGroup(map[string]any{
		"name": "region", "type": "url-test", "use": []string{"one", "two"},
		"retry-providers": true, "empty-fallback": "empty",
	}, map[string]C.Proxy{"empty": reserve}, providers, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	group := parsed.(*URLTest)
	conn, err := group.DialContext(context.Background(), &C.Metadata{})
	if err != nil || conn != reserve.result || !reflect.DeepEqual(attempts, []string{"fast", "reserve"}) || group.Now() != "fast" {
		t.Fatalf("automatic failover changed ranking or missed reserve: %v %v", attempts, err)
	}
	for _, pinned := range []bool{true, false} {
		attempts = nil
		group.retryProviders = pinned
		group.ForceSet("")
		if pinned {
			group.ForceSet("fast")
		}
		fast.result = &retryTestConn{}
		if _, err := group.DialContext(context.Background(), &C.Metadata{}); err != nil || !reflect.DeepEqual(attempts, []string{"fast"}) {
			t.Fatalf("unexpected attempts: %v %v", attempts, err)
		}
	}
}

func TestFallbackRetryProviders(t *testing.T) {
	var attempts []string
	node := func(name, provider string, delay uint16) *retryTestProxy {
		return &retryTestProxy{urlTestProxy: urlTestProxy{name: name, alive: true, delay: delay}, provider: provider, attempts: &attempts}
	}
	primary := node("primary", "one", 45)
	backup := node("backup", "two", 10)
	reserve := node("reserve", "three", 50)
	reserve.result = &retryTestConn{}
	pending := node("pending", "other", 0xffff)
	proxies := []C.Proxy{pending, primary, node("duplicate", "one", 20), backup, reserve}
	group := &Fallback{}
	if group.choose(proxies) != pending {
		t.Fatal("default order changed")
	}
	group.retryProviders = true
	if group.choose(proxies) != primary {
		t.Fatal("expected first measured candidate")
	}
	group.ForceSet("backup")
	if group.choose(proxies) != backup {
		t.Fatal("healthy fixed choice ignored")
	}
	backup.alive = false
	if group.choose(proxies) != primary || group.fixedName() != "" {
		t.Fatal("failed fixed choice hid earlier candidates")
	}
	backup.alive = true
	metadata := &C.Metadata{Host: ".example"}
	chosen, conn, err := dialProviders(context.Background(), metadata, primary, proxies, group.testUrl)
	if err != nil || chosen != reserve || conn != reserve.result || metadata.Host != ".example" || !reflect.DeepEqual(attempts, []string{"primary.example", "backup.example", "reserve.example"}) {
		t.Fatalf("unexpected failover: %v, %v", attempts, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := dialProviders(ctx, metadata, primary, proxies, group.testUrl); !errors.Is(err, context.Canceled) || len(attempts) != 3 {
		t.Fatal("dialed after cancellation")
	}
}

func TestFallbackRetryProvidersConfig(t *testing.T) {
	var attempts []string
	primary := &retryTestProxy{urlTestProxy: urlTestProxy{name: "primary", alive: true, delay: 45}, provider: "one", attempts: &attempts}
	backup := &retryTestProxy{urlTestProxy: urlTestProxy{name: "backup", alive: true, delay: 10}, provider: "two", attempts: &attempts}
	reserve := &retryTestProxy{urlTestProxy: urlTestProxy{name: "reserve", alive: true, delay: 50}, provider: "three", attempts: &attempts, result: &retryTestConn{}}
	providers := map[string]P.ProxyProvider{
		"one":   &retryTestProvider{name: "one", proxies: []C.Proxy{primary}},
		"two":   &retryTestProvider{name: "two", proxies: []C.Proxy{backup}},
		"three": &retryTestProvider{name: "three", proxies: []C.Proxy{reserve}},
	}
	empty := &retryTestProxy{urlTestProxy: urlTestProxy{name: "empty"}}
	parsed, err := ParseProxyGroup(map[string]any{
		"name":            "provider-fallback",
		"type":            "fallback",
		"use":             []string{"one", "two", "three"},
		"empty-fallback":  "empty",
		"retry-providers": true,
	}, map[string]C.Proxy{"empty": empty}, providers, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	group := parsed.(*Fallback)
	if !group.retryProviders {
		t.Fatal("retry-providers was not applied to the parsed group")
	}
	conn, err := group.DialContext(context.Background(), &C.Metadata{Host: ".example"})
	if err != nil || conn != reserve.result || !reflect.DeepEqual(attempts, []string{"primary.example", "backup.example", "reserve.example"}) {
		t.Fatalf("parsed fallback did not retry providers: attempts=%v, conn=%v, err=%v", attempts, conn, err)
	}
	attempts = nil
	primary.stall, backup.stall = true, true
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	conn, err = group.DialContext(ctx, &C.Metadata{Host: ".example"})
	if err != nil || ctx.Err() != nil || conn != reserve.result || !reflect.DeepEqual(attempts, []string{"primary.example", "backup.example", "reserve.example"}) {
		t.Fatalf("stalled providers consumed the shared deadline: attempts=%v, err=%v", attempts, err)
	}
}
