package provider

import (
	"testing"
	"time"
)

func TestSubscriptionExhausted(t *testing.T) {
	now := time.Unix(100, 0)
	for _, test := range []struct {
		name     string
		userinfo string
		want     bool
	}{
		{"missing", "", false},
		{"partial", "upload=10; total=10", false},
		{"invalid", "upload=bad; download=10; total=10", false},
		{"unlimited", "upload=2; download=3; total=0; expire=0", false},
		{"negative", "upload=-1; download=10; total=10; expire=-1", false},
		{"available", "upload=2; download=7; total=10; expire=101", false},
		{"traffic used", "Upload = 2; Download = 8; Total = 10", true},
		{"overflow", "upload=9223372036854775806; download=2; total=9223372036854775807", true},
		{"expired", "expire=100", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			provider := &proxySetProvider{quota: parseSubscriptionQuota(test.userinfo)}
			if got := provider.SubscriptionExhausted(now); got != test.want {
				t.Fatalf("exhausted = %v, want %v", got, test.want)
			}
		})
	}
}

func TestSubscriptionQuotaRefresh(t *testing.T) {
	provider := &proxySetProvider{}
	provider.setSubscriptionInfo("expire=100", false)
	if provider.SubscriptionExhausted(time.Unix(99, 0)) || !provider.SubscriptionExhausted(time.Unix(100, 0)) {
		t.Fatal("expiry must take effect without a provider refresh")
	}
	provider.setSubscriptionInfo("expire=200", false)
	if provider.SubscriptionExhausted(time.Unix(100, 0)) {
		t.Fatal("renewal must restore eligibility")
	}
	provider.setSubscriptionInfo("", false)
	if provider.SubscriptionExhausted(time.Unix(200, 0)) {
		t.Fatal("missing subscription information must restore eligibility")
	}
}
