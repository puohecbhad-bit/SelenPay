package main

import (
	"context"
	"strings"
)

type channelProbeResult struct {
	ID     string
	Code   string
	Goods  string
	Price  int64
	OK     bool
	Opened bool
	Error  string
}

type shopProbeResult struct {
	WithToken bool
	Channels  []channelProbeResult
}

// probeShop is shared by the tenant and administrator endpoints. Every
// configured route gets its own adapter and a forced metadata refresh. The
// refresh includes a quantity-one price request, then quote validates the
// channel, quantity and fee-inclusive amount for that route.
func (g *Gateway) probeShop(ctx context.Context, s Shop) shopProbeResult {
	configuredToken := strings.TrimSpace(s.Token) != ""
	token, tokenErr := g.openSecret(s.Token)
	withToken := configuredToken
	result := shopProbeResult{WithToken: withToken}
	for _, id := range s.channelIDs() {
		item := channelProbeResult{ID: id}
		if tokenErr != nil {
			item.Error = "令牌无法解密"
			result.Channels = append(result.Channels, item)
			continue
		}
		route := s.forChannel(id)
		route.Token = token
		a, err := g.adapter(route)
		if err == nil {
			var info metadata
			info, err = a.metadata(ctx, route, true)
			if err == nil {
				item.Code = info.code(route)
				item.Goods = info.goods.Name
				item.Price = info.unit
				if item.Code == "" {
					if withToken {
						item.Error = "渠道未开通"
					} else {
						item.Error = "渠道报价不可用"
					}
				} else {
					qty := info.goods.Extend.PurchaseLimits().MinQuantity
					if qty < 1 {
						qty = 1
					}
					if info.unit <= 0 || int64(qty) > (1<<62)/info.unit {
						item.Error = "渠道报价不可用"
					} else if _, _, _, err = a.quote(ctx, route, info.unit*int64(qty)); err != nil {
						item.Error = "渠道报价不可用"
					}
				}
			}
		}
		if err != nil && item.Error == "" {
			item.Error = "探测失败"
		}
		item.Opened = item.Code != ""
		item.OK = item.Error == ""
		result.Channels = append(result.Channels, item)
	}
	return result
}

func (p shopProbeResult) ok() bool {
	return len(p.Channels) > 0 && len(p.failedIDs()) == 0
}

func (p shopProbeResult) successfulIDs() []string {
	ids := make([]string, 0, len(p.Channels))
	for _, item := range p.Channels {
		if item.OK {
			ids = append(ids, item.ID)
		}
	}
	return ids
}

func (p shopProbeResult) failedIDs() []string {
	ids := make([]string, 0, len(p.Channels))
	for _, item := range p.Channels {
		if !item.OK {
			ids = append(ids, item.ID)
		}
	}
	return ids
}

func formatProbeIDs(ids []string) string {
	if len(ids) == 0 {
		return "无"
	}
	return strings.Join(ids, "、")
}

func (p shopProbeResult) message() string {
	message := "渠道探测通过"
	if !p.ok() {
		message = "店铺探测失败"
	}
	message += "，正常渠道：" + formatProbeIDs(p.successfulIDs())
	message += "，失败渠道：" + formatProbeIDs(p.failedIDs())
	if p.WithToken {
		message += "（已核对渠道开通状态和报价）"
	} else {
		message += "（免 Token，仅核对报价状态）"
	}
	return message
}

func (p shopProbeResult) response() result {
	channels := make([]string, 0, len(p.Channels))
	details := make([]result, 0, len(p.Channels))
	goods, price := "", "0.00"
	for _, item := range p.Channels {
		if item.OK {
			channels = append(channels, item.ID+" "+item.Code)
			if goods == "" {
				goods = item.Goods
				price = amount(item.Price)
			}
		}
		details = append(details, result{
			"id": item.ID, "code": item.Code, "goods": item.Goods,
			"price": amount(item.Price), "ok": item.OK, "opened": item.Opened,
			"error": item.Error,
		})
	}
	return result{"channels": channels, "goods": goods, "price": price, "channel_results": details}
}
