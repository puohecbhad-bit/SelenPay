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
