package main

import (
	"context"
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

func confirmLatencyOrder(t *testing.T, f *fixture, notifyURL string) Order {
	t.Helper()
	now := time.Now().Unix()
	o := Order{
		Summary: Summary{
			PID: f.merchant.PID, Trade: "latency-" + secret(10), Out: "out-" + secret(10),
			Upstream: "upstream-latency", Shop: f.shop.ID, Name: "latency", Type: "wxpay",
			Money: "10.00", Pay: "10.60", State: "pending", Notify: "waiting", Created: now,
		},
		Token: secret(18), Base: f.shop.Base, Checkout: f.shop.Base + "/pay",
		NotifyURL: notifyURL, ReturnURL: "https://merchant.test/return", Param: "latency", Confirmed: "10.60",
	}
	_, err := f.g.db.Exec(`INSERT INTO orders(trade,pid,merchant_ref,token,created,shop,reserved,due,revision,data)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,0,$9)`, o.Trade, o.PID, o.Out, o.Token, o.Created, o.Shop, fen(o.Pay), now, encode(o))
	require.NoError(t, err)
	return o
}

func confirmLatencyCallback(t *testing.T, f *fixture, status int) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	count := new(atomic.Int32)
	receiver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if status != http.StatusOK {
			http.Error(w, "retry", status)
			return
		}
		_, _ = w.Write([]byte("success"))
	}))
	f.g.callbacks = receiver.Client()
	m := f.merchant
	m.Domains = append(m.Domains, strings.TrimPrefix(receiver.URL, "https://"))
	_, err := f.g.db.Exec("UPDATE merchants SET data=$1 WHERE id=$2", encode(m), m.PID)
	require.NoError(t, err)
	return receiver, count
}

func markUpstreamResult(f *fixture, paid bool) {
	if paid {
		f.query.Store(result{"trade_no": "upstream-latency", "total_amount": "10.60"})
	} else {
		f.query.Store(result{"trade_no": "upstream-latency"})
	}
}

func waitForCount(t *testing.T, count *atomic.Int32, want int32) {
	t.Helper()
	require.Eventually(t, func() bool { return count.Load() >= want }, time.Second, 5*time.Millisecond)
}

func TestLatencyConfirmAllReadEntrypoints(t *testing.T) {
	for _, tc := range []struct {
		name string
		call func(*fixture, Order) *httptest.ResponseRecorder
		paid func(*httptest.ResponseRecorder) bool
	}{
		{name: "epay order", call: func(f *fixture, o Order) *httptest.ResponseRecorder {
			v := url.Values{"act": {"order"}, "pid": {f.merchant.PID}, "out_trade_no": {o.Out}, "key": {f.merchant.Key}}
			req := httptest.NewRequest(http.MethodGet, "/api.php?"+v.Encode(), nil)
			w := httptest.NewRecorder()
			f.g.handler().ServeHTTP(w, req)
			return w
		}, paid: func(w *httptest.ResponseRecorder) bool { return strings.Contains(w.Body.String(), `"status":1`) }},
		{name: "checkout", call: func(f *fixture, o Order) *httptest.ResponseRecorder {
			w := httptest.NewRecorder()
			f.g.handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/checkout/"+o.Token, nil))
			return w
		}, paid: func(w *httptest.ResponseRecorder) bool { return strings.Contains(w.Body.String(), `"state":"paid"`) }},
		{name: "rest payment", call: func(f *fixture, o Order) *httptest.ResponseRecorder {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/payments/"+o.Trade, nil)
			req.Header.Set("Authorization", "Bearer "+f.merchant.PID+":"+f.merchant.Key)
			w := httptest.NewRecorder()
			f.g.handler().ServeHTTP(w, req)
			return w
		}, paid: func(w *httptest.ResponseRecorder) bool { return strings.Contains(w.Body.String(), `"state":"paid"`) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			receiver, callbacks := confirmLatencyCallback(t, f, http.StatusOK)
			defer receiver.Close()
			o := confirmLatencyOrder(t, f, receiver.URL+"/notify")
			markUpstreamResult(f, true)
			started := time.Now()
			w := tc.call(f, o)
			require.Less(t, time.Since(started), 300*time.Millisecond)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.True(t, tc.paid(w), w.Body.String())
			waitForCount(t, callbacks, 1)
			saved, err := f.g.order("trade=$1", o.Trade)
			require.NoError(t, err)
			require.Equal(t, "paid", saved.State)
		})
	}
}

type countingRoundTripper struct {
	base    http.RoundTripper
	queries atomic.Int32
	started chan struct{}
	release chan struct{}
}

func (r *countingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Path == "/Pay/query" {
		r.queries.Add(1)
		if r.started != nil {
			select {
			case <-r.started:
			default:
				close(r.started)
			}
		}
		if r.release != nil {
			select {
			case <-r.release:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
		}
	}
	return r.base.RoundTrip(req)
}

func useLatencyTransport(t *testing.T, f *fixture, baseURL string, transport *countingRoundTripper) {
	t.Helper()
	a, err := f.g.adapter(Shop{Base: baseURL})
	require.NoError(t, err)
	client, err := sz.NewClient(sz.Config{BaseURL: baseURL, HTTPClient: &http.Client{Transport: transport}})
	require.NoError(t, err)
	a.client = client
}

func TestLatencyConfirmSingleflightAndCooldown(t *testing.T) {
	f := setup(t)
	o := confirmLatencyOrder(t, f, "https://merchant.test/notify")
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respond(w, http.StatusOK, result{"code": 0, "data": result{"trade_no": o.Upstream}})
	}))
	defer upstream.Close()
	o.Base = upstream.URL
	transport := &countingRoundTripper{base: upstream.Client().Transport, started: make(chan struct{}), release: make(chan struct{})}
	useLatencyTransport(t, f, o.Base, transport)

	results := make(chan Order, 10)
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- f.g.refreshOrder(context.Background(), o)
		}()
	}
	select {
	case <-transport.started:
	case <-time.After(time.Second):
		t.Fatal("upstream query did not start")
	}
	close(transport.release)
	wg.Wait()
	close(results)
	require.EqualValues(t, 1, transport.queries.Load())
	for range results {
	}
	f.g.refreshOrder(context.Background(), o)
	require.EqualValues(t, 1, transport.queries.Load())
	time.Sleep(liveConfirmCooldown + 20*time.Millisecond)
	f.g.refreshOrder(context.Background(), o)
	require.EqualValues(t, 2, transport.queries.Load())
}

func TestLatencyConfirmSlowUpstreamDegrades(t *testing.T) {
	f := setup(t)
	o := confirmLatencyOrder(t, f, "https://merchant.test/notify")
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
		respond(w, http.StatusOK, result{"code": 0, "data": result{"trade_no": o.Upstream}})
	}))
	defer upstream.Close()
	o.Base = upstream.URL
	useLatencyTransport(t, f, o.Base, &countingRoundTripper{base: upstream.Client().Transport})
	started := time.Now()
	got := f.g.refreshOrder(context.Background(), o)
	elapsed := time.Since(started)
	require.GreaterOrEqual(t, elapsed, 1400*time.Millisecond)
	require.Less(t, elapsed, 1900*time.Millisecond)
	require.Equal(t, "pending", got.State)
	saved, err := f.g.order("trade=$1", o.Trade)
	require.NoError(t, err)
	require.Equal(t, "pending", saved.State)
}

func TestLatencyConfirmWorkerImmediateCallbackAndNoDuplicate(t *testing.T) {
	f := setup(t)
	receiver, callbacks := confirmLatencyCallback(t, f, http.StatusOK)
	defer receiver.Close()
	o := confirmLatencyOrder(t, f, receiver.URL+"/notify")
	markUpstreamResult(f, true)
	require.NoError(t, f.g.process(context.Background(), o))
	waitForCount(t, callbacks, 1)
	saved, err := f.g.order("trade=$1", o.Trade)
	require.NoError(t, err)
	require.Equal(t, "paid", saved.State)
	require.Equal(t, "success", saved.Notify)

	f2 := setup(t)
	receiver2, callbacks2 := confirmLatencyCallback(t, f2, http.StatusOK)
	defer receiver2.Close()
	o2 := confirmLatencyOrder(t, f2, receiver2.URL+"/notify")
	markUpstreamResult(f2, true)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_ = f2.g.process(context.Background(), o2)
	}()
	go func() {
		defer wg.Done()
		_ = f2.g.refreshOrder(context.Background(), o2)
	}()
	wg.Wait()
	waitForCount(t, callbacks2, 1)
	time.Sleep(30 * time.Millisecond)
	require.EqualValues(t, 1, callbacks2.Load())
}

func TestLatencyConfirmBackoffs(t *testing.T) {
	f := setup(t)
	o := confirmLatencyOrder(t, f, "https://merchant.test/notify")
	f.query.Store(result{"trade_no": "foreign"})
	require.Error(t, f.g.process(context.Background(), o))
	saved, err := f.g.order("trade=$1", o.Trade)
	require.NoError(t, err)
	require.GreaterOrEqual(t, saved.Due-time.Now().Unix(), int64(2))
	require.LessOrEqual(t, saved.Due-time.Now().Unix(), int64(4))

	receiver, _ := confirmLatencyCallback(t, f, http.StatusBadGateway)
	defer receiver.Close()
	saved.State = "paid"
	saved.Notify = "waiting"
	saved.Due = time.Now().Unix()
	require.NoError(t, f.g.save(&saved))
	require.Error(t, f.g.process(context.Background(), saved))
	saved, err = f.g.order("trade=$1", o.Trade)
	require.NoError(t, err)
	require.Equal(t, "retry", saved.Notify)
	require.GreaterOrEqual(t, saved.Due-time.Now().Unix(), int64(1))
	require.LessOrEqual(t, saved.Due-time.Now().Unix(), int64(3))
}
