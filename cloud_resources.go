package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"math/big"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

const resourceSchema = `
CREATE TABLE IF NOT EXISTS cloud_domains(
 uid TEXT NOT NULL, domain TEXT NOT NULL, challenge TEXT NOT NULL,
 verified INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(uid,domain)
);`

const (
	cloudShopBase = "https://www.shuzifa.com/shopApi"
	catFKBase     = "https://catfk.com/shopApi"
)

// Both platforms speak shopApi. The login token is scoped to the exact
// upstream chosen at creation, not an arbitrary tenant-provided URL.
func supportedShopBase(base string) bool {
	return base == cloudShopBase || base == catFKBase
}

var resourceHost = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)

func resourceDomain(d string) string {
	d = strings.ToLower(strings.TrimSpace(d))
	if len(d) > 243 || !resourceHost.MatchString(d) {
		return ""
	}
	return d
}

func (g *Gateway) domainChallenge(ctx context.Context, uid, d string, lookup func(context.Context, string) ([]string, error)) (result, error) {
	record := "_selenpay." + d
	_, err := g.db.ExecContext(ctx, "INSERT INTO cloud_domains(uid,domain,challenge) VALUES($1,$2,$3) ON CONFLICT(uid,domain) DO NOTHING", uid, d, secret(24))
	if err != nil {
		return nil, err
	}
	var value string
	var verified int
	err = g.db.QueryRowContext(ctx, "SELECT challenge,verified FROM cloud_domains WHERE uid=$1 AND domain=$2", uid, d).Scan(&value, &verified)
	if err != nil {
		return nil, err
	}
	if verified == 0 {
		c, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		if txt, e := lookup(c, record+"."); e == nil && slices.Contains(txt, value) {
			_, err = g.db.ExecContext(ctx, "UPDATE cloud_domains SET verified=1 WHERE uid=$1 AND domain=$2 AND challenge=$3", uid, d, value)
			if err != nil {
				return nil, err
			}
			verified = 1
			g.audit(uid, "domain.verify", d)
		}
	}
	return result{"record": record, "value": value, "verified": verified == 1}, nil
}

func validResourceShop(s Shop) bool {
	return supportedShopBase(s.Base) && strings.TrimSpace(s.Name) != "" && strings.TrimSpace(s.Goods) != "" && s.method() != "" && fen(s.Rate) >= 0 && fen(s.Rate) <= 10000 && fen(s.Minimum) >= 0 && fen(s.Minimum) <= 10000 && fen(s.Single) >= 0 && fen(s.Daily) >= 0
}

func validResourceApp(m Merchant) bool {
	if strings.TrimSpace(m.Name) == "" || len(m.Domains) == 0 || len(m.Methods) == 0 || len(m.Shops) == 0 {
		return false
	}
	for _, method := range m.Methods {
		if method != "wxpay" && method != "alipay" {
			return false
		}
	}
	for i, d := range m.Domains {
		m.Domains[i] = resourceDomain(d)
		if m.Domains[i] == "" {
			return false
		}
	}
	return (!m.Fixed || m.NotifyURL != "") && (m.NotifyURL == "" || allowedURL(m.NotifyURL, m)) && (m.ReturnURL == "" || allowedURL(m.ReturnURL, m))
}

// Read raw configs before BeginTx (SQLite has one connection). Compare the
// previous JSON on update so a concurrent rotation cannot be overwritten.
func (g *Gateway) saveResource(ctx context.Context, uid, kind, id, previous string, v any) bool {
	tx, err := g.db.BeginTx(ctx, nil)
	if err != nil {
		return false
	}
	defer tx.Rollback()
	if _, err = tx.Exec("UPDATE cloud_users SET plan=plan WHERE id=$1", uid); err != nil {
		return false
	}
	u, err := loadAccount(tx, uid)
	if err != nil || u.Disabled || !u.active() {
		return false
	}
	max := u.limits().Shops
	if m, ok := v.(Merchant); ok {
		max = u.limits().Apps
		for _, sid := range m.Shops {
			if !owns(tx, uid, "shops", sid) {
				return false
			}
		}
		for _, d := range m.Domains {
			var verified int
			if tx.QueryRow("SELECT verified FROM cloud_domains WHERE uid=$1 AND domain=$2", uid, d).Scan(&verified) != nil || verified != 1 {
				return false
			}
		}
	}
	if previous == "" {
		var count int
		if tx.QueryRow("SELECT COUNT(*) FROM cloud_resources WHERE uid=$1 AND kind=$2", uid, kind).Scan(&count) != nil || count >= max {
			return false
		}
		if _, err = tx.Exec("INSERT INTO cloud_resources(kind,id,uid) VALUES($1,$2,$3)", kind, id, uid); err != nil {
			return false
		}
		if _, err = tx.Exec("INSERT INTO "+kind+"(id,data) VALUES($1,$2)", id, encode(v)); err != nil {
			return false
		}
	} else {
		if !owns(tx, uid, kind, id) {
			return false
		}
		res, e := tx.Exec("UPDATE "+kind+" SET data=$1 WHERE id=$2 AND data=$3", encode(v), id, previous)
		if e != nil {
			return false
		}
		if n, e := res.RowsAffected(); e != nil || n != 1 {
			return false
		}
	}
	return tx.Commit() == nil
}

func (g *Gateway) cloudResources(w http.ResponseWriter, r *http.Request, u cloudAccount) {
	dec := json.NewDecoder(r.Body)
	ctx := r.Context()
	var err error
	previous := ""
	switch r.URL.Path {
	case "/cloud/domain":
		var in struct{ Domain string }
		if dec.Decode(&in) != nil || resourceDomain(in.Domain) == "" {
			break
		}
		out, e := g.domainChallenge(ctx, u.ID, resourceDomain(in.Domain), net.DefaultResolver.LookupTXT)
		if e != nil {
			respond(w, 500, result{"msg": "域名验证失败"})
			return
		}
		respond(w, 200, out)
		return
	case "/cloud/probe":
		var in struct{ ID string }
		if dec.Decode(&in) != nil || !owns(g.db, u.ID, "shops", in.ID) {
			break
		}
		s, e := readConfig[Shop](g.db, "shops", in.ID)
		if e != nil || !supportedShopBase(s.Base) {
			break
		}
		s.Token, e = g.openSecret(s.Token)
		if e != nil {
			break
		}
		a, e := g.adapter(s)
		if e == nil {
			if info, e := a.metadata(ctx, s, true); e == nil && info.code(s) != "" {
				msg := "已读取店铺渠道及商品报价"
				if s.Token == "" {
					msg = "商品报价正常，请在商家中心确认已开通所选渠道"
				}
				respond(w, 200, result{"msg": msg})
				return
			}
		}
		respond(w, 502, result{"msg": "店铺探测失败，请核对商品和支付渠道，若配置了 Token 也请检查其有效性"})
		return
	case "/cloud/shop":
		var input struct {
			Shop
			ClearToken bool `json:"clear_token"`
		}
		if dec.Decode(&input) != nil {
			break
		}
		s := input.Shop
		s.Token = strings.TrimSpace(s.Token)
		if len(s.Token) > 4096 || (input.ClearToken && s.Token != "") {
			break
		}
		if s.ID == "" || strings.Contains(s.Goods, "://") {
			s.Goods = shopGoodsID(s.Base, s.Goods)
		}
		if !supportedShopBase(s.Base) || s.method() == "" || !s.normalizePrincipalLimit() {
			break
		}
		if s.Token != "" {
			s.Token, err = g.sealSecret(s.Token)
			if err != nil {
				break
			}
		}
		if s.ID == "" {
			s.usePlatformFee(nil)
			s.ID = secret(8)
		} else {
			if !owns(g.db, u.ID, "shops", s.ID) {
				break
			}
			old, e := readConfig[Shop](g.db, "shops", s.ID)
			if e != nil || old.Base != s.Base {
				break
			}
			previous = encode(old)
			s.usePlatformFee(&old)
			if s.Token == "" && !input.ClearToken {
				s.Token = old.Token
			}
		}
		if !validResourceShop(s) || !g.saveResource(ctx, u.ID, "shops", s.ID, previous, s) {
			break
		}
		g.adapters.Clear()
		g.audit(u.ID, "shop.save", s.ID)
		respond(w, 200, result{"id": s.ID})
		return
	case "/cloud/app":
		var m Merchant
		if dec.Decode(&m) != nil || !validResourceApp(m) {
			break
		}
		reveal := m.PID == "" || m.Rotate
		if m.PID == "" {
			n, e := rand.Int(rand.Reader, big.NewInt(900000000))
			if e != nil {
				break
			}
			m.PID = n.Add(n, big.NewInt(100000000)).String()
		} else {
			if !owns(g.db, u.ID, "merchants", m.PID) {
				break
			}
			old, e := readConfig[Merchant](g.db, "merchants", m.PID)
			if e != nil {
				break
			}
			previous = encode(old)
			m.Key = old.Key
		}
		out := result{"pid": m.PID}
		action := "app.save"
		if reveal {
			key := secret(16)
			m.Key, err = g.sealSecret(key)
			if err != nil {
				break
			}
			out["key"] = key
			if m.Rotate {
				action = "app.rotate"
			}
		}
		m.Rotate = false
		if !g.saveResource(ctx, u.ID, "merchants", m.PID, previous, m) {
			break
		}
		g.audit(u.ID, action, m.PID)
		w.Header().Set("Cache-Control", "no-store")
		respond(w, 200, out)
		return
	default:
		http.NotFound(w, r)
		return
	}
	respond(w, 400, result{"msg": "请检查配置、域名验证、资源归属及套餐限额"})
}
