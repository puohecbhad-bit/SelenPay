// SPDX-License-Identifier: LicenseRef-SelenPay-Community-1.0
// Adapted from the iroha-new-api Shuzifa overlay.

package shuzifa_test

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"selenpay/internal/shuzifaclient"
)

type capturedRequest struct {
	path        string
	method      string
	contentType string
	body        map[string]any
}

// failingResponseBody returns a caller-supplied reader error whose text may
// contain credentials or upstream trailer content.
type failingResponseBody struct {
	err error
}

func newTestClient(t *testing.T, cfg shuzifa.Config) *shuzifa.Client {
	t.Helper()
	client, err := shuzifa.NewClient(cfg)
	require.NoError(t, err)
	return client
}

// TestNewClientRejectsInvalidProxy keeps a configured egress from silently
// falling back to a direct connection, and keeps credentials out of the error.
func TestNewClientRejectsInvalidProxy(t *testing.T) {
	client, err := shuzifa.NewClient(shuzifa.Config{
		BaseURL:  "https://shop.test",
		ProxyURL: "http://user:supersecret@[::1",
	})
	require.Nil(t, client)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "supersecret")
}

func newMockServer(t *testing.T, response string, captured *capturedRequest) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if captured != nil {
			*captured = capturedRequest{
				path:        r.URL.Path,
				method:      r.Method,
				contentType: r.Header.Get("Content-Type"),
				body:        body,
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(response))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestGetGoodsPriceSendsJSONAndParsesStringAmount(t *testing.T) {
	captured := &capturedRequest{}
	server := newMockServer(t,
		`{"code":1,"msg":"ok","data":{"original_amount":"2.00","total_amount":"1.50"}}`, captured)

	client := newTestClient(t, shuzifa.Config{BaseURL: server.URL, Token: "secret-token"})
	price, err := client.GetGoodsPrice(context.Background(), "fybzy9", 1, "channel-1")
	require.NoError(t, err)

	assert.Equal(t, 2.0, price.OriginalAmount.Float64())
	assert.Equal(t, 1.5, price.TotalAmount.Float64())
	assert.Equal(t, "/Shop/getGoodsPrice", captured.path)
	assert.Equal(t, http.MethodPost, captured.method)
	assert.True(t, strings.HasPrefix(captured.contentType, "application/json"))
	assert.Equal(t, "fybzy9", captured.body["goods_key"])
	assert.Equal(t, "channel-1", captured.body["channel_id"])
	assert.Equal(t, float64(1), captured.body["quantity"])
	assert.Equal(t, "", captured.body["coupon_code"])
}

func TestCreateOrderReportsFreeOrder(t *testing.T) {
	server := newMockServer(t,
		`{"code":1,"msg":"ok","data":{"trade_no":"SZ-FREE","total_amount":"0","payurl":""}}`, nil)

	client := newTestClient(t, shuzifa.Config{BaseURL: server.URL, Token: "secret-token"})
	order, err := client.CreateOrder(context.Background(), shuzifa.OrderRequest{
		GoodsKey:  "fybzy9",
		Quantity:  1,
		ChannelId: "channel-1",
		Contact:   "buyer@example.com",
	})
	require.NoError(t, err)

	assert.Equal(t, "SZ-FREE", order.TradeNo)
	assert.Equal(t, 0.0, order.TotalAmount.Float64())
	assert.Empty(t, order.PayUrl)
}

func TestAmountDecodingHandlesOverflowAndTrailingZeros(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		valid bool
		want  float64
	}{
		{raw: `1e309`},
		{raw: `"1e309"`},
		{raw: `"1e2147483647"`},
		{raw: `"1e-2147483648"`},
		{raw: `"0e2147483647"`, valid: true},
		{raw: `"0e-2147483648"`, valid: true},
		{raw: `10.000`, valid: true, want: 10},
		{raw: `"10.000"`, valid: true, want: 10},
		{raw: `1.2300`, valid: true, want: 1.23},
		{raw: `"1.2300"`, valid: true, want: 1.23},
		{raw: `1.001`},
		{raw: `"1.001"`},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			var amount shuzifa.Amount
			var err error
			require.NotPanics(t, func() { err = json.Unmarshal([]byte(tc.raw), &amount) })
			if !tc.valid {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, amount.Float64())
			if tc.want == 0 {
				require.Equal(t, shuzifa.Amount("0"), amount, "zero exponents must not reach downstream decimal rescaling")
			}
		})
	}
}

// TestCheckoutAmountsRejectLossyConversion covers both price observations that
// protect the frozen charge, including amounts rounded to valid fen by float64.
func TestCheckoutAmountsRejectLossyConversion(t *testing.T) {
	for _, raw := range []string{`"10.0000000000000001"`, `10.0000000000000001`, `"9007199254740993"`, `1e309`, `"1e309"`} {
		t.Run(raw, func(t *testing.T) {
			server := newMockServer(t, `{"code":1,"data":{"trade_no":"SZ-1","total_amount":`+raw+`}}`, nil)
			client := newTestClient(t, shuzifa.Config{BaseURL: server.URL})
			_, err := client.GetGoodsPrice(context.Background(), "fixture-goods", 10, "4")
			require.Error(t, err, "quotes must not round upstream money into the expected total")
			_, err = client.CreateOrder(context.Background(), shuzifa.OrderRequest{GoodsKey: "fixture-goods", Quantity: 10, ChannelId: "4"})
			require.Error(t, err, "checkout confirmation must preserve the upstream total exactly")
			_, err = client.QueryPay(context.Background(), "SZ-1")
			require.Error(t, err, "paid queries must reject unrepresentable upstream amounts")
		})
	}
}

func TestAPIErrorDoesNotLeakToken(t *testing.T) {
	token := strings.Join([]string{"test", "only", "credential"}, "+/")
	for _, tc := range []struct{ name, message string }{
		{"literal token", "商品已售罄 " + token},
		{"URL encoded token", "upstream rejected " + url.QueryEscape(token)},
		{"payment signature", "upstream failure sign=private-payment-signature"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := newMockServer(t, `{"code":0,"msg":"`+tc.message+`","data":null}`, nil)
			client := newTestClient(t, shuzifa.Config{BaseURL: server.URL, Token: token})
			_, err := client.GetGoodsPrice(context.Background(), "fybzy9", 1, "channel-1")
			require.Error(t, err)

			var apiErr *shuzifa.Error
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, 0, apiErr.Code)
			assert.Equal(t, "/Shop/getGoodsPrice", apiErr.Path)
			assert.EqualError(t, err, "shuzifa: /Shop/getGoodsPrice failed with code 0",
				"upstream messages may contain credentials in arbitrary encodings")
		})
	}
}

func TestAPIRequestsRejectRedirectsAndRedactTransportErrors(t *testing.T) {
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Add(1)
		_, _ = w.Write([]byte(`{"code":1,"data":[]}`))
	}))
	t.Cleanup(target.Close)
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, target.URL+"?token=secret-token", status)
			}))
			t.Cleanup(server.Close)
			client := newTestClient(t, shuzifa.Config{BaseURL: server.URL, Token: "secret-token"})
			_, err := client.GetUserChannels(context.Background())
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "secret-token")
		})
	}
	assert.Zero(t, redirected.Load(), "shop token requests must never reach a redirect target")
	httpClient := &http.Client{Transport: checkoutTransport(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("transport failed: secret-token")
	})}
	client := newTestClient(t, shuzifa.Config{BaseURL: "https://shop.test/?token=secret-token", Token: "secret-token", HTTPClient: httpClient})
	_, err := client.GetUserChannels(context.Background())
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret-token")
	assert.Nil(t, httpClient.CheckRedirect, "constructing the API client must not change a shared HTTP client")
}

func TestAPIRequestsRejectOversizedResponses(t *testing.T) {
	server := newMockServer(t, `{"code":1,"data":[]}`+strings.Repeat(" ", 1<<20)+`secret-token`, nil)
	client := newTestClient(t, shuzifa.Config{BaseURL: server.URL})
	_, err := client.GetUserChannels(context.Background())
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret-token")
}

func (b failingResponseBody) Read([]byte) (int, error) { return 0, b.err }
func (b failingResponseBody) Close() error             { return nil }

// TestAPIReadErrorsUseFixedDiagnostics supplies a body read failure containing
// sensitive text. It requires the fixed public diagnostic without the raw
// reader text.
func TestAPIReadErrorsUseFixedDiagnostics(t *testing.T) {
	httpClient := &http.Client{Transport: checkoutTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       failingResponseBody{err: errors.New("reader trailer secret-token")},
		}, nil
	})}
	client := newTestClient(t, shuzifa.Config{BaseURL: "https://shop.test", Token: "secret-token", HTTPClient: httpClient})
	_, err := client.GetUserChannels(context.Background())
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret-token")
	assert.NotContains(t, err.Error(), "reader trailer")
	assert.EqualError(t, err, "shuzifa: read /Shop/getUserChannel response failed")
}

// TestAPIResponsesTreatIdentityAsUncompressed supplies Content-Encoding:
// identity. It requires the body to decode as ordinary JSON without a wrapper.
func TestAPIResponsesTreatIdentityAsUncompressed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Encoding", "identity")
		_, _ = w.Write([]byte(`{"code":1,"msg":"ok","data":[{"id":"4","name":"wechat","code":"wx","status":1}]}`))
	}))
	t.Cleanup(server.Close)
	client := newTestClient(t, shuzifa.Config{BaseURL: server.URL})
	channels, err := client.GetUserChannels(context.Background())
	require.NoError(t, err)
	require.Len(t, channels, 1)
	assert.Equal(t, "4", channels[0].ID.String())
}

func TestAPIResponsesDecodeZlibAndRawDeflate(t *testing.T) {
	plain := []byte(`{"code":1,"msg":"ok","data":[{"id":"4","name":"wechat","code":"wx","show_name":"WeChat","status":1}]}`)
	storedBlock := func(header []byte, size int) []byte {
		encoded := append(header, plain...)
		encoded = append(encoded, bytes.Repeat([]byte(" "), size-len(plain))...)
		return append(encoded, 1, 0, 0, 255, 255) // Final empty stored block.
	}
	for _, tc := range []struct {
		name   string
		encode func([]byte) []byte
	}{
		{name: "zlib", encode: func(input []byte) []byte {
			var out bytes.Buffer
			writer := zlib.NewWriter(&out)
			_, _ = writer.Write(input)
			_ = writer.Close()
			return out.Bytes()
		}},
		{name: "raw deflate", encode: func(input []byte) []byte {
			var out bytes.Buffer
			writer, err := flate.NewWriter(&out, flate.DefaultCompression)
			require.NoError(t, err)
			_, _ = writer.Write(input)
			_ = writer.Close()
			return out.Bytes()
		}},
		{name: "raw stored block sharing zlib header", encode: func([]byte) []byte {
			// The first bytes satisfy the zlib header check, while the stored
			// block length and complement describe a valid raw stream.
			return storedBlock([]byte{0x08, 0xd7, 0x02, 0x28, 0xfd}, 727)
		}},
		{name: "raw stored block with invalid zlib window", encode: func([]byte) []byte {
			return storedBlock([]byte{0x88, 0x98, 0x00, 0x67, 0xff}, 152)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Encoding", "deflate")
				_, _ = w.Write(tc.encode(plain))
			}))
			t.Cleanup(server.Close)
			client := newTestClient(t, shuzifa.Config{BaseURL: server.URL})
			channels, err := client.GetUserChannels(context.Background())
			require.NoError(t, err)
			require.Len(t, channels, 1)
			assert.Equal(t, "4", channels[0].ID.String())
		})
	}
}

func TestDeflateResponsesRemainBounded(t *testing.T) {
	// maxDecoded and maxEncoded mirror shuzifa.maxResponseBytes and its compressed
	// input allowance. Padding keeps every fixture a complete valid JSON document.
	const (
		maxDecoded = 1 << 20
		maxEncoded = 2 * maxDecoded
	)
	validJSON := func(size int) []byte {
		payload := []byte(`{"code":1,"data":[]}`)
		return append(payload, bytes.Repeat([]byte(" "), size-len(payload))...)
	}

	t.Run("decoded size exceeds limit", func(t *testing.T) {
		payload := validJSON(maxDecoded + 1)
		var buffer bytes.Buffer
		writer := zlib.NewWriter(&buffer)
		_, err := writer.Write(payload)
		require.NoError(t, err)
		require.NoError(t, writer.Close())
		require.Less(t, buffer.Len(), maxEncoded, "fixture must exercise the decoded limit, not the encoded limit")

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Encoding", "deflate")
			_, _ = w.Write(buffer.Bytes())
		}))
		t.Cleanup(server.Close)
		client := newTestClient(t, shuzifa.Config{BaseURL: server.URL})
		_, err = client.GetUserChannels(context.Background())
		require.ErrorIs(t, err, shuzifa.ErrResponseBodyTooLarge)
		assert.Contains(t, err.Error(), "decoded body")
	})

	t.Run("compressed input exceeds limit", func(t *testing.T) {
		payload := validJSON(maxEncoded)
		var buffer bytes.Buffer
		// Stored blocks keep a valid DEFLATE stream while adding container
		// overhead above the compressed-input bound.
		writer, err := flate.NewWriter(&buffer, flate.NoCompression)
		require.NoError(t, err)
		_, err = writer.Write(payload)
		require.NoError(t, err)
		require.NoError(t, writer.Close())
		require.Greater(t, buffer.Len(), maxEncoded, "fixture must exceed the encoded limit")

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Encoding", "deflate")
			_, _ = w.Write(buffer.Bytes())
		}))
		t.Cleanup(server.Close)
		client := newTestClient(t, shuzifa.Config{BaseURL: server.URL})
		_, err = client.GetUserChannels(context.Background())
		require.ErrorIs(t, err, shuzifa.ErrResponseBodyTooLarge)
		assert.Contains(t, err.Error(), "compressed body")
	})
}

func TestQueryPayDistinguishesPaidAndUnpaid(t *testing.T) {
	paidServer := newMockServer(t,
		`{"code":1,"msg":"已支付","data":{"total_amount":1}}`, nil)
	client := newTestClient(t, shuzifa.Config{BaseURL: paidServer.URL})
	result, err := client.QueryPay(context.Background(), "SZ-1")
	require.NoError(t, err)
	assert.True(t, result.Paid)
	assert.True(t, result.HasAmount)
	assert.Equal(t, 1.0, result.Amount)

	unpaidServer := newMockServer(t, `{"code":0,"msg":"未支付","data":null}`, nil)
	client = newTestClient(t, shuzifa.Config{BaseURL: unpaidServer.URL})
	result, err = client.QueryPay(context.Background(), "SZ-2")
	require.NoError(t, err)
	assert.False(t, result.Paid)
	assert.False(t, result.HasAmount)
	assert.Equal(t, "未支付", result.Message)
}

func TestGoodsInfoPurchaseLimits(t *testing.T) {
	testCases := []struct {
		name     string
		response string
		want     shuzifa.PurchaseLimits
	}{
		{
			name:     "string numbers map to minimum and maximum",
			response: `{"code":1,"msg":"ok","data":{"goods_key":"fybzy9","extend":{"stock_count":"8","limit_count":"2"}}}`,
			want:     shuzifa.PurchaseLimits{MinQuantity: 2, MaxQuantity: 8},
		},
		{
			name:     "zero stock is sold out",
			response: `{"code":1,"msg":"ok","data":{"goods_key":"fybzy9","extend":{"stock_count":0,"limit_count":0}}}`,
			want:     shuzifa.PurchaseLimits{MinQuantity: 1, OutOfStock: true},
		},
		{
			name:     "missing fields mean no stock limit",
			response: `{"code":1,"msg":"ok","data":{"goods_key":"fybzy9","extend":{}}}`,
			want:     shuzifa.PurchaseLimits{MinQuantity: 1},
		},
		{
			name:     "negative stock is treated as unlimited",
			response: `{"code":1,"msg":"ok","data":{"goods_key":"fybzy9","extend":{"stock_count":-1}}}`,
			want:     shuzifa.PurchaseLimits{MinQuantity: 1},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			captured := &capturedRequest{}
			server := newMockServer(t, tc.response, captured)
			client := newTestClient(t, shuzifa.Config{BaseURL: server.URL})

			info, err := client.GetGoodsInfo(context.Background(), "fybzy9")
			require.NoError(t, err)
			assert.Equal(t, "/Shop/goodsInfo", captured.path)
			assert.Equal(t, "fybzy9", captured.body["goods_key"])
			assert.Equal(t, tc.want, info.Extend.PurchaseLimits())
		})
	}
}

func TestGoodsInfoRejectsInvalidPurchaseLimits(t *testing.T) {
	for _, value := range []string{`1.5`, `"NaN"`, `"Inf"`, `"9223372036854775808"`} {
		t.Run(value, func(t *testing.T) {
			server := newMockServer(t, `{"code":1,"data":{"extend":{"limit_count":`+value+`}}}`, nil)
			client := newTestClient(t, shuzifa.Config{BaseURL: server.URL})
			_, err := client.GetGoodsInfo(context.Background(), "fybzy9")
			require.Error(t, err)
		})
	}
}
