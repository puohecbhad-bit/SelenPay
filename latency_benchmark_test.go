package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	sz "selenpay/internal/shuzifaclient"
)

type latencyUpstream struct {
	rtt      time.Duration
	disabled bool
	server   *httptest.Server

	mu    sync.Mutex
	calls map[string]int
	seq   int
	paid  atomic.Bool
}

func newLatencyUpstream(t *testing.T, rtt time.Duration, disabled bool) *latencyUpstream {
	u := &latencyUpstream{rtt: rtt, disabled: disabled, calls: make(map[string]int)}
	u.server = httptest.NewServer(http.HandlerFunc(u.serveHTTP))
	t.Cleanup(u.server.Close)
	return u
}

func (u *latencyUpstream) delay(ctx context.Context) bool {
	timer := time.NewTimer(u.rtt)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func (u *latencyUpstream) count(name string) {
	u.mu.Lock()
	u.calls[name]++
	u.mu.Unlock()
}

func (u *latencyUpstream) countOf(name string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.calls[name]
}

func (u *latencyUpstream) serveHTTP(w http.ResponseWriter, r *http.Request) {
	label := r.URL.Path
	if label == "/pay" {
		label = "checkoutQR"
	}
	u.count(label)
	if !u.delay(r.Context()) {
		return
	}

	var data any
	statusCode := 1
	message := "ok"
	switch r.URL.Path {
	case "/Shop/getUserChannel":
		data = []result{{"id": 4, "code": "WeixinNative", "status": 1}}
	case "/Shop/goodsInfo":
		data = result{"goods_key": "goods", "extend": result{"stock_count": 100000}}
	case "/Shop/getGoodsPrice":
		var req struct {
			Quantity int `json:"quantity"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		data = result{
			"original_amount": req.Quantity,
			"total_amount":    amount(int64(req.Quantity) * 106),
		}
	case "/Pay/order":
		if u.disabled {
			statusCode = 0
			message = "该商户未启用此支付渠道"
			data = nil
			break
		}
		u.mu.Lock()
		u.seq++
		trade := fmt.Sprintf("bench-upstream-%d", u.seq)
		u.mu.Unlock()
		data = result{
			"trade_no":     trade,
			"total_amount": "10.60",
			"payurl":       "https://" + r.Host + "/pay?trade_no=" + url.QueryEscape(trade),
		}
	case "/pay":
		fmt.Fprint(w, `<img src="/payApi/common/generateQrcode.html?str=weixin%253A%252F%252Fwxpay%252Fbizpayurl%253Fpr%253Dbench">`)
		return
	case "/Pay/query":
		var req struct {
			TradeNo string `json:"trade_no"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		data = result{"trade_no": req.TradeNo, "total_amount": "10.60"}
		if !u.paid.Load() {
			statusCode = 0
		}
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	respond(w, http.StatusOK, result{"code": statusCode, "msg": message, "data": data})
}

func (u *latencyUpstream) markPaid() { u.paid.Store(true) }

type latencyCallback struct {
	mu     sync.Mutex
	events map[string][]latencyCallbackEvent
}

type latencyCallbackEvent struct {
	at    time.Time
	query url.Values
}

func newLatencyCallback() *latencyCallback {
	return &latencyCallback{events: make(map[string][]latencyCallbackEvent)}
}

func (c *latencyCallback) serveHTTP(w http.ResponseWriter, r *http.Request) {
	trade := r.URL.Query().Get("trade_no")
	c.mu.Lock()
	c.events[trade] = append(c.events[trade], latencyCallbackEvent{at: time.Now(), query: r.URL.Query()})
	c.mu.Unlock()
	fmt.Fprint(w, "success")
}

func (c *latencyCallback) count(trade string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.events[trade])
}

func (c *latencyCallback) first(trade string) (latencyCallbackEvent, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	events := c.events[trade]
	if len(events) == 0 {
		return latencyCallbackEvent{}, false
	}
	return events[0], true
}

type latencyRewriteTransport struct{ base http.RoundTripper }

func (t latencyRewriteTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	u := *r.URL
	if u.Scheme == "https" {
		u.Scheme = "http"
	}
	clone.URL = &u
	clone.Host = ""
	return t.base.RoundTrip(clone)
}

type latencyFixture struct {
	db        *sql.DB
	g         *Gateway
	gateway   *httptest.Server
	client    *http.Client
	callback  *latencyCallback
	callbackS *httptest.Server
	upstreams []*latencyUpstream
	merchant  Merchant
	key       string
}

func latencyRTT(t *testing.T) time.Duration {
	ms := 120
	if raw := strings.TrimSpace(os.Getenv("SELENPAY_BENCH_RTT_MS")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			ms = parsed
		} else {
			t.Logf("SELENPAY_BENCH_RTT_MS=%q is invalid, using %dms", raw, ms)
		}
	}
	return time.Duration(ms) * time.Millisecond
}

func latencyAssertFast() bool { return os.Getenv("SELENPAY_ASSERT_FAST") == "1" }

func newLatencyFixture(t *testing.T, disabled ...bool) *latencyFixture {
	t.Helper()
	db, err := openDB(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	callback := newLatencyCallback()
	callbackServer := httptest.NewTLSServer(http.HandlerFunc(callback.serveHTTP))
	t.Cleanup(callbackServer.Close)

	f := &latencyFixture{
		db:        db,
		callback:  callback,
		callbackS: callbackServer,
		key:       "bench-merchant-key-01234567890123456789",
		g: &Gateway{
			db:         db,
			origin:     "https://gateway.bench.test",
			adminToken: secret(32),
			callbacks:  callbackServer.Client(),
		},
	}
	rtt := latencyRTT(t)
	for _, fail := range disabled {
		u := newLatencyUpstream(t, rtt, fail)
		f.upstreams = append(f.upstreams, u)
	}
	uid := "bench-tenant-" + secret(6)
	_, err = db.Exec("INSERT INTO cloud_users(id,email,password,plan,expires) VALUES($1,$2,'bench','free',0)", uid, uid+"@bench.test")
	require.NoError(t, err)

	shopIDs := make([]string, len(f.upstreams))
	for i, upstream := range f.upstreams {
		shop := Shop{
			ID:       fmt.Sprintf("bench-shop-%d-%s", i, secret(4)),
			Name:     fmt.Sprintf("bench shop %d", i+1),
			Base:     upstream.server.URL,
			Token:    "bench-shop-token-" + secret(8),
			Goods:    "goods",
			Channel:  "4",
			Priority: i,
			Enabled:  true,
			Rate:     "6",
			Minimum:  "0.10",
			Single:   "0",
			Daily:    "0",
		}
		shopIDs[i] = shop.ID
		_, err = db.Exec("INSERT INTO shops(id,data) VALUES($1,$2)", shop.ID, encode(shop))
		require.NoError(t, err)
		_, err = db.Exec("INSERT INTO cloud_resources(kind,id,uid) VALUES('shops',$1,$2)", shop.ID, uid)
		require.NoError(t, err)

		adapter, err := f.g.adapter(shop)
		require.NoError(t, err)
		httpClient := &http.Client{
			Transport: latencyRewriteTransport{base: http.DefaultTransport},
			Timeout:   5 * time.Second,
		}
		adapter.client, err = sz.NewClient(sz.Config{BaseURL: shop.Base, Token: shop.Token, HTTPClient: httpClient})
		require.NoError(t, err)
	}

	f.merchant = Merchant{
		PID:       "bench-merchant-" + secret(6),
		Name:      "latency benchmark merchant",
		Key:       f.key,
		Enabled:   true,
		Domains:   []string{strings.TrimPrefix(callbackServer.URL, "https://")},
		Methods:   []string{"wxpay"},
		Shops:     shopIDs,
		NotifyURL: callbackServer.URL + "/notify",
		ReturnURL: callbackServer.URL + "/return",
	}
	_, err = db.Exec("INSERT INTO merchants(id,data) VALUES($1,$2)", f.merchant.PID, encode(f.merchant))
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO cloud_resources(kind,id,uid) VALUES('merchants',$1,$2)", f.merchant.PID, uid)
	require.NoError(t, err)

	f.gateway = httptest.NewServer(f.g.handler())
	t.Cleanup(f.gateway.Close)
	f.client = &http.Client{Transport: f.gateway.Client().Transport, Timeout: 30 * time.Second}
	return f
}

func latencyJSONRequest(t *testing.T, f *latencyFixture, method, path string, body io.Reader, headers map[string]string) (result, time.Duration) {
	t.Helper()
	req, err := http.NewRequest(method, f.gateway.URL+path, body)
	require.NoError(t, err)
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	start := time.Now()
	resp, err := f.client.Do(req)
	d := time.Since(start)
	require.NoError(t, err)
	defer resp.Body.Close()
	var out result
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &out), "status=%d body=%s", resp.StatusCode, raw)
	return out, d
}

func latencyForm(t *testing.T, f *latencyFixture, out string) url.Values {
	t.Helper()
	p := fields{
		"pid":          f.merchant.PID,
		"name":         "充值",
		"type":         "wxpay",
		"out_trade_no": out,
		"notify_url":   f.merchant.NotifyURL,
		"return_url":   f.merchant.ReturnURL,
		"money":        "10.00",
	}
	p["sign"] = sign(p, f.key)
	values := url.Values{}
	for key, value := range p {
		values.Set(key, value)
	}
	return values
}

func latencyCreateMAPI(t *testing.T, f *latencyFixture, out string) (result, time.Duration) {
	values := latencyForm(t, f, out)
	return latencyJSONRequest(t, f, http.MethodPost, "/mapi.php", strings.NewReader(values.Encode()), map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
}

func latencyCreateREST(t *testing.T, f *latencyFixture, out string) (result, time.Duration) {
	body := fmt.Sprintf(`{"out_trade_no":%q,"type":"wxpay","money":"10.00","name":"充值","notify_url":%q,"return_url":%q}`, out, f.merchant.NotifyURL, f.merchant.ReturnURL)
	return latencyJSONRequest(t, f, http.MethodPost, "/api/v1/payments", strings.NewReader(body), map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer " + f.merchant.PID + ":" + f.key,
	})
}

func latencyQueryMAPI(t *testing.T, f *latencyFixture, out string) (result, time.Duration) {
	query := url.Values{"act": {"order"}, "pid": {f.merchant.PID}, "out_trade_no": {out}, "key": {f.key}}
	return latencyJSONRequest(t, f, http.MethodGet, "/api.php?"+query.Encode(), nil, nil)
}

func latencyGetREST(t *testing.T, f *latencyFixture, trade string) (result, time.Duration) {
	return latencyJSONRequest(t, f, http.MethodGet, "/api/v1/payments/"+url.PathEscape(trade), nil, map[string]string{
		"Authorization": "Bearer " + f.merchant.PID + ":" + f.key,
	})
}

func latencyGetCheckout(t *testing.T, f *latencyFixture, token string) (result, time.Duration) {
	return latencyJSONRequest(t, f, http.MethodGet, "/checkout/"+url.PathEscape(token), nil, nil)
}

func latencyOrder(t *testing.T, f *latencyFixture, out string) Order {
	t.Helper()
	o, err := f.g.order("pid=$1 AND merchant_ref=$2", f.merchant.PID, out)
	require.NoError(t, err)
	return o
}

func latencyPercentiles(samples []time.Duration) (time.Duration, time.Duration, time.Duration) {
	values := append([]time.Duration(nil), samples...)
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	percentile := func(p int) time.Duration {
		index := (p*len(values)+99)/100 - 1
		if index < 0 {
			index = 0
		}
		if index >= len(values) {
			index = len(values) - 1
		}
		return values[index]
	}
	return percentile(50), percentile(95), percentile(99)
}

func latencyLogPercentiles(t *testing.T, label string, samples []time.Duration) (time.Duration, time.Duration, time.Duration) {
	t.Helper()
	p50, p95, p99 := latencyPercentiles(samples)
	t.Logf("%s P50=%.1fms P95=%.1fms P99=%.1fms samples=%d", label, float64(p50)/float64(time.Millisecond), float64(p95)/float64(time.Millisecond), float64(p99)/float64(time.Millisecond), len(samples))
	return p50, p95, p99
}

func latencyRequireFast(t *testing.T, label string, d time.Duration) {
	t.Helper()
	if latencyAssertFast() {
		require.LessOrEqual(t, d, 1500*time.Millisecond, "%s exceeded SELENPAY_ASSERT_FAST=1 limit", label)
	}
}

func TestLatencyCreateOrderColdAndWarm(t *testing.T) {
	f := newLatencyFixture(t, false)
	_, cold := latencyCreateMAPI(t, f, "latency-cold")
	t.Logf("cold create order=%0.1fms", float64(cold)/float64(time.Millisecond))
	latencyRequireFast(t, "cold create", cold)

	hot := make([]time.Duration, 0, 10)
	for i := range 10 {
		out := fmt.Sprintf("latency-hot-%02d", i)
		var d time.Duration
		if i%2 == 0 {
			_, d = latencyCreateMAPI(t, f, out)
		} else {
			_, d = latencyCreateREST(t, f, out)
		}
		hot = append(hot, d)
	}
	_, _, hotP99 := latencyLogPercentiles(t, "hot create", hot)
	latencyRequireFast(t, "hot create P99", hotP99)
	t.Logf("upstream calls channels=%d goodsInfo=%d goodsPrice=%d order=%d checkoutQR=%d",
		f.upstreams[0].countOf("/Shop/getUserChannel"),
		f.upstreams[0].countOf("/Shop/goodsInfo"),
		f.upstreams[0].countOf("/Shop/getGoodsPrice"),
		f.upstreams[0].countOf("/Pay/order"),
		f.upstreams[0].countOf("checkoutQR"))
}

func TestLatencyPaidToCreditAndCallback(t *testing.T) {
	f := newLatencyFixture(t, false)
	created, _ := latencyCreateMAPI(t, f, "latency-paid")
	o := latencyOrder(t, f, "latency-paid")
	start := time.Now()
	f.upstreams[0].markPaid()

	processDone := make(chan struct{})
	go func() {
		defer close(processDone)
		for range 2 {
			current, err := f.g.order("trade=$1", o.Trade)
			if err != nil {
				return
			}
			_ = f.g.process(context.Background(), current)
		}
	}()

	var queryLatencies []time.Duration
	var queryMu sync.Mutex
	waitPaid := func(check func() bool) {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if check() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("timed out waiting for paid state")
	}
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		waitPaid(func() bool {
			body, _ := latencyQueryMAPI(t, f, o.Out)
			if status, ok := body["status"].(float64); ok && status == 1 {
				queryMu.Lock()
				queryLatencies = append(queryLatencies, time.Since(start))
				queryMu.Unlock()
				return true
			}
			return false
		})
	}()
	go func() {
		defer wg.Done()
		waitPaid(func() bool {
			body, _ := latencyGetCheckout(t, f, o.Token)
			if body["state"] == "paid" {
				queryMu.Lock()
				queryLatencies = append(queryLatencies, time.Since(start))
				queryMu.Unlock()
				return true
			}
			return false
		})
	}()
	go func() {
		defer wg.Done()
		waitPaid(func() bool {
			body, _ := latencyGetREST(t, f, created["trade_no"].(string))
			if body["state"] == "paid" {
				queryMu.Lock()
				queryLatencies = append(queryLatencies, time.Since(start))
				queryMu.Unlock()
				return true
			}
			return false
		})
	}()
	wg.Wait()
	<-processDone
	callbackDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(callbackDeadline) && f.callback.count(o.Trade) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	event, ok := f.callback.first(o.Trade)
	require.True(t, ok, "merchant callback was not received")
	require.Equal(t, 1, f.callback.count(o.Trade), "duplicate callback")
	require.Equal(t, "TRADE_SUCCESS", event.query.Get("trade_status"))
	callbackParams := fields{}
	for key, values := range event.query {
		callbackParams[key] = values[0]
	}
	require.Equal(t, event.query.Get("sign"), sign(callbackParams, f.key))

	p50, p95, p99 := latencyLogPercentiles(t, "paid query endpoints", queryLatencies)
	latencyRequireFast(t, "paid query P99", p99)
	callbackLatency := event.at.Sub(start)
	t.Logf("upstream paid to callback=%.1fms", float64(callbackLatency)/float64(time.Millisecond))
	latencyRequireFast(t, "paid to callback", callbackLatency)
	_ = p50
	_ = p95
}

func TestLatencyMultiShopFailover(t *testing.T) {
	f := newLatencyFixture(t, true, false)
	// The production SQLite schema relies on the database's foreign-key
	// enforcement for cleanup after a disabled-channel rollback. Keep this
	// failover measurement focused on routing by using an unowned merchant.
	_, err := f.db.Exec("DELETE FROM cloud_resources WHERE kind IN ('merchants','shops')")
	require.NoError(t, err)
	start := time.Now()
	body, _ := latencyCreateMAPI(t, f, "latency-failover")
	require.Equal(t, float64(1), body["code"])
	latency := time.Since(start)
	latencyRequireFast(t, "failover create", latency)
	require.Equal(t, 1, f.upstreams[0].countOf("/Pay/order"), "first shop was not attempted")
	require.Equal(t, 1, f.upstreams[1].countOf("/Pay/order"), "second shop was not attempted")
	t.Logf("shop 1 disabled -> shop 2 success=%.1fms", float64(latency)/float64(time.Millisecond))
	t.Logf("shop 1 calls order=%d, shop 2 calls order=%d", f.upstreams[0].countOf("/Pay/order"), f.upstreams[1].countOf("/Pay/order"))
}

func TestLatencyConcurrentOrdersAndPolls(t *testing.T) {
	f := newLatencyFixture(t, false)
	const concurrency = 20
	type createdOrder struct {
		trade string
		out   string
		token string
	}
	created := make(chan createdOrder, concurrency)
	var createWG sync.WaitGroup
	createWG.Add(concurrency)
	for i := range concurrency {
		go func(i int) {
			defer createWG.Done()
			out := fmt.Sprintf("latency-concurrent-%02d", i)
			body, _ := latencyCreateREST(t, f, out)
			trade, _ := body["trade_no"].(string)
			if trade == "" {
				t.Errorf("concurrent create %s response=%v", out, body)
				return
			}
			created <- createdOrder{trade: trade, out: out, token: ""}
		}(i)
	}
	createWG.Wait()
	close(created)
	orders := make([]createdOrder, 0, concurrency)
	for item := range created {
		o := latencyOrder(t, f, item.out)
		item.token = o.Token
		item.trade = o.Trade
		orders = append(orders, item)
	}
	require.Len(t, orders, concurrency)
	f.upstreams[0].markPaid()
	now := time.Now().Unix()
	_, err := f.db.Exec("UPDATE orders SET due=$1 WHERE trade IN (SELECT trade FROM orders WHERE pid=$2)", now, f.merchant.PID)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go f.g.run(ctx)

	var pollWG sync.WaitGroup
	pollWG.Add(concurrency)
	for _, item := range orders {
		item := item
		go func() {
			defer pollWG.Done()
			deadline := time.Now().Add(8 * time.Second)
			for time.Now().Before(deadline) {
				body, _ := latencyGetREST(t, f, item.trade)
				if body["state"] == "paid" {
					return
				}
				time.Sleep(15 * time.Millisecond)
			}
			t.Errorf("timed out polling %s", item.trade)
		}()
	}
	pollWG.Wait()

	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		allDelivered := true
		for _, item := range orders {
			if f.callback.count(item.trade) != 1 {
				allDelivered = false
				break
			}
		}
		if allDelivered {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	for _, item := range orders {
		require.Equal(t, 1, f.callback.count(item.trade), "duplicate or missing callback for %s", item.trade)
		event, ok := f.callback.first(item.trade)
		require.True(t, ok)
		params := fields{}
		for key, values := range event.query {
			params[key] = values[0]
		}
		require.Equal(t, event.query.Get("sign"), sign(params, f.key))
		o := latencyOrder(t, f, item.out)
		require.Equal(t, "paid", o.State)
		require.Equal(t, int64(1060), fen(o.Pay))
	}
	var pending int
	require.NoError(t, f.db.QueryRow("SELECT COUNT(*) FROM cloud_meter WHERE uid=(SELECT uid FROM cloud_resources WHERE kind='merchants' AND id=$1) AND paid=0", f.merchant.PID).Scan(&pending))
	require.Zero(t, pending, "paid orders left as quota reservations")
	var paid int
	require.NoError(t, f.db.QueryRow("SELECT COUNT(*) FROM cloud_meter WHERE uid=(SELECT uid FROM cloud_resources WHERE kind='merchants' AND id=$1) AND paid>0", f.merchant.PID).Scan(&paid))
	require.Equal(t, concurrency, paid)
	t.Logf("20 concurrent create/poll/worker flows completed with %d paid meters and one callback per trade", paid)
}
