package outbound

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"reflect"
	"testing"
	"time"

	"github.com/metacubex/mihomo/component/proxydialer"
	C "github.com/metacubex/mihomo/constant"

	M "github.com/metacubex/sing/common/metadata"
)

type anyTLSOfflineDialer struct {
	proxydialer.SingDialer
	dial func(context.Context, string, M.Socksaddr) (net.Conn, error)
}

func (dialer anyTLSOfflineDialer) DialContext(ctx context.Context, network string, destination M.Socksaddr) (net.Conn, error) {
	return dialer.dial(ctx, network, destination)
}

func TestAnyTLSSystemDNSDialer(t *testing.T) {
	dialError := errors.New("dial failed")
	for _, test := range []struct {
		name    string
		succeed bool
		cancel  bool
		want    []string
		wantErr error
	}{
		{name: "tries unique public IPv4 in order", succeed: true, want: []string{"1.1.1.1", "8.8.8.8"}},
		{name: "caps attempts", want: []string{"1.1.1.1", "8.8.8.8", "9.9.9.9"}, wantErr: dialError},
		{name: "stops on cancellation", cancel: true, want: []string{"1.1.1.1"}, wantErr: context.Canceled},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			client, server := net.Pipe()
			defer client.Close()
			defer server.Close()
			var attempts []string
			dialer := anyTLSSystemDNSDialer{
				lookupIP: func(lookupCtx context.Context, network, hostname string) ([]netip.Addr, error) {
					if lookupCtx != ctx || network != "ip4" || hostname != "proxy.example" {
						t.Fatalf("unexpected lookup: %s %s", network, hostname)
					}
					return []netip.Addr{
						netip.MustParseAddr("10.0.0.1"),
						netip.MustParseAddr("100.64.0.1"),
						netip.MustParseAddr("127.0.0.1"),
						netip.MustParseAddr("192.0.2.1"),
						netip.MustParseAddr("198.18.0.1"),
						netip.MustParseAddr("2001:db8::1"),
						netip.MustParseAddr("::ffff:1.1.1.1"),
						netip.MustParseAddr("1.1.1.1"),
						netip.MustParseAddr("8.8.8.8"),
						netip.MustParseAddr("9.9.9.9"),
						netip.MustParseAddr("208.67.222.222"),
					}, nil
				},
				SingDialer: anyTLSOfflineDialer{dial: func(dialCtx context.Context, network string, destination M.Socksaddr) (net.Conn, error) {
					if dialCtx != ctx || network != "tcp" || destination.Port != 443 || destination.Fqdn != "" {
						t.Fatalf("unexpected dial: %s %v", network, destination)
					}
					attempts = append(attempts, destination.Addr.String())
					if test.cancel {
						cancel()
					}
					if test.succeed && len(attempts) == 2 {
						return client, nil
					}
					return nil, dialError
				}},
			}
			conn, err := dialer.DialContext(ctx, "tcp", M.ParseSocksaddrHostPort("proxy.example", 443))
			if !errors.Is(err, test.wantErr) || (conn == client) != test.succeed {
				t.Fatalf("unexpected dial result: conn=%v err=%v", conn, err)
			}
			if !reflect.DeepEqual(attempts, test.want) {
				t.Fatalf("attempts = %v, want %v", attempts, test.want)
			}
		})
	}
}

func TestAnyTLSSystemDNSOnlyRejectsIncompatibleOptions(t *testing.T) {
	for _, option := range []AnyTLSOption{
		{Server: "proxy.example", SystemDNSOnly: true, SkipCertVerify: true},
		{Server: "proxy.example", SystemDNSOnly: true, BasicOption: BasicOption{IPVersion: C.IPv6Only}},
		{Server: "192.0.2.1", SystemDNSOnly: true},
	} {
		proxy, err := NewAnyTLS(option)
		if err == nil {
			proxy.Close()
			t.Fatal("expected incompatible option to be rejected")
		}
	}
}
