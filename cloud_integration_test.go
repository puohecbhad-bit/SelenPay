package main

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCloudWorkspaceLifecycle(t *testing.T) {
	t.Setenv("SMTP_HOST", "")
	t.Setenv("RESEND_API_KEY", "")
	t.Setenv("RESEND_FROM", "")
	dsn := os.Getenv("SELENPAY_TEST_DSN")
	if dsn == "" {
		dsn = ":memory:"
	}
	db, err := openDB(dsn)
	require.NoError(t, err)
	defer db.Close()
	g := Gateway{db: db, origin: "https://test.example", adminToken: secret(32)}
	h := g.handler()
	run := func(cookie *http.Cookie, path string, body any, status int) (result, *http.Cookie) {
		t.Helper()
		method := "POST"
		if body == nil {
			method = "GET"
		}
		raw := encode(body)
		if path == "/cloud/verify" || path == "/cloud/login" {
			raw = withProof(t, db, raw)
		}
		req := httptest.NewRequest(method, g.origin+path, strings.NewReader(raw))
		req.Header.Set("Origin", g.origin)
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		require.Equal(t, status, rec.Code, path+" "+rec.Body.String())
		if status == 404 {
			return nil, nil
		}
		var out result
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		if c := rec.Result().Cookies(); len(c) > 0 {
			return out, c[0]
		}
		return out, nil
	}
	run(nil, "/selenpay.zip", nil, 404)
	run(nil, "/cloud/state", nil, 401)
	_, admin := run(nil, "/admin/login", result{"token": g.adminToken}, 200)
	codes, _ := run(admin, "/admin/code", result{"plan": "starter", "days": 30, "count": 2, "valid_days": 1}, 200)
	email := secret(8) + "@example.test"
	signup := func(email string) *http.Cookie {
		pass := secret(15)
		hash, e := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.MinCost)
		require.NoError(t, e)
		code := secret(16)
		_, e = db.Exec("INSERT INTO cloud_challenges VALUES($1,'verify',$2,$3,$4)", email, authDigest(code), encode(registrationProof{TermsVersion: policyVersion, PrivacyVersion: policyVersion, AcknowledgedAt: time.Now().Unix(), PasswordHash: string(hash)}), time.Now().Unix()+900)
		require.NoError(t, e)
		run(nil, "/cloud/verify", result{"email": email, "code": code}, 200)
		_, cookie := run(nil, "/cloud/login", result{"email": email, "password": pass}, 200)
		return cookie
	}
	a, b := signup(email), signup(secret(8)+"@example.test")
	run(a, "/cloud/redeem", result{"code": codes["codes"].([]any)[0]}, 200)
	run(b, "/cloud/redeem", result{"code": codes["codes"].([]any)[0]}, 400)
	state, _ := run(a, "/cloud/state", nil, 200)
	require.Equal(t, "starter", state["plan"])
	run(a, "/admin/cloud", nil, 401)
	run(admin, "/admin/cloud", nil, 200)
	shop := Shop{Name: "store", Base: cloudShopBase, Goods: "goods", Token: secret(24), Enabled: true, Channel: "4", Rate: "1", Daily: "0", Single: "0", Minimum: "0"}
	saved, _ := run(a, "/cloud/shop", shop, 200)
	shop.ID = saved["id"].(string)
	run(b, "/cloud/shop", shop, 400)
	var uid string
	require.NoError(t, db.QueryRow("SELECT id FROM cloud_users WHERE email=$1", email).Scan(&uid))
	_, err = db.Exec("INSERT INTO cloud_domains(uid,domain,challenge,verified) VALUES($1,'shop.example','test',1)", uid)
	require.NoError(t, err)
	app := Merchant{Name: "A", Methods: []string{"wxpay"}, Domains: []string{"shop.example"}, Enabled: true, Shops: []string{shop.ID}, Fixed: true, NotifyURL: "https://shop.example/notify"}
	created, _ := run(a, "/cloud/app", app, 200)
	app.PID = created["pid"].(string)
	app.Rotate = true
	run(b, "/cloud/app", app, 400)
	state, _ = run(a, "/cloud/state", nil, 200)
	require.NotContains(t, encode(state), created["key"].(string))
	require.NotContains(t, encode(state), shop.Token)
	state, _ = run(b, "/cloud/state", nil, 200)
	require.Empty(t, state["apps"])
	require.Empty(t, state["shops"])
	m, err := readConfig[Merchant](db, "merchants", app.PID)
	require.NoError(t, err)
	s, err := readConfig[Shop](db, "shops", shop.ID)
	require.NoError(t, err)
	require.NotEqual(t, shop.Token, s.Token)
	require.NotEqual(t, created["key"], m.Key)
	o := Order{Summary: Summary{PID: m.PID, Trade: secret(16), Out: "one", Type: "wxpay", Created: time.Now().Unix(), Money: "1.00"}, Token: secret(24), app: &m, appSnapshot: encode(m)}
	require.NoError(t, g.reserve(&o, s, 100))
	o.PaidAt = time.Now().Unix()
	o.State = "paid"
	o.Pay = "1.00"
	require.NoError(t, g.save(&o))
	require.NoError(t, g.save(&o))
	state, _ = run(a, "/cloud/state", nil, 200)
	require.EqualValues(t, 1, state["used"])
	require.Len(t, state["orders"], 1)
	foreign, _ := run(b, "/cloud/orders?q="+o.Trade, nil, 200)
	require.Empty(t, foreign["orders"])
	run(b, "/cloud/resend", result{"trade_no": o.Trade}, 404)
	run(a, "/cloud/logs", nil, 200)
	run(a, "/cloud/logout", result{}, 200)
	run(a, "/cloud/state", nil, 401)
}

func TestScopedPayment(t *testing.T) {
	f := setup(t)
	db := f.g.db
	exec := func(q string, args ...any) { t.Helper(); _, e := db.Exec(q, args...); require.NoError(t, e) }
	exec("INSERT INTO cloud_users(id,email,password) VALUES('one','one','x'),('two','two','x')")
	m := f.merchant
	m.Fixed = true
	m.NotifyURL = "https://merchant.test/fixed"
	m.Shops = []string{f.shop.ID}
	m.Key, _ = f.g.sealSecret(m.Key)
	s := f.shop
	s.Token, _ = f.g.sealSecret(s.Token)
	exec("UPDATE merchants SET data=$1 WHERE id=$2", encode(m), m.PID)
	exec("UPDATE shops SET data=$1 WHERE id=$2", encode(s), s.ID)
	exec("INSERT INTO cloud_resources(kind,id,uid) VALUES('merchants',$1,'one'),('shops',$2,'two')", m.PID, s.ID)
	h := f.g.handler()
	require.Contains(t, post(h, "/mapi.php", f.form("first")).Body.String(), `"code":-1`)
	require.Zero(t, f.calls.Load())
	exec("UPDATE cloud_resources SET uid='one' WHERE kind='shops'")
	require.Contains(t, post(h, "/mapi.php", f.form("first")).Body.String(), `"code":1`)
	o, err := f.g.order("pid=$1", m.PID)
	require.NoError(t, err)
	require.Equal(t, m.NotifyURL, o.NotifyURL)
	exec("UPDATE cloud_users SET plan='starter',expires=1 WHERE id='one'")
	require.Contains(t, post(h, "/mapi.php", f.form("second")).Body.String(), `"code":-1`)
	require.EqualValues(t, 1, f.calls.Load())
	f.query.Store(result{"trade_no": o.Upstream})
	require.NoError(t, f.g.process(t.Context(), o))
	usage, err := f.g.usage("one")
	require.NoError(t, err)
	require.Equal(t, 1, usage)
}

// All checkout slots are reserved under a workspace lock, even across shops.
func TestMonthlyCapacity(t *testing.T) {
	dsn := os.Getenv("SELENPAY_TEST_DSN")
	if dsn == "" {
		dsn = ":memory:"
	}
	db, e := openDB(dsn)
	require.NoError(t, e)
	defer db.Close()
	g := Gateway{db: db, adminToken: secret(32)}
	uid := secret(8)
	exec := func(q string, args ...any) { t.Helper(); _, e := db.Exec(q, args...); require.NoError(t, e) }
	exec("INSERT INTO cloud_users(id,email,password) VALUES($1,$2,'x')", uid, uid+"@example.test")
	s := Shop{ID: secret(10), Enabled: true, Channel: "1", Daily: "0", Single: "0"}
	m := Merchant{PID: secret(8), Enabled: true, Shops: []string{s.ID}}
	exec("INSERT INTO shops(id,data) VALUES($1,$2)", s.ID, encode(s))
	exec("INSERT INTO merchants(id,data) VALUES($1,$2)", m.PID, encode(m))
	exec("INSERT INTO cloud_resources(uid,kind,id) VALUES($1,'merchants',$2),($1,'shops',$3)", uid, m.PID, s.ID)
	makeOrder := func() Order {
		return Order{Summary: Summary{PID: m.PID, Type: "alipay", Trade: secret(12), Out: secret(12), Created: time.Now().Unix()}, Token: secret(16), app: &m, appSnapshot: encode(m)}
	}
	for range 29 {
		o := makeOrder()
		require.NoError(t, g.reserve(&o, s, 100))
		o.State = "paid"
		o.PaidAt = time.Now().Unix()
		require.NoError(t, g.save(&o))
	}
	results := make(chan error, 5)
	for range 5 {
		go func() { o := makeOrder(); results <- g.reserve(&o, s, 100) }()
	}
	accepted := 0
	for range 5 {
		if <-results == nil {
			accepted++
		}
	}
	require.Equal(t, 1, accepted)
	used, e := g.usage(uid)
	require.NoError(t, e)
	require.Equal(t, 29, used)
	exec("UPDATE cloud_meter SET created=$1 WHERE uid=$2 AND paid=0", time.Now().Unix()-901, uid)
	o := makeOrder()
	require.NoError(t, g.reserve(&o, s, 100))
	o.State = "paid"
	o.PaidAt = time.Now().Unix()
	require.NoError(t, g.save(&o))
	require.NoError(t, g.save(&o))
	used, e = g.usage(uid)
	require.NoError(t, e)
	require.Equal(t, 30, used)
	_, e = g.routingShops(makeOrder())
	require.Error(t, e)
}
