package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	sz "selenpay/internal/shuzifaclient"
)

func channelGateway(t *testing.T) (*Gateway, cloudAccount) {
	t.Helper()
	db, err := openDB(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	_, err = db.Exec("INSERT INTO cloud_users(id,email,password,plan,expires) VALUES('u','u@example.test','x','starter',4102444800)")
	require.NoError(t, err)
	u, err := loadAccount(db, "u")
	require.NoError(t, err)
	return &Gateway{db: db, adminToken: secret(32)}, u
}

func saveChannelShop(t *testing.T, g *Gateway, u cloudAccount, in any, status int) string {
	t.Helper()
	w := httptest.NewRecorder()
	g.cloudResources(w, httptest.NewRequest("POST", "/cloud/shop", strings.NewReader(encode(in))), u)
	require.Equal(t, status, w.Code, w.Body.String())
	var out Shop
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	return out.ID
}

func TestMultiChannelLegacyShop(t *testing.T) {
	g, u := channelGateway(t)
	// Include different key ordering and whitespace to exercise the original JSON lock.
	const raw = `{"id":"legacy", "name":"old","base":"https://catfk.com/shopApi","enabled":true,"channel":"4","goods":"item","single":"0","daily":"0","rate":"3.1","minimum":"0.07"}`
	_, err := g.db.Exec("INSERT INTO shops(id,data) VALUES('legacy',$1)", raw)
	require.NoError(t, err)
	_, err = g.db.Exec("INSERT INTO cloud_resources(kind,id,uid) VALUES('shops','legacy','u')")
	require.NoError(t, err)
	state, err := g.orderState(u)
	require.NoError(t, err)
	var shops []Shop
	require.NoError(t, json.Unmarshal([]byte(encode(state["shops"])), &shops))
	require.Len(t, shops, 1)
	s := shops[0]
	custom := platformFee{"3.1", "0.07"}
	require.Equal(t, []string{"4"}, s.Channels)
	require.Equal(t, map[string]platformFee{"4": custom}, s.Fees)
	var original string
	require.NoError(t, g.db.QueryRow("SELECT data FROM shops WHERE id='legacy'").Scan(&original))
	require.Equal(t, raw, original)

	legacy, err := readConfig[Shop](g.db, "shops", s.ID)
	require.NoError(t, err)
	m := Merchant{PID: "old-app", Enabled: true, Shops: []string{s.ID}, Methods: []string{"wxpay"}}
	require.True(t, g.saveResource(t.Context(), u.ID, "merchants", m.PID, "", m))
	reserve := func(ref string) error {
		o := Order{app: &m, appSnapshot: encode(m), Token: secret(16),
			Summary: Summary{PID: m.PID, Trade: ref, Out: ref, Type: "wxpay", Money: "10.00", Created: time.Now().Unix()}}
		return g.reserve(&o, legacy, legacy.ceiling(1000))
	}
	require.NoError(t, reserve("legacy-order"))

	s.Channels = []string{"5", "4", "1", "4"}
	s.Fees["1"], s.Fees["5"] = custom, custom
	saveChannelShop(t, g, u, s, 200)
	require.ErrorContains(t, reserve("stale-order"), "shop changed")
	stored, err := readConfig[Shop](g.db, "shops", s.ID)
	require.NoError(t, err)
	require.Equal(t, custom, stored.Fees["4"])
	require.Equal(t, feeDefaults[catFKBase]["1"], stored.Fees["1"])
	require.Equal(t, feeDefaults[catFKBase]["5"], stored.Fees["5"])

	// A legacy client can still replace the selection with a single channel.
	s.Channels, s.Fees = nil, nil
	saveChannelShop(t, g, u, s, 200)
	stored, err = readConfig[Shop](g.db, "shops", s.ID)
	require.NoError(t, err)
	require.Equal(t, []string{"4"}, stored.Channels)
	require.Equal(t, map[string]platformFee{"4": custom}, stored.Fees)
}

func TestMultiChannelSave(t *testing.T) {
	g, u := channelGateway(t)
	body := result{"name": "CatFK", "base": catFKBase, "goods": "item", "channel": "5", "single": "0", "daily": "0", "enabled": true}
	for _, ids := range [][]string{{}, {"1", "9"}, {"4", ""}, {"0"}} {
		body["channels"] = ids
		saveChannelShop(t, g, u, body, 400)
	}
	body["channels"] = []string{"5", "1", "4", "5"}
	body["fees"] = map[string]platformFee{"1": {"0", "0"}, "5": {"99", "0"}, "9": {"1", "1"}}
	id := saveChannelShop(t, g, u, body, 200)
	var raw string
	require.NoError(t, g.db.QueryRow("SELECT data FROM shops WHERE id=$1", id).Scan(&raw))
	var s Shop
	require.NoError(t, json.Unmarshal([]byte(raw), &s))
	require.Equal(t, []string{"1", "4", "5"}, s.Channels)
	require.Equal(t, feeDefaults[catFKBase], s.Fees)
	require.Equal(t, "1", s.Channel)
	require.Equal(t, platformFee{"1.8", "0.00"}, platformFee{s.Rate, s.Minimum})
	body["base"] = cloudShopBase
	saveChannelShop(t, g, u, body, 200)
	saveChannelShop(t, g, u, body, 400)
	state, err := g.orderState(u)
	require.NoError(t, err)
	var shops []Shop
	require.NoError(t, json.Unmarshal([]byte(encode(state["shops"])), &shops))
	require.Len(t, shops, 2)
	for _, shop := range shops {
		require.Equal(t, s.Channels, shop.Channels)
		require.Equal(t, feeDefaults[shop.Base], shop.Fees)
	}
}

func TestMultiChannelFeeRetention(t *testing.T) {
	old := Shop{Base: catFKBase, Channels: []string{"1", "4", "5"}, Fees: map[string]platformFee{
		"1": {"1.20", "0.01"}, "4": {"3", "0.50"}, "5": {"4", "0.06"},
	}}
	s := Shop{Base: catFKBase, Channels: []string{"4", "5", "1"}, Fees: map[string]platformFee{
		"1": {"1.2", "0.01"}, "4": old.Fees["4"],
	}}
	require.True(t, s.normalizeChannels())
	s.usePlatformFee(&old)
	require.Equal(t, feeDefaults[catFKBase]["1"], s.Fees["1"])
	require.Equal(t, old.Fees["4"], s.Fees["4"])
	require.EqualValues(t, 150, s.forChannel("4").ceiling(100))
	require.Equal(t, feeDefaults[catFKBase]["5"], s.Fees["5"])
	s.Base = cloudShopBase
	s.usePlatformFee(&old)
	require.Equal(t, feeDefaults[cloudShopBase], s.Fees)
}

func TestMultiChannelConcurrentLimits(t *testing.T) {
	g, _ := channelGateway(t)
	s, ok := g.shop(Shop{Name: "admin", Base: catFKBase, Goods: "item", Channels: []string{"5", "4", "1"}, Enabled: true, Single: "10.28", Daily: "11.00"})
	require.True(t, ok)
	s, err := readConfig[Shop](g.db, "shops", s.ID)
	require.NoError(t, err)
	now := time.Now().Unix()
	order := func(route Shop) Order {
		return Order{Token: secret(16), Summary: Summary{PID: "admin", Trade: route.Channel, Out: route.Channel, Type: route.method(), Money: "10.00", Created: now}}
	}
	for _, id := range s.Channels {
		route := s.forChannel(id)
		o := order(route)
		require.ErrorContains(t, g.reserve(&o, route, 1029), "shop limit")
	}
	results := make(chan error, len(s.Channels))
	for _, id := range s.Channels {
		route := s.forChannel(id)
		go func() {
			o := order(route)
			results <- g.reserve(&o, route, route.ceiling(1000))
		}()
	}
	accepted := 0
	for range s.Channels {
		if err := <-results; err == nil {
			accepted++
		} else {
			require.ErrorContains(t, err, "shop limit")
		}
	}
	require.Equal(t, 1, accepted)
}

// Exercise the real API client and checkout parsers without sockets.
type channelUpstream struct {
	nativeFailure string
	created       []string
}

const jspayQR = "https://catfk.com/payApi/WeixinJspay/pay.html?trade_no=sample"

func (up *channelUpstream) RoundTrip(r *http.Request) (*http.Response, error) {
	reply := func(body string) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Request: r, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	var in struct {
		ID       string `json:"channel_id"`
		Quantity int64
		Trade    string `json:"trade_no"`
	}
	if strings.HasPrefix(r.URL.Path, "/shopApi/") {
		defer r.Body.Close()
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			return nil, err
		}
	}
	var data any
	total := map[string]string{"1": "10.18", "4": "10.28", "5": "10.28"}[in.ID]
	switch r.URL.Path {
	case "/shopApi/Shop/goodsInfo":
		data = result{"goods_key": "item"}
	case "/shopApi/Shop/getGoodsPrice":
		if in.Quantity == 1 {
			total = "1.00"
		} else if in.ID == "4" && up.nativeFailure == "quote" {
			total = "10.18" // Would pass if the first channel's fee were used.
		}
		data = result{"original_amount": in.Quantity, "total_amount": total}
	case "/shopApi/Pay/order":
		up.created = append(up.created, in.ID)
		if in.ID == "4" {
			switch up.nativeFailure {
			case "disabled":
				return reply(`{"code":0,"msg":"该商户未启用此支付渠道"}`)
			case "unknown":
				return nil, io.ErrUnexpectedEOF
			}
		}
		data = result{"trade_no": fmt.Sprint("up-", len(up.created)), "total_amount": total, "payurl": "https://catfk.com/pay/" + in.ID}
	case "/shopApi/Pay/query":
		data = result{"trade_no": in.Trade, "total_amount": "10.28"}
	case "/pay/1":
		return reply(`<form id="alipaysubmit" action="https://openapi.alipay.com/gateway.do" method="POST"><input type="hidden" name="x" value="y"></form>`)
	case "/gateway.do":
		return reply("https://qr.alipay.com/sample")
	case "/pay/4", "/pay/5":
		qr := "weixin://wxpay/native"
		if r.URL.Path == "/pay/5" {
			qr = jspayQR
		}
		return reply(`<img src="/generateQrcode.html?str=` + url.QueryEscape(url.QueryEscape(qr)) + `">`)
	default:
		return nil, fmt.Errorf("unexpected checkout request %s", r.URL.Path)
	}
	return reply(encode(result{"code": 1, "data": data}))
}

func TestMultiChannelRouting(t *testing.T) {
	for _, tc := range []struct {
		name, failure, wxID, qr string
		attempts                []string
	}{
		{"native", "", "4", "weixin://wxpay/native", []string{"1", "4"}},
		{"quote mismatch", "quote", "5", jspayQR, []string{"1", "5"}},
		{"disabled", "disabled", "5", jspayQR, []string{"1", "4", "5"}},
		{"uncertain create", "unknown", "4", "", []string{"1", "4"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, u := channelGateway(t)
			s := Shop{Name: "one", Base: catFKBase, Goods: "item", Channels: []string{"5", "4", "1"}, Enabled: true, Single: "10.28", Daily: "20.46", PrincipalLimit: "10"}
			id := saveChannelShop(t, g, u, s, 200)
			s, err := readConfig[Shop](g.db, "shops", id)
			require.NoError(t, err)
			m := Merchant{PID: "app", Enabled: true, Shops: []string{id}, Methods: []string{"alipay", "wxpay"}}
			require.True(t, g.saveResource(t.Context(), u.ID, "merchants", m.PID, "", m))
			up := &channelUpstream{nativeFailure: tc.failure}
			client, err := sz.NewClient(sz.Config{BaseURL: catFKBase, HTTPClient: &http.Client{Transport: up}})
			require.NoError(t, err)
			for _, cfg := range []Shop{s.forChannel("1"), s.forChannel("4"), s.forChannel("5"), {Base: catFKBase}} {
				a, err := g.adapter(cfg)
				require.NoError(t, err)
				a.client = client
			}
			preview, err := previewShop(t.Context(), client, Shop{Base: catFKBase, Goods: "item", Channels: []string{"1"}})
			require.NoError(t, err)
			require.Len(t, preview["channels"], 3)
			order := func(ref, method string) Order {
				return Order{app: &m, appSnapshot: encode(m), Token: secret(16), Summary: Summary{PID: m.PID, Trade: ref, Out: ref, Type: method, Money: "10.00", Created: time.Now().Unix()}}
			}
			for _, method := range m.Methods {
				over := order("over", method)
				over.Money = "10.01"
				_, err = g.create(t.Context(), over)
				require.ErrorIs(t, err, errCatFKLimit)
			}
			ali, err := g.create(t.Context(), order("ali", "alipay"))
			require.NoError(t, err)
			require.Equal(t, id, ali.Shop)
			require.Equal(t, "1", ali.Channel)
			require.Equal(t, "0.18", ali.Fee)
			require.Equal(t, "https://qr.alipay.com/sample", ali.QR)
			wx, err := g.create(t.Context(), order("wx", "wxpay"))
			require.Equal(t, tc.attempts, up.created)
			if tc.failure == "unknown" {
				require.ErrorIs(t, err, errUnknown)
				_, err = g.create(t.Context(), order("wx", "wxpay"))
				require.ErrorIs(t, err, errUnknown)
				require.Equal(t, tc.attempts, up.created)
				return
			}
			require.NoError(t, err)
			require.Equal(t, id, wx.Shop)
			require.Equal(t, "0.28", wx.Fee)
			stored, err := g.order("trade=$1", wx.Trade)
			require.NoError(t, err)
			require.Equal(t, tc.wxID, stored.Channel)
			require.Equal(t, tc.qr, stored.QR)
			require.Equal(t, tc.wxID == "5", g.shopCooling(s.forChannel("4").route()))
			require.False(t, g.shopCooling(s.forChannel("5").route()))
			require.NoError(t, g.confirm(t.Context(), &stored))
			require.Equal(t, "paid", stored.State)
			require.NoError(t, g.save(&stored))
			for _, method := range m.Methods {
				_, err = g.create(t.Context(), order("extra", method))
				require.Error(t, err)
			}
			require.Equal(t, tc.attempts, up.created)
			var reserved, slots, paid int
			require.NoError(t, g.db.QueryRow("SELECT SUM(reserved) FROM orders WHERE shop=$1", id).Scan(&reserved))
			require.Equal(t, 2046, reserved)
			require.NoError(t, g.db.QueryRow("SELECT COUNT(*),COUNT(NULLIF(paid,0)) FROM cloud_meter WHERE uid=$1", u.ID).Scan(&slots, &paid))
			require.Equal(t, 2, slots)
			require.Equal(t, 1, paid)
		})
	}
}
