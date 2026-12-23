// SPDX-License-Identifier: LicenseRef-SelenPay-Community-1.0

package shuzifa

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStandardClientSharesTunedTransportAndIsolatesCheckoutJars(t *testing.T) {
	client, err := NewClient(Config{BaseURL: "http://127.0.0.1:1/shopApi"})
	require.NoError(t, err)

	apiClient, ok := client.http.(*http.Client)
	require.True(t, ok)
	transport, ok := apiClient.Transport.(*http.Transport)
	require.True(t, ok)
	assert.Equal(t, 3*time.Second, transport.TLSHandshakeTimeout)
	assert.Equal(t, 64, transport.MaxIdleConns)
	assert.Equal(t, 16, transport.MaxIdleConnsPerHost)
	assert.Equal(t, 32, transport.MaxConnsPerHost)
	assert.Equal(t, 90*time.Second, transport.IdleConnTimeout)
	assert.True(t, transport.ForceAttemptHTTP2)

	first, err := client.newCheckout()
	require.NoError(t, err)
	second, err := client.newCheckout()
	require.NoError(t, err)
	firstClient := first.(*http.Client)
	secondClient := second.(*http.Client)
	assert.Same(t, transport, firstClient.Transport)
	assert.Same(t, transport, secondClient.Transport)
	assert.NotNil(t, firstClient.Jar)
	assert.NotNil(t, secondClient.Jar)
	assert.NotSame(t, firstClient.Jar, secondClient.Jar)
}

func TestInjectedClientKeepsTransportForCheckout(t *testing.T) {
	transport := &http.Transport{}
	client, err := NewClient(Config{
		BaseURL:    "https://shop.test/shopApi",
		HTTPClient: &http.Client{Transport: transport},
	})
	require.NoError(t, err)

	apiClient := client.http.(*http.Client)
	checkout, err := client.newCheckout()
	require.NoError(t, err)
	assert.Same(t, transport, apiClient.Transport)
	assert.Same(t, transport, checkout.(*http.Client).Transport)
}

func TestAPICheckoutRequestsReuseOneTCPConnection(t *testing.T) {
	const qr = "weixin://wxpay/bizpayurl?pr=connection-reuse"
	qrValue := url.QueryEscape(url.QueryEscape(qr))
	var newConnections atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/shopApi/Pay/query":
			_, _ = w.Write([]byte(`{"code":1,"msg":"ok","data":{"trade_no":"T-1","amount":"1.00"}}`))
		case "/shopApi/Pay/order":
			_, _ = w.Write([]byte(`{"code":1,"msg":"ok","data":{"trade_no":"T-2","total_amount":"1.00","payurl":""}}`))
		case "/pay":
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprintf(w, `<img src="/payApi/common/generateQrcode.html?str=%s">`, qrValue)
		default:
			http.NotFound(w, r)
		}
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			newConnections.Add(1)
		}
	}
	server.StartTLS()
	t.Cleanup(server.Close)

	httpClient := server.Client()
	client, err := NewClient(Config{BaseURL: server.URL + "/shopApi", HTTPClient: httpClient})
	require.NoError(t, err)
	_, err = client.QueryPay(context.Background(), "T-1")
	require.NoError(t, err)
	_, err = client.CreateOrder(context.Background(), OrderRequest{GoodsKey: "goods", Quantity: 1, ChannelId: "wx"})
	require.NoError(t, err)
	content, kind, err := client.CheckoutQR(context.Background(), server.URL+"/pay", "WeixinNative")
	require.NoError(t, err)
	assert.Equal(t, qr, content)
	assert.Equal(t, "wechat", kind)
	assert.Equal(t, int32(1), newConnections.Load())
}

func TestConcurrentCheckoutCallsDoNotShareCookies(t *testing.T) {
	const qrPrefix = "weixin://wxpay/bizpayurl?pr="
	var initialCalls atomic.Int32
	releaseInitial := make(chan struct{})
	var releaseOnce sync.Once

	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		order := r.URL.Query().Get("order")
		switch r.URL.Path {
		case "/pay":
			if _, err := r.Cookie("session"); err == nil {
				http.Error(w, "cookie leaked", http.StatusBadRequest)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "session", Value: order, Path: "/", Secure: true})
			w.Header().Set("Location", "/final?order="+url.QueryEscape(order))
			w.WriteHeader(http.StatusFound)
			if initialCalls.Add(1) == 2 {
				releaseOnce.Do(func() { close(releaseInitial) })
			}
			<-releaseInitial
		case "/final":
			cookie, err := r.Cookie("session")
			if err != nil || cookie.Value != order {
				http.Error(w, "cookie mixed between orders", http.StatusBadRequest)
				return
			}
			value := url.QueryEscape(url.QueryEscape(qrPrefix + order))
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprintf(w, `<img src="/payApi/common/generateQrcode.html?str=%s">`, value)
		default:
			http.NotFound(w, r)
		}
	}))
	server.StartTLS()
	t.Cleanup(server.Close)

	client, err := NewClient(Config{BaseURL: server.URL + "/shopApi", HTTPClient: server.Client()})
	require.NoError(t, err)

	results := make(chan error, 2)
	var wait sync.WaitGroup
	for _, order := range []string{"order-a", "order-b"} {
		order := order
		wait.Add(1)
		go func() {
			defer wait.Done()
			content, kind, err := client.CheckoutQR(context.Background(), server.URL+"/pay?order="+order, "WeixinNative")
			if err == nil && (content != qrPrefix+order || kind != "wechat") {
				err = fmt.Errorf("unexpected checkout result for %s", order)
			}
			results <- err
		}()
	}
	wait.Wait()
	close(results)
	for err := range results {
		require.NoError(t, err)
	}
}

func TestBrowserTimeoutRoundsUpAndCanceledContextReturnsImmediately(t *testing.T) {
	client, err := newBrowserClient(500*time.Millisecond, nil, "")
	require.NoError(t, err)
	assert.GreaterOrEqual(t, client.timeoutSeconds, 1)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.com/", nil)
	require.NoError(t, err)
	started := time.Now()
	resp, err := client.Do(req)
	assert.Nil(t, resp)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Less(t, time.Since(started), 100*time.Millisecond)
}

func TestBrowserTimeoutCeilsFractionalSeconds(t *testing.T) {
	for _, tc := range []struct {
		input time.Duration
		want  int
	}{
		{input: 500 * time.Millisecond, want: 1},
		{input: 1500 * time.Millisecond, want: 2},
		{input: 2 * time.Second, want: 2},
		{input: 0, want: 1},
	} {
		client, err := newBrowserClient(tc.input, nil, "")
		require.NoError(t, err)
		assert.Equal(t, tc.want, client.timeoutSeconds)
	}
}

func TestBrowserDoRejectsAlreadyCanceledBodyAndClosesIt(t *testing.T) {
	client, err := newBrowserClient(time.Second, nil, "")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	body := &trackingReadCloser{}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.com/", body)
	require.NoError(t, err)
	_, err = client.Do(req)
	assert.ErrorIs(t, err, context.Canceled)
	assert.True(t, body.closed)
}

type trackingReadCloser struct {
	closed bool
}

func (b *trackingReadCloser) Read([]byte) (int, error) { return 0, errors.New("unexpected body read") }
func (b *trackingReadCloser) Close() error {
	b.closed = true
	return nil
}
