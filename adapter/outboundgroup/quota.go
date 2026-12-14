package outboundgroup

import "time"

type subscriptionQuotaProvider interface {
	SubscriptionExhausted(now time.Time) bool
}

func (gb *GroupBase) exhaustedProviders(now time.Time) []bool {
	excluded := make([]bool, len(gb.providers))
	for index, pd := range gb.providers {
		if provider, ok := pd.(subscriptionQuotaProvider); ok {
			excluded[index] = provider.SubscriptionExhausted(now)
		}
	}
	return excluded
}
