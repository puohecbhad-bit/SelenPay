package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func (g *Gateway) state() (result, error) {
	ms, err := scopedConfigs[Merchant](g.db, "merchants", "")
	if err != nil {
		return nil, err
	}
	for i := range ms {
		ms[i].Key = ""
	}
	shops, err := scopedConfigs[Shop](g.db, "shops", "")
	if err != nil {
		return nil, err
	}
	for i := range shops {
		shops[i].Token = ""
	}
	latest, err := g.orders("ORDER BY created DESC,trade DESC LIMIT 100")
	if err != nil {
		return nil, err
	}
	list := []Summary{}
	for _, o := range latest {
		list = append(list, o.Summary)
	}
	today, err := g.orders("WHERE created>=$1", dayStart(time.Now().Unix()))
	if err != nil {
		return nil, err
	}
	var paid, retry, unknown int
	var total, fee int64
	for _, o := range today {
		if o.State == "paid" {
			paid++
			total += fen(o.Pay)
			fee += fen(o.Fee)
		}
		if o.Notify == "retry" {
			retry++
		}
		if o.State == "unknown" {
			unknown++
		}
	}
	return result{"fee_defaults": feeDefaults, "merchants": ms, "shops": shops, "orders": list, "stats": result{"count": len(today), "paid": paid, "total": amount(total), "fee": amount(fee), "retry": retry, "unknown": unknown}}, nil
}

func storeConfig(db *sql.DB, table, id string, value any, previous string) bool {
	if previous == "" {
		_, err := db.Exec("INSERT INTO "+table+"(id,data) VALUES($1,$2)", id, encode(value))
		return err == nil
	}
	res, err := db.Exec("UPDATE "+table+" SET data=$1 WHERE id=$2 AND data=$3", encode(value), id, previous)
	if err != nil {
		return false
	}
	n, err := res.RowsAffected()
	return err == nil && n == 1
}

func (g *Gateway) merchant(m Merchant) (Merchant, bool) {
	if strings.TrimSpace(m.Name) == "" || len(m.Domains) == 0 || len(m.Methods) == 0 {
		return m, false
	}
	for _, method := range m.Methods {
		if method != "wxpay" && method != "alipay" {
			return m, false
		}
	}
	for i, d := range m.Domains {
		u, err := url.Parse("https://" + d)
		if err != nil || u.Hostname() == "" || u.Host != d || u.User != nil {
			return m, false
		}
		m.Domains[i] = strings.ToLower(d)
	}
	previous := ""
	reveal := m.PID == "" || m.Rotate
	if m.PID == "" {
		n, err := rand.Int(rand.Reader, big.NewInt(900000000))
		if err != nil {
			return m, false
		}
		m.PID = fmt.Sprint(100000000 + n.Int64())
	} else {
		if uid, e := ownerOf(g.db, "merchants", m.PID); e != nil || uid != "" {
			return m, false
		}
		old, err := readConfig[Merchant](g.db, "merchants", m.PID)
		if err != nil {
			return m, false
		}
		previous = encode(old)
		m.Key = old.Key
	}
	if reveal {
		m.Key = secret(16)
	}
	m.Rotate = false
	ok := storeConfig(g.db, "merchants", m.PID, m, previous)
	if !reveal {
		m.Key = ""
	}
	return m, ok
}

func (g *Gateway) shop(s Shop) (Shop, bool) {
	s.Base = strings.TrimRight(s.Base, "/")
	if !s.normalizePrincipalLimit() {
		return s, false
	}
	if s.ID == "" {
		s.usePlatformFee(nil)
	}
	u, err := url.Parse(s.Base)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" || s.Name == "" || s.Goods == "" || s.method() == "" || fen(s.Rate) < 0 || fen(s.Rate) > 10000 || fen(s.Minimum) < 0 || fen(s.Minimum) > 10000 || fen(s.Single) < 0 || fen(s.Daily) < 0 {
		return s, false
	}
	previous := ""
	if s.ID == "" {
		s.ID = secret(8)
	} else {
		if uid, e := ownerOf(g.db, "shops", s.ID); e != nil || uid != "" {
			return s, false
		}
		old, err := readConfig[Shop](g.db, "shops", s.ID)
		if err != nil {
			return s, false
		}
		previous = encode(old)
		s.usePlatformFee(&old)
		if s.Token == "" {
			if old.Base != s.Base {
				return s, false
			}
			s.Token = old.Token
		}
	}
	if strings.TrimSpace(s.Token) == "" && !supportedShopBase(s.Base) {
		return s, false
	}
	ok := storeConfig(g.db, "shops", s.ID, s, previous)
	if ok {
		g.adapters.Clear()
	}
	s.Token = ""
	return s, ok
}

func (g *Gateway) admin(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/admin/state" {
		state, err := g.state()
		if err != nil {
			respond(w, 503, result{"msg": "读取数据失败"})
			return
		}
		respond(w, 200, state)
		return
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	switch r.URL.Path {
	case "/admin/merchant":
		var m Merchant
		if decoder.Decode(&m) == nil {
			if saved, ok := g.merchant(m); ok {
				respond(w, 200, saved)
				return
			}
		}
	case "/admin/shop":
		var s Shop
		if decoder.Decode(&s) == nil {
			if saved, ok := g.shop(s); ok {
				respond(w, 200, saved)
				return
			}
		}
	case "/admin/probe":
		var in struct{ ID string }
		if decoder.Decode(&in) != nil {
			break
		}
		if uid, e := ownerOf(g.db, "shops", in.ID); e != nil || uid != "" {
			break
		}
		s, err := readConfig[Shop](g.db, "shops", in.ID)
		if err != nil {
			break
		}
		a, err := g.adapter(s)
		if err != nil {
			break
		}
		info, err := a.metadata(r.Context(), s, true)
		if err != nil {
			respond(w, 502, result{"msg": "店铺探测失败，请核对地址、令牌及商品"})
			return
		}
		channels := []string{}
		for _, c := range info.channels {
			if !c.Status.Set || c.Status.Value == 1 {
				channels = append(channels, c.ID.String()+" "+c.Code)
			}
		}
		respond(w, 200, result{"channels": channels, "goods": info.goods.Name, "price": amount(info.unit)})
		return
	case "/admin/check", "/admin/resend":
		var in struct {
			Trade string `json:"trade_no"`
		}
		if decoder.Decode(&in) != nil {
			break
		}
		o, err := g.order("trade=$1", in.Trade)
		if err != nil {
			break
		}
		if r.URL.Path == "/admin/resend" {
			if o.State != "paid" {
				break
			}
		} else if o.State == "paid" || o.Upstream == "" || o.Confirmed == "" {
			respond(w, 400, result{"msg": "无可核验的交易或已支付，请核对店铺订单"})
			return
		}
		if err := g.process(r.Context(), o); err != nil {
			if errors.Is(err, errUnknown) {
				break
			}
			respond(w, 502, result{"msg": "查单或通知未成功，请刷新核对"})
			return
		}
		respond(w, 200, result{"ok": true})
		return
	}
	respond(w, 400, result{"msg": "请检查输入项、域名及支付方式。修改店铺地址时需重新填写令牌。"})
}
