package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"time"
)

// Internal orders never pass through merchant routing, tenant callbacks or quotas.
const subscriptionPID = "cloud-subscription"
const subscriptionSchema = `
CREATE TABLE IF NOT EXISTS subscriptions(
 trade TEXT PRIMARY KEY REFERENCES orders(trade) ON DELETE CASCADE,
 uid TEXT NOT NULL REFERENCES cloud_users(id), plan TEXT NOT NULL,
 principal BIGINT NOT NULL, total BIGINT NOT NULL, created BIGINT NOT NULL,
 granted BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS subscriptions_account ON subscriptions(uid,created);
`

var prices = map[string]int64{"starter": 10, "pro": 30, "business": 99}

const subscriptionDays = 30

func subscriptionShop(method string) (Shop, bool) {
	var s Shop
	switch method {
	case "alipay":
		s = Shop{ID: "cloud-alipay", Base: catFKBase, Goods: os.Getenv("SELENPAY_ALIPAY_GOODS"), Channel: "1"}
	case "wxpay":
		s = Shop{ID: "cloud-wxpay", Base: cloudShopBase, Goods: os.Getenv("SELENPAY_WXPAY_GOODS"), Channel: "4"}
	default:
		return Shop{}, false
	}
	s.usePlatformFee(nil)
	return s, goodsID.MatchString(s.Goods)
}

func subscriptionView(o Order, plan string) result {
	state := o.State
	if state == "pending" && o.Created+900 <= time.Now().Unix() {
		state = "expired"
	}
	row := result{"trade_no": o.Trade, "plan": plan, "method": o.Type, "money": o.Money, "pay_amount": o.Pay, "fee": o.Fee, "state": state, "created": o.Created}
	if state == "pending" && o.Checkout != "" {
		row["checkout"] = "/cashier/" + o.Token
	}
	return row
}

func (g *Gateway) subscriptionList(w http.ResponseWriter, u cloudAccount) {
	rows, err := g.db.Query("SELECT o.data,s.plan FROM subscriptions s JOIN orders o ON o.trade=s.trade WHERE s.uid=$1 ORDER BY s.created DESC,s.trade DESC LIMIT 30", u.ID)
	if err != nil {
		billingError(w, err)
		return
	}
	defer rows.Close()
	list := []result{}
	for rows.Next() {
		var data []byte
		var plan string
		var o Order
		if rows.Scan(&data, &plan) != nil || json.Unmarshal(data, &o) != nil {
			billingError(w, errScope)
			return
		}
		list = append(list, subscriptionView(o, plan))
	}
	if err = rows.Err(); err != nil {
		billingError(w, err)
		return
	}
	_, ali := subscriptionShop("alipay")
	_, wx := subscriptionShop("wxpay")
	respond(w, 200, result{"enabled": ali && wx, "days": subscriptionDays, "prices": prices, "orders": list})
}

var errInProgress = errors.New("已有进行中的订阅订单，请先核对订单记录")

func (g *Gateway) reserveSubscription(uid, plan string, o Order, total int64) error {
	tx, e := g.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	res, e := tx.Exec("UPDATE cloud_users SET plan=plan WHERE id=$1 AND disabled=0", uid)
	if e != nil {
		return e
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errScope
	}
	var count int
	e = tx.QueryRow("SELECT COUNT(*) FROM subscriptions WHERE uid=$1 AND granted=0 AND created>$2", uid, o.Created-900).Scan(&count)
	if e != nil {
		return e
	}
	if count != 0 {
		return errInProgress
	}
	_, e = tx.Exec(`INSERT INTO orders(trade,pid,merchant_ref,token,created,shop,reserved,due,data,revision)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,0)`, o.Trade, subscriptionPID, o.Out, o.Token, o.Created, o.Shop, total, o.Due, encode(o))
	if e != nil {
		return e
	}
	_, e = tx.Exec("INSERT INTO subscriptions(trade,uid,plan,principal,total,created) VALUES($1,$2,$3,$4,$5,$6)", o.Trade, uid, plan, fen(o.Money), total, o.Created)
	if e != nil {
		return e
	}
	return tx.Commit()
}

// This runs inside the same transaction as the optimistic paid-state write.
// A retry cannot grant the same purchase twice.
func grantSubscription(tx *sql.Tx, o Order) error {
	var uid, plan string
	var principal, total, granted int64
	err := tx.QueryRow("SELECT uid,plan,principal,total,granted FROM subscriptions WHERE trade=$1", o.Trade).Scan(&uid, &plan, &principal, &total, &granted)
	if err != nil {
		return err
	}
	if !billingPlan(plan, subscriptionDays) || plan == "free" || principal <= 0 || principal != fen(o.Money) || total != fen(o.Pay) || total < principal || o.Confirmed != o.Pay || o.Upstream == "" || o.PaidAt <= 0 {
		return errScope
	}
	if granted != 0 {
		return nil
	}
	now := time.Now().Unix()
	r, err := tx.Exec("UPDATE subscriptions SET granted=$1 WHERE trade=$2 AND granted=0", now, o.Trade)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return errScope
	}
	r, err = tx.Exec(`UPDATE cloud_users SET expires=(CASE WHEN plan=$1 AND expires>$2 THEN expires ELSE CAST($2 AS BIGINT) END)+$3,plan=$1 WHERE id=$4`, plan, now, subscriptionDays*86400, uid)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return errScope
	}
	_, err = tx.Exec("INSERT INTO cloud_audit(uid,action,object,created) VALUES($1,'subscription.paid',$2,$3)", uid, o.Trade, now)
	return err
}

func (g *Gateway) subscribe(w http.ResponseWriter, r *http.Request, u cloudAccount) {
	var in struct{ Plan, Method string }
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || prices[in.Plan] == 0 {
		respond(w, 400, result{"msg": "请选择付费套餐和支付方式"})
		return
	}
	s, ok := subscriptionShop(in.Method)
	if !ok {
		respond(w, 503, result{"msg": "支付渠道暂不可用"})
		return
	}
	if !g.authAllow("subscribe/"+u.ID, 8, time.Now().Unix()) {
		respond(w, 429, result{"msg": "请稍后再试"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	a, err := g.adapter(s)
	if err != nil {
		billingError(w, err)
		return
	}
	n := prices[in.Plan] * 100
	count, code, total, err := a.subscriptionQuote(ctx, s, n)
	if err != nil {
		respond(w, 502, result{"msg": "收款商品或报价暂不可用，请稍后再试"})
		return
	}
	now := time.Now().Unix()
	trade := "SPC" + secret(12)
	o := Order{Summary: Summary{PID: subscriptionPID, Name: "SelenPay Cloud · " + in.Plan + " · 30 天", Trade: trade, Out: trade, Shop: s.ID, Type: in.Method, Money: amount(n), Pay: amount(total), Fee: amount(total - n), Created: now, State: "creating", Notify: "internal"}, Token: secret(24), Base: s.Base, Due: now + 120}
	if err = g.reserveSubscription(u.ID, in.Plan, o, total); err != nil {
		if errors.Is(err, errInProgress) {
			respond(w, 409, result{"msg": err.Error()})
			return
		}
		billingError(w, err)
		return
	}
	o, err = g.submitQuote(r.Context(), o, s, a, count, code, total)
	if err != nil {
		if errors.Is(err, errDisabledChannel) {
			respond(w, 502, result{"msg": "该支付渠道未开通，请换一种支付方式"})
			return
		}
		respond(w, 502, result{"msg": "订单状态待核实，请刷新订阅记录，勿重复付款"})
		return
	}
	respond(w, 200, subscriptionView(o, in.Plan))
}

// Both configured Selen products sell in whole CNY units. Use the exact
// bulk quote, permitting the upstream cent rounding only within the fee cap.
func (a *adapter) subscriptionQuote(ctx context.Context, s Shop, n int64) (int, string, int64, error) {
	m, e := a.metadata(ctx, s, false)
	if e != nil {
		return 0, "", 0, e
	}
	code := m.code(s)
	qty := int(n / 100)
	limits := m.goods.Extend.PurchaseLimits()
	if code == "" || m.unit != 100 || qty < 1 || n%100 != 0 || limits.OutOfStock || qty < limits.MinQuantity || (limits.MaxQuantity > 0 && qty > limits.MaxQuantity) {
		return 0, "", 0, errScope
	}
	p, e := a.client.GetGoodsPrice(ctx, s.Goods, qty, s.Channel)
	if e != nil {
		return 0, "", 0, e
	}
	total := upstreamFen(p.TotalAmount.Decimal())
	nearest := n + max((n*fen(s.Rate)+5000)/10000, fen(s.Minimum))
	if upstreamFen(p.OriginalAmount.Decimal()) != n || (total != n && total != nearest && total != s.ceiling(n)) {
		return 0, "", 0, errScope
	}
	return qty, code, total, nil
}
