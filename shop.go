// SPDX-License-Identifier: LicenseRef-SelenPay-Community-1.0
// Adapted from TokenRouter's Shuzifa provider and payment.ShuzifaShopPrincipalAllowed.
package main

import (
	"context"
	"database/sql"
	"errors"

	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shopspring/decimal"
	sz "selenpay/internal/shuzifaclient"
)

var moneyPattern = regexp.MustCompile(`^[0-9]{1,9}(\.[0-9]{1,2})?$`)

// All local arithmetic uses integer fen. Rate is in hundredths of a percent.
func fen(s string) int64 {
	if !moneyPattern.MatchString(s) {
		return -1
	}
	d, _ := decimal.NewFromString(s)
	return d.Shift(2).IntPart()
}
func amount(n int64) string { return decimal.New(n, -2).StringFixed(2) }
func upstreamFen(d decimal.Decimal) int64 {
	if !d.IsPositive() || !d.Equal(d.Round(2)) || d.GreaterThan(decimal.NewFromInt(999999999)) {
		return -1
	}
	return d.Shift(2).IntPart()
}
func (s Shop) ceiling(n int64) int64 {
	return n + max((n*fen(s.Rate)+9999)/10000, fen(s.Minimum))
}
func (s Shop) method() string {
	switch s.Channel {
	case "1":
		return "alipay"
	case "4", "5":
		return "wxpay"
	}
	return ""
}
func (s Shop) isCatFK() bool {
	u, err := url.Parse(s.Base)
	if err != nil {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	return host == "catfk.com" || strings.HasSuffix(host, ".catfk.com")
}

// CatFK supplies the applicable limit, not a universal deposit multiplier.
// An empty field defers enforcement to the platform. Other platforms ignore it.
func (s *Shop) normalizePrincipalLimit() bool {
	if !s.isCatFK() {
		s.PrincipalLimit = ""
		return true
	}
	s.PrincipalLimit = strings.TrimSpace(s.PrincipalLimit)
	if s.PrincipalLimit == "" {
		return true
	}
	limit := fen(s.PrincipalLimit)
	if limit < 0 {
		return false
	}
	if limit == 0 {
		s.PrincipalLimit = ""
	} else {
		s.PrincipalLimit = amount(limit)
	}
	return true
}
func (s Shop) allows(n int64) bool {
	if !s.isCatFK() || s.PrincipalLimit == "" {
		return true
	}
	limit := fen(s.PrincipalLimit)
	return limit == 0 || (limit > 0 && n > 0 && n <= limit)
}

type metadata struct {
	channels []sz.Channel
	goods    sz.GoodsInfo
	unit     int64
}
type adapter struct {
	client  *sz.Client
	mu      sync.Mutex
	info    metadata
	refresh time.Time
}

func (g *Gateway) adapter(s Shop) (*adapter, error) {
	key := struct{ base, token, goods, channel string }{s.Base, s.Token, s.Goods, s.Channel}
	if a, ok := g.adapters.Load(key); ok {
		return a.(*adapter), nil
	}
	c, err := sz.NewClient(sz.Config{BaseURL: s.Base, Token: s.Token, ProxyURL: os.Getenv("SHUZIFA_PROXY_URL")})
	if err != nil {
		return nil, err
	}
	a, _ := g.adapters.LoadOrStore(key, &adapter{client: c})
	return a.(*adapter), nil
}

func (a *adapter) fetch(ctx context.Context, s Shop) (metadata, error) {
	var m metadata
	channels, err := lookupChannels(ctx, a.client, s)
	if err != nil {
		return m, err
	}
	goods, err := a.client.GetGoodsInfo(ctx, s.Goods)
	if err != nil {
		return m, err
	}
	price, err := a.client.GetGoodsPrice(ctx, s.Goods, 1, s.Channel)
	if err != nil {
		return m, err
	}
	unit := price.OriginalAmount.Decimal()
	if unit.IsZero() {
		unit = price.TotalAmount.Decimal()
	}
	if upstreamFen(unit) <= 0 || (goods.GoodsKey != "" && goods.GoodsKey != s.Goods) {
		return m, errors.New("invalid product")
	}
	return metadata{channels, goods, upstreamFen(unit)}, nil
}
func (a *adapter) metadata(ctx context.Context, s Shop, force bool) (metadata, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if force || time.Now().After(a.refresh) {
		m, err := a.fetch(ctx, s)
		if err != nil {
			if force || a.info.unit == 0 {
				return metadata{}, err
			}
		} else {
			a.info = m
		}
		a.refresh = time.Now().Add(time.Minute)
	}
	return a.info, nil
}

func (m metadata) code(s Shop) string {
	var expected string
	for _, option := range shopChannels {
		if option.id == s.Channel {
			expected = option.code
			break
		}
	}
	if expected == "" {
		return ""
	}
	for _, c := range m.channels {
		if c.ID.String() == s.Channel && c.Code == expected && (!c.Status.Set || c.Status.Value == 1) {
			return expected
		}
	}
	return ""
}

func (a *adapter) quote(ctx context.Context, s Shop, n int64) (int, string, int64, error) {
	m, err := a.metadata(ctx, s, false)
	if err != nil {
		return 0, "", 0, err
	}
	code := m.code(s)
	count := n / m.unit
	limits := m.goods.Extend.PurchaseLimits()
	if code == "" || n%m.unit != 0 || count > 2147483647 || limits.OutOfStock || int(count) < limits.MinQuantity || (limits.MaxQuantity > 0 && int(count) > limits.MaxQuantity) {
		return 0, "", 0, errors.New("channel, quantity or stock rejected")
	}
	price, err := a.client.GetGoodsPrice(ctx, s.Goods, int(count), s.Channel)
	if err != nil {
		return 0, "", 0, err
	}
	base := price.OriginalAmount.Decimal()
	total := upstreamFen(price.TotalAmount.Decimal())
	if (!base.IsZero() && upstreamFen(base) != n) || (total != n && total != s.ceiling(n)) {
		return 0, "", 0, errors.New("quote mismatch")
	}
	return int(count), code, total, nil
}

var errCatFKLimit = errors.New("订单本金超过所选 CatFK 店铺配置的保证金额度，请降低金额或选择其他渠道")

var errUnknown = errors.New("建单结果待核实，请勿重复付款")
var errOrderConflict = errors.New("订单号已被其他请求使用")
var errOrderFinished = errors.New("订单已结束，请查询订单状态")

func (g *Gateway) existing(o Order) (Order, error) {
	old, err := g.order("pid=$1 AND merchant_ref=$2", o.PID, o.Out)
	if err != nil {
		return old, err
	}
	if old.Money != o.Money || old.Type != o.Type || old.Name != o.Name || old.NotifyURL != o.NotifyURL || old.ReturnURL != o.ReturnURL || old.Param != o.Param {
		return old, errOrderConflict
	}
	if old.State == "unknown" || old.State == "creating" {
		return old, errUnknown
	}
	if old.State != "pending" || old.Created+900 <= time.Now().Unix() {
		return old, errOrderFinished
	}
	return old, nil
}

func (g *Gateway) create(ctx context.Context, o Order) (Order, error) {
	if old, err := g.existing(o); !errors.Is(err, sql.ErrNoRows) {
		return old, err
	}
	shops, err := g.routingShops(o)
	if err != nil {
		return o, err
	}
	sort.SliceStable(shops, func(i, j int) bool { return shops[i].Priority < shops[j].Priority })
	n := fen(o.Money)
	var overLimit, eligible bool
	for _, s := range shops {
		if ctx.Err() != nil {
			return o, ctx.Err()
		}
		if !s.Enabled || s.method() != o.Type {
			continue
		}
		if !s.allows(n) {
			overLimit = true
			continue
		}
		eligible = true
		// Validate the live bulk quote before reserving capacity.
		if limit := fen(s.Single); limit > 0 && n > limit {
			continue
		}
		runtimeShop := s
		runtimeShop.Token, err = g.openSecret(s.Token)
		if err != nil {
			continue
		}
		a, err := g.adapter(runtimeShop)
		if err != nil {
			continue
		}
		count, code, quoted, err := a.quote(ctx, s, n)
		if err != nil {
			continue
		}
		if err := g.reserve(&o, s, quoted); err != nil {
			if old, e := g.existing(o); !errors.Is(e, sql.ErrNoRows) {
				return old, e
			}
			continue
		}
		submitted, e := g.submitQuote(ctx, o, s, a, count, code, quoted)
		if errors.Is(e, errDisabledChannel) {
			continue
		}
		return submitted, e
	}
	if overLimit && !eligible {
		return o, errCatFKLimit
	}
	return o, errors.New("无可用渠道，请检查商品单价、库存、限额和店铺配置")
}

var errDisabledChannel = errors.New("disabled payment channel")

func (g *Gateway) submitQuote(ctx context.Context, o Order, s Shop, a *adapter, count int, code string, quoted int64) (Order, error) {
	n := fen(o.Money)
	ceiling := s.ceiling(n)
	// From this point, finish persistence even if the merchant disconnects.
	order, err := a.client.CreateOrder(context.WithoutCancel(ctx), sz.OrderRequest{GoodsKey: s.Goods, Quantity: count, ChannelId: s.Channel, Contact: o.Trade + "@example.com"})
	var denied *sz.Error
	if errors.As(err, &denied) && denied.OrderChannelDisabled() {
		res, e := g.db.Exec("DELETE FROM orders WHERE trade=$1 AND revision=0", o.Trade)
		if e != nil {
			return o, errUnknown
		}
		if rows, _ := res.RowsAffected(); rows != 1 {
			return o, errUnknown
		}
		return o, errDisabledChannel
	}
	o.Upstream = order.TradeNo
	total := upstreamFen(order.TotalAmount.Decimal())
	target, parseErr := url.Parse(order.PayUrl)
	base, _ := url.Parse(s.Base)
	o.State = "unknown"
	o.Due = 0
	if err == nil && strings.TrimSpace(o.Upstream) != "" && ((o.PID == subscriptionPID && total == quoted) || (o.PID != subscriptionPID && (total == n || total == ceiling))) {
		o.Pay = amount(total)
		o.Confirmed = o.Pay
		o.Fee = amount(total - n)
		o.Due = time.Now().Unix() + 3
		if parseErr == nil && target.User == nil && target.Scheme == "https" && strings.EqualFold(target.Host, base.Host) {
			o.State = "pending"
			o.Checkout = order.PayUrl
		}
	}
	if err := g.freeze(&o, s, quoted); err != nil {
		return o, errUnknown
	}
	if o.State != "pending" {
		return o, errUnknown
	}
	qrCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if content, _, err := a.client.CheckoutQR(qrCtx, o.Checkout, code); err == nil && content != "" {
		o.QR = content
		// A worker may have advanced the revision while extracting the QR.
		if err := g.save(&o); err != nil {
			return g.existing(o)
		}
	}
	return o, nil
}
