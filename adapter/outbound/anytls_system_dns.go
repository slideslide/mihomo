package outbound

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"

	"github.com/metacubex/mihomo/component/proxydialer"

	M "github.com/metacubex/sing/common/metadata"
)

const anyTLSSystemDNSMaxAttempts = 3

var anyTLSNonPublicIPv4 = [...]netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.PrefixFrom(netip.AddrFrom4([4]byte{192, 88, 99, 0}), 24),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

type anyTLSSystemDNSDialer struct {
	proxydialer.SingDialer
	lookupIP func(context.Context, string, string) ([]netip.Addr, error)
}

func (dialer anyTLSSystemDNSDialer) DialContext(ctx context.Context, network string, destination M.Socksaddr) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	addresses, err := dialer.lookupIP(ctx, "ip4", destination.Fqdn)
	if err != nil {
		return nil, fmt.Errorf("AnyTLS system DNS: %w", err)
	}
	tried := make(map[netip.Addr]struct{}, anyTLSSystemDNSMaxAttempts)
	var dialErrors []error
	for _, address := range addresses {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		address = address.Unmap()
		if !isAnyTLSPublicIPv4(address) {
			continue
		}
		if _, exists := tried[address]; exists {
			continue
		}
		tried[address] = struct{}{}
		conn, err := dialer.SingDialer.DialContext(ctx, network, M.Socksaddr{Addr: address, Port: destination.Port})
		if err == nil {
			return conn, nil
		}
		dialErrors = append(dialErrors, err)
		if len(tried) == anyTLSSystemDNSMaxAttempts {
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(dialErrors) == 0 {
		return nil, errors.New("AnyTLS system DNS returned no public IPv4 addresses")
	}
	return nil, fmt.Errorf("AnyTLS system DNS dial: %w", errors.Join(dialErrors...))
}

func isAnyTLSPublicIPv4(address netip.Addr) bool {
	if !address.Is4() || !address.IsGlobalUnicast() || address.IsPrivate() {
		return false
	}
	for _, prefix := range anyTLSNonPublicIPv4 {
		if prefix.Contains(address) {
			return false
		}
	}
	return true
}
