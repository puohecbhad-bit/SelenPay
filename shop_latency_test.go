package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	sz "selenpay/internal/shuzifaclient"
)

func latencyTestClient(t *testing.T, server *httptest.Server) *sz.Client {
	t.Helper()
	client, err := sz.NewClient(sz.Config{BaseURL: server.URL, Token: "token", HTTPClient: server.Client()})
	require.NoError(t, err)
	return client
}

func latencyTestMetadata() metadata {
	return metadata{
		channels:  []sz.Channel{{ID: "4", Code: "WeixinNative", Status: sz.NullableInt{Value: 1, Set: true}}},
		goods:     sz.GoodsInfo{GoodsKey: "goods", Extend: sz.GoodsExtend{StockCount: sz.NullableInt{Value: 100, Set: true}}},
		unit:      100,
		unitBase:  100,
		unitTotal: 100,
	}
}

func latencyTestShop(base string) Shop {
	return Shop{ID: "latency-shop", Base: base, Token: "token", Goods: "goods", Channel: "4", Rate: "0", Minimum: "0.00", Enabled: true}
}

func TestShopFetchRunsUpstreamCallsInParallel(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		switch r.URL.Path {
		case "/Shop/getUserChannel":
			respond(w, 200, result{"code": 1, "data": []result{{"id": 4, "code": "WeixinNative", "status": 1}}})
		case "/Shop/goodsInfo":
			respond(w, 200, result{"code": 1, "data": result{"goods_key": "goods", "extend": result{"stock_count": 100}}})
		case "/Shop/getGoodsPrice":
			respond(w, 200, result{"code": 1, "data": result{"original_amount": "1.00", "total_amount": "1.00"}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	a := &adapter{client: latencyTestClient(t, server)}
	started := time.Now()
	_, err := a.fetch(context.Background(), latencyTestShop(server.URL))
	require.NoError(t, err)
	require.Less(t, time.Since(started), 250*time.Millisecond)
}

func TestShopMetadataSWRReturnsStaleAndRefreshesOnce(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		time.Sleep(80 * time.Millisecond)
		switch r.URL.Path {
		case "/Shop/getUserChannel":
			respond(w, 200, result{"code": 1, "data": []result{{"id": 4, "code": "WeixinNative", "status": 1}}})
		case "/Shop/goodsInfo":
			respond(w, 200, result{"code": 1, "data": result{"goods_key": "goods", "extend": result{"stock_count": 100}}})
		case "/Shop/getGoodsPrice":
			respond(w, 200, result{"code": 1, "data": result{"original_amount": "1.00", "total_amount": "1.00"}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	a := &adapter{client: latencyTestClient(t, server), info: latencyTestMetadata(), refresh: time.Now().Add(-time.Second)}
	started := time.Now()
	m, err := a.metadata(context.Background(), latencyTestShop(server.URL), false)
	require.NoError(t, err)
	require.Equal(t, int64(100), m.unit)
	require.Less(t, time.Since(started), 40*time.Millisecond)

	deadline := time.Now().Add(2 * time.Second)
	for calls.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	require.EqualValues(t, 3, calls.Load())
}

func TestShopQuoteCacheAndDisabledChannelInvalidation(t *testing.T) {
	var prices atomic.Int32
	var disabled atomic.Bool
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Shop/getGoodsPrice":
			prices.Add(1)
			respond(w, 200, result{"code": 1, "data": result{"original_amount": "2.00", "total_amount": "2.00"}})
		case "/Pay/order":
			if disabled.Load() {
				respond(w, 200, result{"code": 0, "msg": "该商户未启用此支付渠道"})
				return
			}
			respond(w, 200, result{"code": 1, "data": result{"trade_no": "upstream", "total_amount": "2.00", "payurl": server.URL + "/pay"}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	s := latencyTestShop(server.URL)
	a := &adapter{client: latencyTestClient(t, server), info: latencyTestMetadata(), refresh: time.Now().Add(time.Minute)}
	_, _, total, err := a.quote(context.Background(), s, 200)
	require.NoError(t, err)
	require.EqualValues(t, 200, total)
	_, _, _, err = a.quote(context.Background(), s, 200)
	require.NoError(t, err)
	require.EqualValues(t, 1, prices.Load())

	db, err := openDB(":memory:")
	require.NoError(t, err)
	defer db.Close()
	g := &Gateway{db: db}
	o := Order{Summary: Summary{Trade: "disabled-trade", PID: "pid", Out: "out", Money: "2.00", Type: "wxpay"}}
	insertLatencyOrder(t, db, o)
	disabled.Store(true)
	_, err = g.submitQuote(context.Background(), o, s, a, 2, "WeixinNative", 200)
	require.ErrorIs(t, err, errDisabledChannel)
	_, ok := a.cachedQuote(quoteCacheKey(2, s))
	require.False(t, ok)
	a.mu.Lock()
	require.True(t, a.refresh.IsZero())
	a.mu.Unlock()
}

func insertLatencyOrder(t *testing.T, db *sql.DB, o Order) {
	t.Helper()
	if o.Created == 0 {
		o.Created = time.Now().Unix()
	}
	_, err := db.Exec(`INSERT INTO orders(trade,pid,merchant_ref,token,created,shop,reserved,due,data,revision)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,0)`, o.Trade, o.PID, o.Out, "token-"+o.Trade, o.Created, "shop", 0, 0, encode(o))
	require.NoError(t, err)
}

func TestShopCooldownFastFailover(t *testing.T) {
	var firstHits atomic.Int32
	var upstream atomic.Int32
	first := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		firstHits.Add(1)
		time.Sleep(3 * time.Second)
		http.Error(w, "slow shop", http.StatusBadGateway)
	}))
	defer first.Close()
	var second *httptest.Server
	second = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Shop/getUserChannel":
			respond(w, 200, result{"code": 1, "data": []result{{"id": 4, "code": "WeixinNative", "status": 1}}})
		case "/Shop/goodsInfo":
			respond(w, 200, result{"code": 1, "data": result{"goods_key": "goods", "extend": result{"stock_count": 100}}})
		case "/Shop/getGoodsPrice":
			respond(w, 200, result{"code": 1, "data": result{"original_amount": "1.00", "total_amount": "1.00"}})
		case "/Pay/order":
			respond(w, 200, result{"code": 1, "data": result{"trade_no": fmt.Sprintf("upstream-%d", upstream.Add(1)), "total_amount": "1.00", "payurl": second.URL + "/pay"}})
		case "/pay":
			fmt.Fprint(w, `<img src="/payApi/common/generateQrcode.html?str=weixin%253A%252F%252Fwxpay%252Ffast">`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer second.Close()
	db, err := openDB(":memory:")
	require.NoError(t, err)
	defer db.Close()
	g := &Gateway{db: db}
	merchant, ok := g.merchant(Merchant{Name: "latency", Domains: []string{"merchant.test"}, Methods: []string{"wxpay"}, Enabled: true})
	require.True(t, ok)
	one := latencyTestShop(first.URL)
	one.ID = "cooldown-one-" + fmt.Sprint(time.Now().UnixNano())
	two := latencyTestShop(second.URL)
	two.ID = "healthy-two-" + fmt.Sprint(time.Now().UnixNano())
	require.True(t, storeConfig(db, "shops", one.ID, one, ""))
	require.True(t, storeConfig(db, "shops", two.ID, two, ""))
	g.adapters.Store(struct{ base, token, goods, channel string }{one.Base, one.Token, one.Goods, one.Channel}, &adapter{client: latencyTestClient(t, first)})
	g.adapters.Store(struct{ base, token, goods, channel string }{two.Base, two.Token, two.Goods, two.Channel}, &adapter{client: latencyTestClient(t, second)})
	makeOrder := func(suffix string) Order {
		return Order{
			app:         &merchant,
			appSnapshot: encode(merchant),
			Token:       "token-" + suffix,
			Summary:     Summary{Trade: "trade-" + suffix, PID: merchant.PID, Out: "out-" + suffix, Name: "test", Type: "wxpay", Money: "1.00", Created: time.Now().Unix()},
		}
	}
	started := time.Now()
	created, err := g.create(context.Background(), makeOrder("first"))
	require.NoError(t, err)
	require.Equal(t, two.ID, created.Shop)
	require.Less(t, time.Since(started), 4*time.Second)
	firstCount := firstHits.Load()

	created, err = g.create(context.Background(), makeOrder("second"))
	require.NoError(t, err)
	require.Equal(t, two.ID, created.Shop)
	require.Equal(t, firstCount, firstHits.Load())
}

func TestShopSlowCheckoutQRBackfillsInBackground(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Pay/order":
			respond(w, 200, result{"code": 1, "data": result{"trade_no": "upstream", "total_amount": "10.00", "payurl": server.URL + "/pay"}})
		case "/pay":
			time.Sleep(1600 * time.Millisecond)
			fmt.Fprint(w, `<img src="/payApi/common/generateQrcode.html?str=weixin%253A%252F%252Fwxpay%252Fbackground">`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	db, err := openDB(":memory:")
	require.NoError(t, err)
	defer db.Close()
	g := &Gateway{db: db}
	s := latencyTestShop(server.URL)
	a := &adapter{client: latencyTestClient(t, server)}
	o := Order{Token: "qr-token", Base: s.Base, Summary: Summary{Trade: "qr-trade", PID: "pid", Out: "qr-out", Money: "10.00", Type: "wxpay", Shop: s.ID, Created: time.Now().Unix()}}
	insertLatencyOrder(t, db, o)
	started := time.Now()
	created, err := g.submitQuote(context.Background(), o, s, a, 1, "WeixinNative", 1000)
	require.NoError(t, err)
	require.Equal(t, "pending", created.State)
	require.Empty(t, created.QR)
	require.Less(t, time.Since(started), 1800*time.Millisecond)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		stored, readErr := g.order("trade=$1", o.Trade)
		if readErr == nil && stored.QR == "weixin://wxpay/background" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	stored, err := g.order("trade=$1", o.Trade)
	require.NoError(t, err)
	require.Equal(t, "weixin://wxpay/background", stored.QR)
}
