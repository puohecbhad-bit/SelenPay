package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"
)

const orderSchema = `
CREATE TABLE IF NOT EXISTS callback_logs(
 trade TEXT NOT NULL, attempt INTEGER NOT NULL, created BIGINT NOT NULL,
 status INTEGER NOT NULL, elapsed_ms BIGINT NOT NULL, success INTEGER NOT NULL,
 reason TEXT NOT NULL, PRIMARY KEY(trade,attempt)
);
CREATE INDEX IF NOT EXISTS callback_created ON callback_logs(created,trade,attempt);`

const tenantOrders = " JOIN cloud_resources c ON c.kind='merchants' AND c.id=orders.pid WHERE c.uid=$1"

func (g *Gateway) orderList(uid, q string, limit, offset int) ([]result, error) {
	rows, err := g.orders(tenantOrders+" AND ($2='' OR trade=$2 OR merchant_ref=$2) ORDER BY created DESC,trade DESC LIMIT $3 OFFSET $4", uid, q, limit, offset)
	if err != nil {
		return nil, err
	}
	list := []result{}
	for _, o := range rows {
		list = append(list, result{"pid": o.PID, "trade_no": o.Trade, "out_trade_no": o.Out, "shop": o.Shop, "name": o.Name, "type": o.Type, "money": o.Money, "fee": o.Fee, "pay_amount": o.Pay, "state": o.State, "notify": o.Notify, "created": o.Created})
	}
	return list, nil
}

func (g *Gateway) callbackList(uid, q string, limit, offset int) ([]result, error) {
	rows, err := g.db.Query(`SELECT l.trade,l.created,l.status,l.elapsed_ms,l.success,l.attempt,l.reason
 FROM callback_logs l JOIN orders ON orders.trade=l.trade`+tenantOrders+`
 AND l.created >= CAST($2 AS BIGINT) - 86400 * COALESCE((SELECT CASE plan WHEN 'free' THEN 3 WHEN 'starter' THEN 7 WHEN 'business' THEN 90 ELSE 30 END FROM cloud_users WHERE id=$1),3) AND ($3='' OR l.trade=$3)
 ORDER BY l.created DESC,l.trade DESC,l.attempt DESC LIMIT $4 OFFSET $5`, uid, time.Now().Unix(), q, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []result{}
	for rows.Next() {
		var trade, reason string
		var created, elapsed int64
		var status, success, attempt int
		if err := rows.Scan(&trade, &created, &status, &elapsed, &success, &attempt, &reason); err != nil {
			return nil, err
		}
		list = append(list, result{"trade_no": trade, "created": created, "status": status, "elapsed_ms": elapsed, "success": success == 1, "attempt": attempt, "reason": reason})
	}
	return list, rows.Err()
}

func (g *Gateway) cloudStats(uid string) (result, error) {
	rows, err := g.db.Query("SELECT data FROM orders"+tenantOrders+" AND created >= $2", uid, dayStart(time.Now().Unix()))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var count, paid, retry int
	var total int64
	for rows.Next() {
		var data []byte
		var o Summary
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &o); err != nil {
			return nil, err
		}
		count++
		if o.State == "paid" {
			paid++
			total += fen(o.Pay)
		}
		if o.Notify == "retry" {
			retry++
		}
	}
	return result{"count": count, "paid": paid, "total": amount(total), "retry": retry}, rows.Err()
}

func (g *Gateway) orderState(u cloudAccount) (result, error) {
	ms, shops, err := g.tenantConfigs(u.ID)
	if err != nil {
		return nil, err
	}
	apps := []result{}
	for _, m := range ms {
		apps = append(apps, result{"pid": m.PID, "name": m.Name, "enabled": m.Enabled, "domains": append([]string{}, m.Domains...), "methods": append([]string{}, m.Methods...), "shops": append([]string{}, m.Shops...), "notify_url": m.NotifyURL, "return_url": m.ReturnURL, "fixed": m.Fixed})
	}
	if shops == nil {
		shops = []Shop{}
	}
	type shopView struct {
		Shop
		HasToken bool `json:"has_token"`
	}
	views := make([]shopView, 0, len(shops))
	for _, s := range shops {
		has := s.Token != ""
		s.Token = ""
		views = append(views, shopView{s, has})
	}
	now := g.currentTime()
	used, err := g.usageAt(u.ID, now)
	if err != nil {
		return nil, err
	}
	checkinSummary, err := g.loadCheckinSummary(u.ID, now)
	if err != nil {
		return nil, err
	}
	orders, err := g.orderList(u.ID, "", 100, 0)
	if err != nil {
		return nil, err
	}
	logs, err := g.callbackList(u.ID, "", 100, 0)
	if err != nil {
		return nil, err
	}
	stats, err := g.cloudStats(u.ID)
	if err != nil {
		return nil, err
	}
	l := u.limits()
	return result{"fee_defaults": feeDefaults, "email": u.Email, "plan": u.Plan, "expires": u.Expires, "used": used, "quota": l.Quota + checkinSummary.bonus, "base_quota": l.Quota, "bonus_quota": checkinSummary.bonus, "checkin": checkinSummary.checkin, "max_apps": l.Apps, "max_shops": l.Shops, "apps": apps, "shops": views, "orders": orders, "logs": logs, "stats": stats}, nil
}

func (g *Gateway) cloudOrders(w http.ResponseWriter, r *http.Request, u cloudAccount) {
	var err error
	data := result{}
	switch r.URL.Path {
	case "/cloud/state":
		data, err = g.orderState(u)
	case "/cloud/orders", "/cloud/logs":
		query := r.URL.Query()
		page := 1
		if query.Has("page") {
			page, err = strconv.Atoi(query.Get("page"))
			if err != nil || page < 1 || page > int(^uint(0)>>1)/50 {
				respond(w, 400, result{"msg": "页码无效"})
				return
			}
		}
		if r.URL.Path == "/cloud/orders" {
			data["orders"], err = g.orderList(u.ID, query.Get("q"), 50, (page-1)*50)
		} else {
			data["logs"], err = g.callbackList(u.ID, query.Get("q"), 50, (page-1)*50)
		}
	case "/cloud/check", "/cloud/resend":
		var in struct {
			Trade string `json:"trade_no"`
		}
		d := json.NewDecoder(r.Body)
		if d.Decode(&in) != nil || in.Trade == "" || d.Decode(new(any)) != io.EOF {
			respond(w, 400, result{"msg": "订单号无效"})
			return
		}
		var o Order
		o, err = g.order("pid IN (SELECT id FROM cloud_resources WHERE kind='merchants' AND uid=$1) AND trade=$2", u.ID, in.Trade)
		if errors.Is(err, sql.ErrNoRows) {
			respond(w, 404, result{"msg": "订单不存在"})
			return
		}
		if err != nil {
			break
		}
		resend := r.URL.Path == "/cloud/resend"
		if resend && o.State != "paid" || !resend && (o.State == "paid" || o.State == "creating" || o.Upstream == "" || o.Confirmed == "") {
			respond(w, 400, result{"msg": "当前订单状态不支持此操作"})
			return
		}
		g.audit(u.ID, r.URL.Path, o.Trade)
		if e := g.process(r.Context(), o); e != nil {
			if errors.Is(e, errSending) {
				respond(w, 409, result{"msg": "通知处理中"})
				return
			}
			respond(w, 502, result{"msg": "查单或通知未成功，请刷新核对"})
			return
		}
		data["msg"] = "查单完成"
		if resend {
			data["msg"] = "通知成功"
		}
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		respond(w, 500, result{"msg": "读取数据失败"})
		return
	}
	respond(w, 200, data)
}
