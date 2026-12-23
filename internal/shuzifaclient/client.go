// SPDX-License-Identifier: LicenseRef-SelenPay-Community-1.0
// Adapted from the iroha-new-api Shuzifa overlay.

package shuzifa

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bogdanfinn/tls-client"
	"github.com/shopspring/decimal"
)

const (
	maxResponseBytes = 1 << 20
	defaultTimeout   = 10 * time.Second
)

var (
	// ErrResponseBodyTooLarge reports a response that exceeds the local decoded or
	// encoded bounds. Its text is fixed, so it is safe to expose to users and logs.
	ErrResponseBodyTooLarge = errors.New("shuzifa: response body too large")

	// errResponseReadFailed replaces reader errors whose text may echo credentials
	// or arbitrary upstream content.
	errResponseReadFailed = errors.New("shuzifa: response read failed")
)

// Amount preserves the upstream decimal text. Payment amounts are money, so
// decoding through float64 would turn values such as 10.0000000000000001 into
// 10 and could make an unverifiable quote look exact.
type Amount string

// Error 表示数字发接口以非成功 code 拒绝了请求。
type Error struct {
	Code    int
	Msg     string
	Path    string
	hasData bool
}

type envelope struct {
	Code *int            `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

type Client struct {
	baseURL     string
	token       string
	http        httpDoer
	newCheckout func() (httpDoer, error)
}

type Config struct {
	BaseURL    string
	Token      string
	HTTPClient *http.Client
	// ProxyURL optionally routes live browser-fingerprint requests through an
	// HTTP or SOCKS proxy. Tests that inject HTTPClient ignore it.
	ProxyURL string
}

type Price struct {
	OriginalAmount Amount `json:"original_amount"`
	TotalAmount    Amount `json:"total_amount"`
}

type Channel struct {
	ID       json.Number `json:"id"`
	Name     string      `json:"name"`
	Code     string      `json:"code"`
	ShowName string      `json:"show_name"`
	Status   NullableInt `json:"status"`
}

// NullableInt 兼容接口返回的数字或字符串整数，并保留字段是否出现。
type NullableInt struct {
	Value int64
	Set   bool
}

// GoodsExtend 是 Shop/goodsInfo 返回的购买约束。
type GoodsExtend struct {
	StockCount NullableInt `json:"stock_count"`
	LimitCount NullableInt `json:"limit_count"`
}

type GoodsInfo struct {
	GoodsKey string      `json:"goods_key"`
	Name     string      `json:"name"`
	Extend   GoodsExtend `json:"extend"`
}

// PurchaseLimits 把 GoodsExtend 归一化为下单前的可购买数量约束。
//
// 语义按数字发前台 JS 确认：
//   - limit_count 是起购数量（前台展示“X 件起购”，并作为数量输入框的下限）。
//   - stock_count 是库存数量（作为数量输入框的上限）；等于 0 时前台展示“缺货”。
//     字段缺失表示不限量。负值没有明确含义，这里按不限量处理。
type PurchaseLimits struct {
	MinQuantity int
	MaxQuantity int // 0 表示没有明确上限
	OutOfStock  bool
}

type OrderRequest struct {
	GoodsKey       string         `json:"goods_key"`
	Quantity       int            `json:"quantity"`
	CouponCode     string         `json:"coupon_code"`
	ChannelId      string         `json:"channel_id"`
	Contact        string         `json:"contact"`
	QueryPassword  string         `json:"query_password"`
	SelectCardsIds []string       `json:"select_cards_ids"`
	Extend         map[string]any `json:"extend"`
}

type Order struct {
	TradeNo     string `json:"trade_no"`
	TotalAmount Amount `json:"total_amount"`
	PayUrl      string `json:"payurl"`
}

// QueryResult 描述一次支付查询。Paid 对应 code == 1；未支付不算错误。
type QueryResult struct {
	Paid       bool
	Code       int
	Message    string
	Amount     float64
	AmountText string
	HasAmount  bool
	TradeNo    string
}

func (e *Error) OrderChannelDisabled() bool {
	return e.Path == "/Pay/order" && e.Code == 0 && !e.hasData &&
		strings.TrimSpace(e.Msg) == "该商户未启用此支付渠道"
}

func (a *Amount) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	if raw == "" || raw == "null" {
		return fmt.Errorf("shuzifa: invalid amount")
	}
	text := raw
	if strings.HasPrefix(raw, `"`) {
		var value string
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			return fmt.Errorf("shuzifa: invalid amount")
		}
		text = strings.TrimSpace(value)
	}
	// Bound the numeric range before decimal rescaling or float reconstruction:
	// extreme upstream exponents must return an error rather than panic or cause
	// an unbounded power-of-ten allocation.
	floatValue, err := strconv.ParseFloat(text, 64)
	if err != nil || floatValue < 0 || math.IsNaN(floatValue) || math.IsInf(floatValue, 0) {
		return fmt.Errorf("shuzifa: invalid amount")
	}
	value, err := decimal.NewFromString(text)
	if err != nil || value.IsNegative() {
		return fmt.Errorf("shuzifa: invalid amount")
	}
	if value.IsZero() {
		// Zero may carry an arbitrary exponent. Canonicalize it so downstream
		// Decimal comparisons cannot rescale that exponent unnecessarily.
		*a = "0"
		return nil
	}
	if floatValue == 0 || !value.Equal(value.Round(2)) || !decimal.NewFromFloat(floatValue).Equal(value) {
		return fmt.Errorf("shuzifa: invalid amount")
	}
	*a = Amount(text)
	return nil
}

func (a Amount) Float64() float64 {
	value, err := strconv.ParseFloat(string(a), 64)
	if err != nil {
		return 0
	}
	return value
}

func (a Amount) Decimal() decimal.Decimal {
	value, err := decimal.NewFromString(string(a))
	if err != nil {
		return decimal.Zero
	}
	return value
}

// SameAmount 按分比较金额，允许两位小数的浮点误差。
func SameAmount(left float64, right float64) bool {
	return left >= 0 && right >= 0 && math.Abs(left-right) < 0.005
}

func (e *Error) Error() string {
	// Upstream text can echo credentials in arbitrary encodings.
	return fmt.Sprintf("shuzifa: %s failed with code %d", e.Path, e.Code)
}

// isLoopbackBaseURL reports local mocks and loopback deployments, which keep
// the standard library client for deterministic response decoding.
func isLoopbackBaseURL(baseURL string) bool {
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	switch strings.ToLower(parsed.Hostname()) {
	case "localhost", "127.0.0.1", "::1":
		return true
	default:
		return false
	}
}

func NewClient(cfg Config) (*Client, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = "https://www.shuzifa.com/shopApi"
	}
	// Tests and other in-process callers can inject a standard client. Live
	// shops use a Chrome-fingerprint client because some WAFs reject Go/curl TLS.
	if cfg.HTTPClient != nil {
		httpClient := *cfg.HTTPClient
		if httpClient.Timeout <= 0 {
			httpClient.Timeout = defaultTimeout
		}
		// API POST bodies can contain the shop token. Never replay them at a redirect target.
		httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		return &Client{
			baseURL: baseURL,
			token:   strings.TrimSpace(cfg.Token),
			http:    &httpClient,
			newCheckout: func() (httpDoer, error) {
				jar, _ := cookiejar.New(nil)
				return &http.Client{
					Transport:     httpClient.Transport,
					Jar:           jar,
					CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
				}, nil
			},
		}, nil
	}
	standardClient := func() *Client {
		transport := &http.Transport{
			DialContext: (&net.Dialer{
				Timeout:   3 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			MaxIdleConns:        64,
			MaxIdleConnsPerHost: 16,
			MaxConnsPerHost:     32,
			IdleConnTimeout:     90 * time.Second,
			TLSHandshakeTimeout: 3 * time.Second,
			ForceAttemptHTTP2:   true,
		}
		httpClient := &http.Client{
			Timeout:       defaultTimeout,
			Transport:     transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		return &Client{
			baseURL: baseURL,
			token:   strings.TrimSpace(cfg.Token),
			http:    httpClient,
			newCheckout: func() (httpDoer, error) {
				jar, err := cookiejar.New(nil)
				if err != nil {
					return nil, err
				}
				return &http.Client{
					Transport:     transport,
					Jar:           jar,
					CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
				}, nil
			},
		}
	}
	// Local mocks and loopback deployments do not need browser TLS.
	if isLoopbackBaseURL(baseURL) {
		return standardClient(), nil
	}
	proxyURL := strings.TrimSpace(cfg.ProxyURL)
	browser, err := newBrowserClient(defaultTimeout, nil, proxyURL)
	if err != nil {
		if proxyURL != "" {
			// Do not include the proxy URL or upstream text: it can carry credentials.
			return nil, errors.New("shuzifa: browser client with proxy initialization failed")
		}
		// A constructor failure without a proxy keeps the standard client as a
		// fallback; requests still surface the shop's decision.
		return standardClient(), nil
	}
	return &Client{
		baseURL: baseURL,
		token:   strings.TrimSpace(cfg.Token),
		http:    browser,
		newCheckout: func() (httpDoer, error) {
			return newBrowserClient(30*time.Second, tls_client.NewCookieJar(), proxyURL)
		},
	}, nil
}

func (c *Client) call(ctx context.Context, path string, payload any) (*envelope, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("shuzifa: encode %s request: %w", path, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("shuzifa: build %s request failed", path)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("shuzifa: request %s failed", path)
	}
	defer func() {
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
	}()

	raw, err := readResponseBody(resp)
	if err != nil {
		// Size-limit causes are constructed locally with fixed text, so only that
		// classification is preserved. Reader and trailer text can echo credentials
		// or arbitrary upstream content, so every other cause is discarded.
		if errors.Is(err, ErrResponseBodyTooLarge) {
			return nil, fmt.Errorf("shuzifa: read %s response failed: %w", path, err)
		}
		return nil, fmt.Errorf("shuzifa: read %s response failed", path)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("shuzifa: %s returned HTTP %d", path, resp.StatusCode)
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("shuzifa: decode %s response failed", path)
	}
	if c.token != "" {
		env.Msg = strings.ReplaceAll(env.Msg, c.token, "[redacted]")
	}
	return &env, nil
}

func readResponseBody(resp *http.Response) ([]byte, error) {
	if resp == nil || resp.Body == nil {
		return nil, fmt.Errorf("missing response body")
	}
	reader := io.Reader(resp.Body)
	var decoder io.Closer
	encoding := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding")))
	switch encoding {
	case "", "identity":
	case "gzip":
		gzipReader, err := gzip.NewReader(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("invalid gzip response")
		}
		reader, decoder = gzipReader, gzipReader
	case "deflate":
		return readDeflateResponseBody(resp.Body)
	default:
		return nil, fmt.Errorf("unsupported content encoding")
	}
	if decoder != nil {
		defer func() { _ = decoder.Close() }()
	}
	return readLimitedResponseBody(reader)
}

// Shop API responses are buffered JSON, so a failed zlib attempt can safely
// retry raw DEFLATE from the beginning. A raw stored block can share a valid
// zlib header; the header alone cannot determine the wire format.
func readDeflateResponseBody(body io.Reader) ([]byte, error) {
	// Bound compressed input too, allowing room for compression overhead.
	encoded, err := io.ReadAll(io.LimitReader(body, 2*maxResponseBytes+1))
	if err != nil {
		return nil, errResponseReadFailed
	}
	if len(encoded) > 2*maxResponseBytes {
		return nil, fmt.Errorf("%w: compressed body exceeds %d bytes", ErrResponseBodyTooLarge, 2*maxResponseBytes)
	}
	if isZlibHeader(encoded) {
		reader, err := zlib.NewReader(bytes.NewReader(encoded))
		if err == nil {
			decoded, readErr := readLimitedResponseBody(reader)
			_ = reader.Close()
			if readErr == nil {
				return decoded, nil
			}
			// A zlib stream that exceeds the decoded bound must not be retried as
			// raw DEFLATE; that would silently reinterpret a valid container.
			if errors.Is(readErr, ErrResponseBodyTooLarge) {
				return nil, readErr
			}
		}
	}
	reader := flate.NewReader(bytes.NewReader(encoded))
	defer func() { _ = reader.Close() }()
	return readLimitedResponseBody(reader)
}

func readLimitedResponseBody(reader io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(reader, maxResponseBytes+1))
	if err != nil {
		return nil, errResponseReadFailed
	}
	if len(raw) > maxResponseBytes {
		return nil, fmt.Errorf("%w: decoded body exceeds %d bytes", ErrResponseBodyTooLarge, maxResponseBytes)
	}
	return raw, nil
}

func isZlibHeader(header []byte) bool {
	if len(header) < 2 || header[0]&0x0f != 8 || header[0]>>4 > 7 {
		return false
	}
	return (int(header[0])<<8|int(header[1]))%31 == 0
}

func (c *Client) post(ctx context.Context, path string, payload any, out any) error {
	env, err := c.call(ctx, path, payload)
	if err != nil {
		return err
	}
	if env.Code == nil {
		return fmt.Errorf("shuzifa: %s response has invalid response code", path)
	}
	if *env.Code != 1 {
		data := strings.TrimSpace(string(env.Data))
		hasData := data != "" && data != "null" && data != "{}" && data != "[]"
		return &Error{Code: *env.Code, Msg: env.Msg, Path: path, hasData: hasData}
	}
	if out == nil {
		return nil
	}
	if len(env.Data) == 0 || string(env.Data) == "null" {
		return fmt.Errorf("shuzifa: %s response has no data", path)
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return fmt.Errorf("shuzifa: decode %s data failed", path)
	}
	return nil
}

func (p *Price) UnmarshalJSON(data []byte) error {
	type price Price
	var value struct {
		price
		TotalAmount *Amount `json:"total_amount"`
	}
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	if value.TotalAmount == nil {
		return fmt.Errorf("shuzifa: price has no total amount")
	}
	*p = Price(value.price)
	p.TotalAmount = *value.TotalAmount
	return nil
}

func (c *Client) GetUserChannels(ctx context.Context) ([]Channel, error) {
	var channels []Channel
	err := c.post(ctx, "/Shop/getUserChannel", map[string]any{"token": c.token}, &channels)
	return channels, err
}

func (n *NullableInt) UnmarshalJSON(data []byte) error {
	text := strings.Trim(strings.TrimSpace(string(data)), `"`)
	if text == "" || text == "null" {
		*n = NullableInt{}
		return nil
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || math.Trunc(value) != value || value >= 1<<63 || value < -1<<63 {
		return fmt.Errorf("shuzifa: invalid integer")
	}
	*n = NullableInt{Value: int64(value), Set: true}
	return nil
}

func (g GoodsExtend) PurchaseLimits() PurchaseLimits {
	limits := PurchaseLimits{MinQuantity: 1}
	if g.LimitCount.Set && g.LimitCount.Value > 1 {
		limits.MinQuantity = int(g.LimitCount.Value)
	}
	if g.StockCount.Set {
		switch {
		case g.StockCount.Value == 0:
			limits.OutOfStock = true
		case g.StockCount.Value > 0:
			limits.MaxQuantity = int(g.StockCount.Value)
		}
	}
	return limits
}

func (c *Client) GetGoodsInfo(ctx context.Context, goodsKey string) (GoodsInfo, error) {
	var info GoodsInfo
	err := c.post(ctx, "/Shop/goodsInfo", map[string]any{"goods_key": goodsKey}, &info)
	return info, err
}

func (c *Client) GetGoodsPrice(ctx context.Context, goodsKey string, quantity int, channelId string) (Price, error) {
	var price Price
	payload := map[string]any{
		"goods_key":   goodsKey,
		"quantity":    quantity,
		"coupon_code": "",
		"channel_id":  channelId,
	}
	err := c.post(ctx, "/Shop/getGoodsPrice", payload, &price)
	return price, err
}

func (o *Order) UnmarshalJSON(data []byte) error {
	type order Order
	var value struct {
		order
		TotalAmount json.RawMessage `json:"total_amount"`
	}
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*o = Order(value.order)
	if len(value.TotalAmount) == 0 || string(value.TotalAmount) == "null" {
		return fmt.Errorf("shuzifa: order has no total amount")
	}
	return json.Unmarshal(value.TotalAmount, &o.TotalAmount)
}

func (c *Client) CreateOrder(ctx context.Context, req OrderRequest) (Order, error) {
	if req.SelectCardsIds == nil {
		req.SelectCardsIds = []string{}
	}
	if req.Extend == nil {
		req.Extend = map[string]any{}
	}
	var order Order
	err := c.post(ctx, "/Pay/order", req, &order)
	return order, err
}

func (c *Client) QueryPay(ctx context.Context, tradeNo string) (QueryResult, error) {
	env, err := c.call(ctx, "/Pay/query", map[string]any{"trade_no": tradeNo})
	if err != nil {
		return QueryResult{}, err
	}
	if env.Code == nil {
		return QueryResult{}, fmt.Errorf("shuzifa: /Pay/query response has invalid response code")
	}
	result := QueryResult{Paid: *env.Code == 1, Code: *env.Code, Message: env.Msg}
	if len(env.Data) > 0 && string(env.Data) != "null" {
		var identity struct {
			TradeNo string `json:"trade_no"`
		}
		if err := json.Unmarshal(env.Data, &identity); err != nil {
			return QueryResult{}, fmt.Errorf("shuzifa: invalid query identity")
		}
		result.TradeNo = identity.TradeNo
	}
	amount, amountText, ok, err := amountFromData(env.Data)
	if err != nil {
		return QueryResult{}, err
	}
	if ok {
		result.Amount = amount
		result.AmountText = amountText
		result.HasAmount = true
	}
	return result, nil
}

func amountFromData(data json.RawMessage) (float64, string, bool, error) {
	if len(data) == 0 || string(data) == "null" {
		return 0, "", false, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return 0, "", false, fmt.Errorf("shuzifa: invalid payment data")
	}
	var selected Amount
	selectedKey := ""
	for _, key := range []string{"total_amount", "pay_amount", "amount", "money"} {
		raw, ok := fields[key]
		if !ok {
			continue
		}
		var amount Amount
		if err := json.Unmarshal(raw, &amount); err != nil {
			return 0, "", false, fmt.Errorf("shuzifa: invalid payment amount")
		}
		if selectedKey != "" && !amount.Decimal().Equal(selected.Decimal()) {
			return 0, "", false, fmt.Errorf("shuzifa: conflicting payment amounts")
		}
		if selectedKey == "" {
			selected, selectedKey = amount, key
		}
	}
	if selectedKey == "" {
		return 0, "", false, nil
	}
	return selected.Float64(), string(selected), true, nil
}
