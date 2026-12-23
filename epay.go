package main

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type fields map[string]string
type result map[string]any

func secret(size int) string { b := make([]byte, size); rand.Read(b); return hex.EncodeToString(b) }
func equal(a, b string) bool { return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// V1 signs sorted, decoded non-empty fields with the merchant key appended.
func sign(p fields, key string) string {
	keys := []string{}
	for k, v := range p {
		if k != "sign" && k != "sign_type" && v != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+p[k])
	}
	sum := md5.Sum([]byte(strings.Join(parts, "&") + key))
	return hex.EncodeToString(sum[:])
}

var orderID = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,128}$`)

func params(r *http.Request) (fields, bool) {
	if r.ParseForm() != nil {
		return nil, false
	}
	p := fields{}
	for k, v := range r.Form {
		// TokenRouter sends identical query and body fields on API lookups.
		mirror := r.URL.Path == "/api.php" && len(v) == 2 && v[0] == v[1] && len(r.PostForm[k]) == 1
		if (!mirror && len(v) != 1) || !orderID.MatchString(k) || !utf8.ValidString(v[0]) || strings.ContainsAny(v[0], "\x00\r\n") {
			return nil, false
		}
		p[k] = v[0]
	}
	return p, true
}

func allowedURL(raw string, m Merchant) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.Fragment != "" || strings.Contains(raw, "\\") {
		return false
	}
	if _, err := url.ParseQuery(u.RawQuery); err != nil {
		return false
	}
	return slices.Contains(m.Domains, strings.ToLower(u.Host))
}

func reject(w http.ResponseWriter, msg string) { respond(w, 200, result{"code": -1, "msg": msg}) }

func (g *Gateway) epay(w http.ResponseWriter, r *http.Request) {
	p, ok := params(r)
	if !ok {
		reject(w, "参数格式错误")
		return
	}
	m, err := readConfig[Merchant](g.db, "merchants", p["pid"])
	snapshot := encode(m)
	if err == nil {
		m.Key, err = g.openSecret(m.Key)
	}
	if r.URL.Path == "/api.php" {
		if err != nil || !equal(m.Key, p["key"]) {
			reject(w, "商户认证失败")
			return
		}
		g.query(w, r.Context(), m, p)
		return
	}
	if err != nil || !m.Enabled || !equal(sign(p, m.Key), p["sign"]) || (p["sign_type"] != "" && p["sign_type"] != "MD5") {
		reject(w, "签名错误或商户不可用")
		return
	}
	n := fen(p["money"])
	if n <= 0 || !orderID.MatchString(p["out_trade_no"]) || !slices.Contains(m.Methods, p["type"]) || strings.TrimSpace(p["name"]) == "" || len(p["name"]) > 256 || len(p["param"]) > 512 || strings.ContainsAny(p["param"], "&=") || strings.TrimSpace(p["param"]) != p["param"] {
		reject(w, "订单参数无效")
		return
	}
	if m.Fixed || p["notify_url"] == "" {
		p["notify_url"] = m.NotifyURL
	}
	if m.Fixed || p["return_url"] == "" {
		p["return_url"] = m.ReturnURL
	}
	if !allowedURL(p["notify_url"], m) || (p["return_url"] != "" && !allowedURL(p["return_url"], m)) {
		reject(w, "通知或跳转地址未获授权")
		return
	}
	now := time.Now()
	o := Order{app: &m, appSnapshot: snapshot, Summary: Summary{PID: m.PID, Out: p["out_trade_no"], Trade: now.UTC().Format("20060102150405") + secret(8), Money: amount(n), Type: p["type"], Name: p["name"], Created: now.Unix(), Notify: "waiting"}, Token: secret(24), NotifyURL: p["notify_url"], ReturnURL: p["return_url"], Param: p["param"]}
	o, err = g.create(r.Context(), o)
	if err != nil {
		if errors.Is(err, errUnknown) || errors.Is(err, errCatFKLimit) {
			reject(w, err.Error())
		} else {
			reject(w, "无法建单，请检查订单号、商品数量、店铺和限额")
		}
		return
	}
	link := g.origin + "/cashier/" + o.Token
	if r.URL.Path == "/submit.php" {
		http.Redirect(w, r, link, http.StatusSeeOther)
		return
	}
	respond(w, 200, result{"code": 1, "msg": "success", "trade_no": o.Trade, "money": o.Money, "fee": o.Fee, "pay_amount": o.Pay, "payurl": link, "qrcode": o.QR})
}

func (o Order) status() string {
	if o.State == "paid" {
		return "TRADE_SUCCESS"
	}
	return "WAIT_BUYER_PAY"
}
func (o Order) wire() result {
	status := 0
	if o.State == "paid" {
		status = 1
	}
	row := result{"pid": o.PID, "trade_no": o.Trade, "out_trade_no": o.Out, "name": o.Name, "type": o.Type, "param": o.Param, "money": o.Money, "status": status, "trade_status": o.status(), "addtime": timestamp(o.Created), "endtime": ""}
	if o.PaidAt != 0 {
		row["endtime"] = timestamp(o.PaidAt)
	}
	return row
}
func timestamp(t int64) string {
	return time.Unix(t, 0).In(time.FixedZone("UTC+8", 28800)).Format(time.DateTime)
}

func (g *Gateway) query(w http.ResponseWriter, ctx context.Context, m Merchant, p fields) {
	switch p["act"] {
	case "order":
		var o Order
		var err error
		if p["out_trade_no"] != "" {
			o, err = g.order("pid=$1 AND merchant_ref=$2", m.PID, p["out_trade_no"])
		} else {
			o, err = g.order("pid=$1 AND trade=$2", m.PID, p["trade_no"])
		}
		if errors.Is(err, sql.ErrNoRows) || (p["trade_no"] != "" && p["trade_no"] != o.Trade) {
			reject(w, "订单不存在")
			return
		}
		if err != nil || o.State == "unknown" || o.State == "creating" {
			reject(w, "订单状态待核实")
			return
		}
		if liveConfirmable(o, time.Now().Unix()) {
			o = g.refreshOrder(ctx, o)
		}
		if o.State == "unknown" || o.State == "creating" {
			reject(w, "订单状态待核实")
			return
		}
		row := o.wire()
		row["code"] = 1
		row["msg"] = "success"
		respond(w, 200, row)
	case "orders":
		limit, _ := strconv.Atoi(p["limit"])
		page, _ := strconv.ParseUint(p["page"], 10, 31)
		if limit <= 0 || limit > 50 {
			limit = 20
		}
		list, err := g.orders("WHERE pid=$1 ORDER BY created DESC,trade DESC LIMIT $2 OFFSET $3", m.PID, limit, (max(1, page)-1)*uint64(limit))
		if err != nil {
			reject(w, "查询失败")
			return
		}
		data := []result{}
		for _, o := range list {
			row := o.wire()
			row["state"] = o.State
			data = append(data, row)
		}
		respond(w, 200, result{"code": 1, "msg": "success", "data": data, "count": len(data)})
	case "query":
		active := 0
		if m.Enabled {
			active = 1
		}
		var count int
		if err := g.db.QueryRow("SELECT count(*) FROM orders WHERE pid=$1", m.PID).Scan(&count); err != nil {
			reject(w, "查询失败")
			return
		}
		respond(w, 200, result{"code": 1, "msg": "success", "pid": m.PID, "active": active, "orders": count})
	default:
		reject(w, "不支持该操作或退款")
	}
}

func (o Order) signedURL(raw, key string) string {
	p := fields{"pid": o.PID, "trade_no": o.Trade, "out_trade_no": o.Out, "name": o.Name, "type": o.Type, "money": o.Money, "trade_status": "TRADE_SUCCESS", "param": o.Param}
	p["sign"] = sign(p, key)
	p["sign_type"] = "MD5"
	u, _ := url.Parse(raw)
	q := u.Query()
	for k, v := range p {
		q.Del(k)
		if v != "" {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}
