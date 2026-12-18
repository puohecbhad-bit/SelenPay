package main

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"os"
	sz "selenpay/internal/shuzifaclient"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func subscriptionFixture(t *testing.T) (*Gateway, cloudAccount) {
	t.Helper()
	t.Setenv("SELENPAY_ALIPAY_GOODS", "ali_test")
	t.Setenv("SELENPAY_WXPAY_GOODS", "wx_test")
	dsn := os.Getenv("SELENPAY_TEST_DSN")
	if dsn == "" {
		dsn = ":memory:"
	}
	db, err := openDB(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	u := cloudAccount{ID: secret(12), Email: secret(6) + "@example.test", Plan: "free"}
	_, err = db.Exec("INSERT INTO cloud_users(id,email,password) VALUES($1,$2,'x')", u.ID, u.Email)
	require.NoError(t, err)
	return &Gateway{db: db, origin: "https://gateway.test", adminToken: secret(32)}, u
}
func TestSubscriptionCheckout(t *testing.T) {
	for _, tc := range []struct {
		method, plan, channel, goods string
		n, total                     int64
	}{
		{"alipay", "starter", "1", "ali_test", 10, 1018}, {"alipay", "pro", "1", "ali_test", 30, 3054}, {"alipay", "business", "1", "ali_test", 99, 10078},
		{"wxpay", "starter", "4", "wx_test", 10, 1060}, {"wxpay", "pro", "4", "wx_test", 30, 3180}, {"wxpay", "business", "4", "wx_test", 99, 10494},
	} {
		t.Run(tc.method+tc.plan, func(t *testing.T) {
			g, u := subscriptionFixture(t)
			s, ok := subscriptionShop(tc.method)
			require.True(t, ok)
			ref := secret(12)
			var creates atomic.Int32
			var paid atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var b result
				_ = json.NewDecoder(r.Body).Decode(&b)
				var data any
				switch r.URL.Path {
				case "/Shop/goodsInfo":
					data = result{"goods_key": tc.goods, "name": "unit"}
				case "/Shop/getGoodsPrice":
					q := int64(b["quantity"].(float64))
					total := tc.total
					if q == 1 {
						total = 100
					}
					data = result{"original_amount": q, "total_amount": amount(total)}
				case "/Pay/order":
					creates.Add(1)
					if b["channel_id"] != tc.channel || b["goods_key"] != tc.goods || b["quantity"] != float64(tc.n) {
						t.Errorf("wrong order: %v", b)
					}
					data = result{"trade_no": ref, "total_amount": amount(tc.total), "payurl": strings.TrimSuffix(s.Base, "/shopApi") + "/pay"}
				case "/Pay/query":
					val := tc.total
					if !paid.Load() {
						val++
					}
					data = result{"trade_no": ref, "total_amount": amount(val)}
				case "/pay":
					return
				default:
					t.Errorf("unexpected %s", r.URL.Path)
				}
				respond(w, 200, result{"code": 1, "data": data})
			}))
			defer srv.Close()
			for _, cfg := range []Shop{s, {Base: s.Base}} {
				a, e := g.adapter(cfg)
				require.NoError(t, e)
				client := srv.Client()
				client.Transport = testMailTransport(func(r *http.Request) (*http.Response, error) {
					if r.URL.Host != strings.TrimPrefix(srv.URL, "http://") {
						return &http.Response{StatusCode: 404, Body: http.NoBody, Request: r}, nil
					}
					return http.DefaultTransport.RoundTrip(r)
				})
				a.client, e = sz.NewClient(sz.Config{BaseURL: srv.URL, HTTPClient: client})
				require.NoError(t, e)
			}
			buy := func(body result, status int) result {
				t.Helper()
				w := httptest.NewRecorder()
				g.subscribe(w, httptest.NewRequest("POST", "/cloud/subscribe", strings.NewReader(encode(body))), u)
				require.Equal(t, status, w.Code, w.Body.String())
				var out result
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
				return out
			}
			buy(result{"plan": tc.plan, "method": tc.method, "money": "0.01"}, 400)
			input := result{"plan": tc.plan, "method": tc.method}
			order := buy(input, 200)
			require.Equal(t, amount(tc.total), order["pay_amount"])
			require.Equal(t, amount(tc.n*100), order["money"])
			buy(input, 409)
			require.EqualValues(t, 1, creates.Load())
			w := httptest.NewRecorder()
			g.subscriptionList(w, cloudAccount{ID: "other"})
			require.NotContains(t, w.Body.String(), order["trade_no"])
			w = httptest.NewRecorder()
			g.subscriptionList(w, u)
			require.Contains(t, w.Body.String(), order["trade_no"])
			get := func() Order { o, e := g.order("trade=$1", order["trade_no"]); require.NoError(t, e); return o }
			require.Error(t, g.process(t.Context(), get()))
			unchanged, e := loadAccount(g.db, u.ID)
			require.NoError(t, e)
			require.Equal(t, "free", unchanged.Plan)
			paid.Store(true)
			stale := get()
			require.NoError(t, g.process(t.Context(), stale))
			require.Error(t, g.process(t.Context(), stale))
			o := get()
			require.Equal(t, "paid", o.State)
			require.Zero(t, o.Due)
			after, e := loadAccount(g.db, u.ID)
			require.NoError(t, e)
			require.Equal(t, tc.plan, after.Plan)
			require.InDelta(t, time.Now().Unix()+30*86400, after.Expires, 3)
			require.NoError(t, g.save(&o))
			again, e := loadAccount(g.db, u.ID)
			require.NoError(t, e)
			require.Equal(t, after.Expires, again.Expires)
			w = httptest.NewRecorder()
			g.handler().ServeHTTP(w, httptest.NewRequest("GET", "/checkout/"+o.Token, nil))
			require.Contains(t, w.Body.String(), "/dashboard/billing")
		})
	}
}
func TestSubscriptionAtomic(t *testing.T) {
	g, u := subscriptionFixture(t)
	exp := time.Now().Unix() + 3600
	_, e := g.db.Exec("UPDATE cloud_users SET plan='pro',expires=$1 WHERE id=$2", exp, u.ID)
	require.NoError(t, e)
	makeOrder := func() Order {
		trade := secret(10)
		return Order{Summary: Summary{Trade: trade, PID: subscriptionPID, Out: trade, Shop: "cloud-alipay", Money: "30.00", Pay: "30.54", Created: time.Now().Unix(), State: "creating"}, Token: secret(14)}
	}
	type attempt struct {
		o Order
		e error
	}
	ch := make(chan attempt, 4)
	for range 4 {
		go func() { o := makeOrder(); ch <- attempt{o, g.reserveSubscription(u.ID, "pro", o, 3054)} }()
	}
	var o Order
	for range 4 {
		v := <-ch
		if v.e == nil {
			require.Empty(t, o.Trade)
			o = v.o
		} else {
			require.ErrorIs(t, v.e, errInProgress)
		}
	}
	require.NotEmpty(t, o.Trade)
	o.State = "paid"
	o.Confirmed = o.Pay
	o.Upstream = secret(12)
	o.PaidAt = time.Now().Unix()
	require.NoError(t, g.save(&o))
	a, e := loadAccount(g.db, u.ID)
	require.NoError(t, e)
	require.Equal(t, exp+30*86400, a.Expires)
	var cnt int
	require.NoError(t, g.db.QueryRow("SELECT count(*) FROM cloud_meter WHERE uid=$1", u.ID).Scan(&cnt))
	require.Zero(t, cnt)
}
