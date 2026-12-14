package outboundgroup

import (
	"context"
	"errors"
	"reflect"
	"testing"

	C "github.com/metacubex/mihomo/constant"
)

type retryTestProxy struct {
	urlTestProxy
	provider string
	attempts *[]string
	result   C.Conn
}

func (proxy *retryTestProxy) ProxyInfo() C.ProxyInfo {
	return C.ProxyInfo{ProviderName: proxy.provider}
}

func (proxy *retryTestProxy) DialContext(ctx context.Context, metadata *C.Metadata) (C.Conn, error) {
	*proxy.attempts = append(*proxy.attempts, proxy.name+metadata.Host)
	metadata.Host = "changed"
	if proxy.result == nil {
		return nil, errors.New("dial failed")
	}
	return proxy.result, nil
}

type retryTestConn struct{ C.Conn }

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
	chosen, conn, err := group.dialProviders(context.Background(), metadata, primary, proxies)
	if err != nil || chosen != reserve || conn != reserve.result || metadata.Host != ".example" || !reflect.DeepEqual(attempts, []string{"primary.example", "backup.example", "reserve.example"}) {
		t.Fatalf("unexpected failover: %v, %v", attempts, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := group.dialProviders(ctx, metadata, primary, proxies); !errors.Is(err, context.Canceled) || len(attempts) != 3 {
		t.Fatal("dialed after cancellation")
	}
}
