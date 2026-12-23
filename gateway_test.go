package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	sz "selenpay/internal/shuzifaclient"
)

type fixture struct {
	g             *Gateway
	merchant      Merchant
	shop          Shop
	calls         atomic.Int32
	query         atomic.Value
	createFailure atomic.Bool
}

func setup(t *testing.T) *fixture {
	t.Helper()
	return setupChannelMode(t, true)
}
func setupChannelMode(t *testing.T, withToken bool) *fixture {
	t.Helper()
	db, err := openDB(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	f := &fixture{g: &Gateway{db: db, origin: "https://gateway.test", adminToken: secret(32)}}
	shop := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data any
		switch r.URL.Path {
		case "/Shop/getUserChannel":
			if !withToken {
				t.Error("unexpected channel lookup without token")
			}
			data = []result{{"id": 4, "code": "WeixinNative", "status": 1}}
		case "/Shop/goodsInfo":
			data = result{"goods_key": "goods", "extend": result{"stock_count": 100}}
		case "/Shop/getGoodsPrice":
			var req struct{ Quantity int }
			_ = json.NewDecoder(r.Body).Decode(&req)
			data = result{"original_amount": req.Quantity, "total_amount": amount(int64(req.Quantity) * 106)}
		case "/Pay/order":
			n := f.calls.Add(1)
			if f.createFailure.Load() {
				http.Error(w, "lost response", 502)
				return
			}
			data = result{"trade_no": fmt.Sprintf("shop-%d", n), "total_amount": "10.60", "payurl": "https://" + r.Host + "/pay"}
		case "/pay":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<img src="/payApi/common/generateQrcode.html?str=weixin%253A%252F%252Fwxpay%252Fbizpayurl%253Fpr%253Dsample">`)
			return
		case "/Pay/query":
			data = f.query.Load()
			if data == nil {
				respond(w, 200, result{"code": 0, "msg": "未支付", "data": nil})
				return
			}
		default:
			http.NotFound(w, r)
			return
		}
		respond(w, 200, result{"code": 1, "data": data})
	}))
	t.Cleanup(shop.Close)
	f.shop = Shop{ID: "fixture", Base: shop.URL, Token: secret(16), Goods: "goods", Channel: "4", Rate: "6", Minimum: "0.10", Single: "0", Daily: "10.60", Enabled: true}
	if !withToken {
		f.shop.Token = ""
	}
	require.True(t, storeConfig(db, "shops", f.shop.ID, f.shop, ""))
	for _, s := range []Shop{f.shop, {Base: shop.URL}} {
		a, err := f.g.adapter(s)
		require.NoError(t, err)
		a.client, err = sz.NewClient(sz.Config{BaseURL: s.Base, Token: s.Token, HTTPClient: shop.Client()})
		require.NoError(t, err)
	}
	var ok bool
	f.merchant, ok = f.g.merchant(Merchant{Name: "merchant", Enabled: true, Domains: []string{"merchant.test"}, Methods: []string{"wxpay"}})
	require.True(t, ok)
	return f
}

func (f *fixture) form(out string) url.Values {
	p := fields{"pid": f.merchant.PID, "name": "充值", "type": "wxpay", "out_trade_no": out, "notify_url": "https://merchant.test/notify", "return_url": "https://merchant.test/return", "money": "10.00"}
	p["sign"] = sign(p, f.merchant.Key)
	v := url.Values{}
	for k, value := range p {
		v.Set(k, value)
	}
	return v
}

func post(h http.Handler, path string, p url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(p.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestPaymentLifecycle(t *testing.T) {
	t.Run("store channels", func(t *testing.T) { testPaymentLifecycle(t, true) })
	t.Run("known channels", func(t *testing.T) { testPaymentLifecycle(t, false) })
}
func testPaymentLifecycle(t *testing.T, withToken bool) {
	f := setupChannelMode(t, withToken)
	h := f.g.handler()
	var attempts atomic.Int32
	notifications := make(chan url.Values, 2)
	receiver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		notifications <- r.URL.Query()
		if attempts.Add(1) > 1 {
			fmt.Fprint(w, "success")
		}
	}))
	defer receiver.Close()
	f.g.callbacks = receiver.Client()
	f.merchant.Domains = append(f.merchant.Domains, strings.TrimPrefix(receiver.URL, "https://"))
	m, ok := f.g.merchant(f.merchant)
	require.True(t, ok)
	require.Empty(t, m.Key)
	p := f.form("merchant-1")
	p.Set("notify_url", receiver.URL)
	require.Contains(t, post(h, "/mapi.php", p).Body.String(), `"code":-1`)
	signed := fields{}
	for k := range p {
		signed[k] = p.Get(k)
	}
	p.Set("sign", sign(signed, f.merchant.Key))
	w := post(h, "/mapi.php", p)
	require.Contains(t, w.Body.String(), `"pay_amount":"10.60"`)
	o, err := f.g.order("merchant_ref=$1", "merchant-1")
	require.NoError(t, err)
	require.Equal(t, "0.60", o.Fee)
	require.Equal(t, "weixin://wxpay/bizpayurl?pr=sample", o.QR)
	image := httptest.NewRecorder()
	h.ServeHTTP(image, httptest.NewRequest("GET", "/qr/"+o.Token, nil))
	require.Equal(t, "image/png", image.Header().Get("Content-Type"))
	require.Equal(t, f.g.origin+"/cashier/"+o.Token, post(h, "/submit.php", p).Header().Get("Location"))
	require.Contains(t, post(h, "/mapi.php", f.form("over-limit")).Body.String(), `"code":-1`)
	require.EqualValues(t, 1, f.calls.Load())
	// Expiry doesn't close the upstream. A wrong amount or identity cannot
	// fall back to the amount observed when the shop created the order.
	o.Created = time.Now().Unix() - 1000
	for _, bad := range []result{{"total_amount": "10.00"}, {"trade_no": "foreign"}, {"total_amount": "10.600001"}} {
		f.query.Store(bad)
		require.Error(t, f.g.process(t.Context(), o))
		o, err = f.g.order("trade=$1", o.Trade)
		require.NoError(t, err)
		require.Equal(t, "expired", o.State)
	}
	f.query.Store(result{"trade_no": o.Upstream})
	run := func(success bool) {
		err := f.g.process(t.Context(), o)
		if success {
			require.NoError(t, err)
		} else {
			require.Error(t, err)
		}
		o, err = f.g.order("trade=$1", o.Trade)
		require.NoError(t, err)
	}
	run(true)
	require.Equal(t, "paid", o.State)
	run(false)
	require.Equal(t, "retry", o.Notify)
	run(true)
	require.Equal(t, "success", o.Notify)
	for range 2 {
		q := <-notifications
		require.Equal(t, "10.00", q.Get("money"))
		require.Equal(t, "TRADE_SUCCESS", q.Get("trade_status"))
		params := fields{}
		for k := range q {
			params[k] = q.Get(k)
		}
		require.Equal(t, sign(params, f.merchant.Key), q.Get("sign"))
	}
	q := url.Values{"act": {"order"}, "pid": {o.PID}, "out_trade_no": {o.Out}, "key": {f.merchant.Key}}
	body := post(h, "/api.php?"+q.Encode(), q).Body.String()
	require.Contains(t, body, `"status":1`)
	require.Contains(t, body, `"money":"10.00"`)
	require.NotContains(t, body, o.Token)
}

func TestUncertainCreateCannotBeRepeated(t *testing.T) {
	f := setup(t)
	f.createFailure.Store(true)
	h := f.g.handler()
	p := f.form("same")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { post(h, "/mapi.php", p) })
	}
	wg.Wait()
	o, err := f.g.order("merchant_ref=$1", "same")
	require.NoError(t, err)
	require.Equal(t, "unknown", o.State)
	require.EqualValues(t, 1, f.calls.Load())
	require.Error(t, f.g.confirm(context.Background(), &o))
}

func TestAdminAndCashierIsolation(t *testing.T) {
	f := setup(t)
	h := f.g.handler()
	request := func(method, path, origin string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, f.g.origin+path, strings.NewReader(encode(result{"token": f.g.adminToken})))
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	get := func(path string, c *http.Cookie) *httptest.ResponseRecorder {
		return request("GET", path, "", c)
	}
	require.Equal(t, 401, get("/admin/state", nil).Code)
	require.Equal(t, 403, request("POST", "/admin/login", "https://foreign.test", nil).Code)
	login := request("POST", "/admin/login", f.g.origin, nil)
	require.Equal(t, 200, login.Code)
	require.Len(t, login.Result().Cookies(), 1)
	c := login.Result().Cookies()[0]
	require.True(t, c.HttpOnly && c.Secure)
	require.Equal(t, http.SameSiteStrictMode, c.SameSite)
	require.Equal(t, "/", c.Path)
	require.Empty(t, c.Domain)
	require.NotContains(t, login.Body.String(), c.Value)
	require.NotContains(t, login.Header().Get("Set-Cookie"), f.g.adminToken)
	state := get("/admin/state", c)
	require.Equal(t, 200, state.Code)
	require.NotContains(t, state.Body.String(), f.shop.Token)
	require.NotContains(t, state.Body.String(), f.merchant.Key)
	require.Equal(t, 403, request("POST", "/admin/logout", "https://foreign.test", c).Code)
	require.Equal(t, 200, get("/admin/state", c).Code)
	renewed := request("POST", "/admin/login", f.g.origin, c).Result().Cookies()[0]
	require.Equal(t, 401, get("/admin/state", c).Code)
	require.Equal(t, 200, get("/admin/state", renewed).Code)
	logout := request("POST", "/admin/logout", f.g.origin, renewed)
	require.Equal(t, -1, logout.Result().Cookies()[0].MaxAge)
	require.Equal(t, 401, get("/admin/state", renewed).Code)
	expired := request("POST", "/admin/login", f.g.origin, nil).Result().Cookies()[0]
	_, err := f.g.db.Exec("UPDATE admin_sessions SET expires=0")
	require.NoError(t, err)
	require.Equal(t, 401, get("/admin/state", expired).Code)
	require.Equal(t, 200, get("/admin", nil).Code)
	require.Equal(t, 200, get("/assets/admin.js", nil).Code)
	require.Equal(t, 404, get("/checkout/unknown", nil).Code)
	redirect := httptest.NewRecorder()
	h.ServeHTTP(redirect, httptest.NewRequest("GET", "http://gateway.test/admin", nil))
	require.Equal(t, f.g.origin+"/admin", redirect.Header().Get("Location"))
	require.Error(t, publicDial("tcp", "127.0.0.1:443", nil))
	require.False(t, allowedURL("https://merchant.test@evil.test", f.merchant))
}

func TestFinalChargeRechecksLimitsAndFreezesActualFee(t *testing.T) {
	for _, tc := range []struct {
		name, limit   string
		quoted, total int64
		want          string
	}{
		{"no surcharge", "10.60", 1060, 1000, "pending"},
		{"higher than reserved", "10.00", 1000, 1060, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			previous := encode(f.shop)
			f.shop.Single = tc.limit
			require.True(t, storeConfig(f.g.db, "shops", f.shop.ID, f.shop, previous))
			o := Order{Summary: Summary{Trade: "trade", Out: "out", PID: f.merchant.PID, Created: time.Now().Unix(), Money: "10.00"}}
			require.NoError(t, f.g.reserve(&o, f.shop, tc.quoted))
			o.Upstream = "shop"
			o.Pay = amount(tc.total)
			o.Confirmed = o.Pay
			o.State = "pending"
			o.Checkout = "https://shop.test/pay"
			require.NoError(t, f.g.freeze(&o, f.shop, tc.quoted))
			got, err := f.g.order("trade=$1", o.Trade)
			require.NoError(t, err)
			require.Equal(t, tc.want, got.State)
			if tc.want == "unknown" {
				require.Empty(t, got.Checkout)
			}
			var reserved int64
			require.NoError(t, f.g.db.QueryRow("SELECT reserved FROM orders WHERE trade=$1", o.Trade).Scan(&reserved))
			require.Equal(t, tc.total, reserved)
		})
	}
}

func TestRoutingAndPrincipalPrecision(t *testing.T) {
	s := Shop{Base: "https://www.catfk.com/shopApi", Rate: "1.80", Minimum: "0.10"}
	require.True(t, s.allows(9999))
	require.True(t, s.allows(10000))
	require.True(t, s.allows(50000))
	require.EqualValues(t, 110, s.ceiling(100))
	require.EqualValues(t, 1020, s.ceiling(1001))
	require.EqualValues(t, -1, fen("10.001"))
}
