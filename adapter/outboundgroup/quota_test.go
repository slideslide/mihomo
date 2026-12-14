package outboundgroup

import (
	"testing"
	"time"

	C "github.com/metacubex/mihomo/constant"
	P "github.com/metacubex/mihomo/constant/provider"
)

type quotaTestProxy struct {
	C.Proxy
	name string
}

func (p *quotaTestProxy) Name() string                      { return p.name }
func (p *quotaTestProxy) Adapter() C.ProxyAdapter           { return nil }
func (p *quotaTestProxy) AliveForTestUrl(string) bool       { return true }
func (p *quotaTestProxy) LastDelayForTestUrl(string) uint16 { return 1 }

type quotaTestProvider struct {
	P.ProxyProvider
	proxy     C.Proxy
	exhausted bool
}

func (p *quotaTestProvider) Proxies() []C.Proxy                   { return []C.Proxy{p.proxy} }
func (p *quotaTestProvider) Version() uint32                      { return 1 }
func (p *quotaTestProvider) VehicleType() P.VehicleType           { return P.HTTP }
func (p *quotaTestProvider) HealthCheckURL() string               { return "" }
func (p *quotaTestProvider) SubscriptionExhausted(time.Time) bool { return p.exhausted }

func TestGroupExcludeExhausted(t *testing.T) {
	for _, test := range []struct {
		kind    string
		setting map[string]any
		enabled bool
	}{
		{"url-test", map[string]any{"exclude-exhausted": true}, true},
		{"fallback", map[string]any{"exclude-exhausted": true}, true},
		{"select", map[string]any{"exclude-exhausted": true}, false},
		{"url-test", map[string]any{}, false},
		{"fallback", map[string]any{"exclude-exhausted": false}, false},
	} {
		t.Run(test.kind, func(t *testing.T) {
			node := &quotaTestProxy{name: "node"}
			empty := &quotaTestProxy{name: "empty"}
			provider := &quotaTestProvider{proxy: node}
			config := test.setting
			config["name"] = "group"
			config["type"] = test.kind
			config["use"] = []string{"subscription"}
			config["empty-fallback"] = empty.name
			group, err := ParseProxyGroup(config, map[string]C.Proxy{empty.name: empty},
				map[string]P.ProxyProvider{"subscription": provider}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			check := func(want C.Proxy) {
				t.Helper()
				if got := group.Proxies(); len(got) != 1 || got[0] != want {
					t.Fatalf("group candidates = %v, want [%s]", got, want.Name())
				}
				if got := group.Unwrap(nil, false); got != want {
					t.Fatalf("selected %v, want %s", got, want.Name())
				}
			}
			check(node)
			provider.exhausted = true
			if test.enabled {
				check(empty)
			} else {
				check(node)
			}
			provider.exhausted = false
			check(node)
		})
	}
}
