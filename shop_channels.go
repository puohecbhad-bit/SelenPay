package main

import (
	"context"
	"encoding/json"
	"strings"

	sz "selenpay/internal/shuzifaclient"
)

// Known IDs describe the protocol. Only a store-specific lookup can report
// the merchant's enabled channels. A quote alone is not proof of activation.
var shopChannels = [...]struct{ id, code, name string }{
	{"1", "AlipayPc", "支付宝 PC"},
	{"4", "WeixinNative", "微信 Native"},
	{"5", "WeixinJspay", "微信 JSPay"},
}

func (s Shop) channelIDs() []string {
	if s.Channels == nil {
		return []string{s.Channel}
	}
	return s.Channels
}

// A missing list is a legacy single-channel submission. An explicit empty
// list is invalid even if the client also sent a compatibility channel.
func (s *Shop) normalizeChannels() bool {
	selected := make(map[string]bool)
	for _, id := range s.channelIDs() {
		selected[id] = true
	}
	ids := make([]string, 0, len(shopChannels))
	fees := make(map[string]platformFee, len(shopChannels))
	for _, ch := range shopChannels {
		if selected[ch.id] {
			ids = append(ids, ch.id)
			fees[ch.id] = s.channelFee(ch.id)
		}
	}
	if len(ids) == 0 || len(ids) != len(selected) {
		return false
	}
	s.Channels, s.Fees = ids, fees
	*s = s.forChannel(ids[0])
	return true
}

// Only the active channel and its fee change. The shop ID and the original
// configuration snapshot stay shared by every route.
func (s Shop) forChannel(id string) Shop {
	fee := s.Fees[id]
	s.Channel, s.Rate, s.Minimum = id, fee.Rate, fee.Minimum
	return s
}

func lookupChannels(ctx context.Context, client previewAPI, s Shop) ([]sz.Channel, error) {
	if strings.TrimSpace(s.Token) != "" {
		return client.GetUserChannels(ctx)
	}
	channels := make([]sz.Channel, 0, len(shopChannels))
	for _, ch := range shopChannels {
		channels = append(channels, sz.Channel{ID: json.Number(ch.id), Code: ch.code, Name: ch.name})
	}
	return channels, nil
}
