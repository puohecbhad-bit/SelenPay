package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	sz "selenpay/internal/shuzifaclient"
)

var goodsID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// Extract an ID only. Never request the submitted URL, follow it, or send
// the user's token to a host derived from it.
func shopGoodsID(base, input string) string {
	if !supportedShopBase(base) {
		return ""
	}
	raw := strings.TrimSpace(input)
	if goodsID.MatchString(raw) {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawPath != "" {
		return ""
	}
	host := strings.ToLower(u.Host)
	if (base == catFKBase && host != "catfk.com" && host != "www.catfk.com") ||
		(base == cloudShopBase && host != "www.shuzifa.com" && host != "shuzifa.com") {
		return ""
	}
	id, ok := strings.CutPrefix(strings.TrimSuffix(u.Path, "/"), "/item/")
	if !ok || !goodsID.MatchString(id) {
		return ""
	}
	return id
}

type previewAPI interface {
	GetUserChannels(context.Context) ([]sz.Channel, error)
	GetGoodsInfo(context.Context, string) (sz.GoodsInfo, error)
	GetGoodsPrice(context.Context, string, int, string) (sz.Price, error)
}

// Read-only by construction. A sample fee is not a rate, especially when
// the upstream applies rounding or a minimum fee.
func previewShop(ctx context.Context, client previewAPI, s Shop) (result, error) {
	channels, err := lookupChannels(ctx, client, s)
	if err != nil || len(channels) == 0 {
		return nil, errors.New("未读取到支付渠道，请核对所选平台和店铺 Token")
	}
	info, err := client.GetGoodsInfo(ctx, s.Goods)
	if err != nil || (info.GoodsKey != "" && info.GoodsKey != s.Goods) {
		return nil, errors.New("未找到对应商品，请检查商品链接或 ID")
	}
	limits := info.Extend.PurchaseLimits()
	qty := limits.MinQuantity
	if limits.OutOfStock || qty < 1 || qty > 2147483647 || (limits.MaxQuantity > 0 && qty > limits.MaxQuantity) {
		return nil, errors.New("库存不足或起购数量无效，请在商家中心确认")
	}
	var stock any
	if limits.MaxQuantity > 0 {
		stock = limits.MaxQuantity
	}
	meta := metadata{channels: channels}
	quotes := []result{}
	blocked := false
	for _, option := range shopChannels {
		s.Channel = option.id
		if meta.code(s) == "" {
			continue
		}
		price, e := client.GetGoodsPrice(ctx, s.Goods, qty, s.Channel)
		if e != nil {
			continue
		}
		principal := upstreamFen(price.OriginalAmount.Decimal())
		total := upstreamFen(price.TotalAmount.Decimal())
		if principal <= 0 || total < principal || principal%int64(qty) != 0 {
			continue
		}
		if !s.allows(principal) {
			blocked = true
			continue
		}
		quotes = append(quotes, result{"id": s.Channel, "name": option.name, "quantity": qty, "principal": amount(principal), "unit": amount(principal / int64(qty)), "total": amount(total), "fee": amount(total - principal)})
	}
	if len(quotes) == 0 {
		if blocked {
			return nil, errCatFKLimit
		}
		return nil, errors.New("未获得包含原价的有效渠道报价，请在商家中心确认价格、库存和渠道，或手动配置")
	}
	return result{"channel_source": map[bool]string{true: "known", false: "shop"}[strings.TrimSpace(s.Token) == ""], "goods": s.Goods, "name": info.Name, "minimum_quantity": qty, "stock": stock, "channels": quotes}, nil
}

func (g *Gateway) inspectShop(w http.ResponseWriter, r *http.Request, u cloudAccount) {
	if !u.active() {
		respond(w, 403, result{"msg": "套餐不可用"})
		return
	}
	var s Shop
	if json.NewDecoder(r.Body).Decode(&s) != nil || len(s.Token) > 4096 || !supportedShopBase(s.Base) || !s.normalizePrincipalLimit() {
		respond(w, 400, result{"msg": "请选择支持的平台并检查输入长度"})
		return
	}
	s.Goods = shopGoodsID(s.Base, s.Goods)
	if s.Goods == "" {
		respond(w, 400, result{"msg": "请填写所选平台的商品 ID 或 https 商品链接（/item/…）"})
		return
	}
	if !g.authAllow("inspect/"+u.ID, 12, time.Now().Unix()) {
		respond(w, 429, result{"msg": "检测过于频繁，请稍后再试"})
		return
	}
	// Unsaved credentials must not be persisted or put into the gateway's adapter cache.
	client, err := sz.NewClient(sz.Config{BaseURL: s.Base, Token: s.Token, ProxyURL: os.Getenv("SHUZIFA_PROXY_URL")})
	if err != nil {
		respond(w, 503, result{"msg": "暂时无法连接店铺"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
	defer cancel()
	data, err := previewShop(ctx, client, s)
	if err != nil {
		respond(w, 502, result{"msg": err.Error()})
		return
	}
	respond(w, 200, data)
}
