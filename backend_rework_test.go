package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	sz "selenpay/internal/shuzifaclient"
)

type probeTransport struct {
	failID   string
	unopened bool
}

func (p *probeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	var in result
	if r.Body != nil {
		defer r.Body.Close()
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			return nil, err
		}
	}
	response := func(body string) (*http.Response, error) {
		return &http.Response{
			StatusCode: 200,
			Header:     make(http.Header),
			Request:    r,
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	}
	id := fmt.Sprint(in["channel_id"])
	switch r.URL.Path {
	case "/shopApi/Shop/getUserChannel":
		channels := []result{
			{"id": 1, "code": "AlipayPc", "status": 1},
			{"id": 4, "code": "WeixinNative", "status": 1},
		}
		if p.unopened {
			channels = channels[:1]
		}
		return response(encode(result{"code": 1, "data": channels}))
	case "/shopApi/Shop/goodsInfo":
		return response(encode(result{"code": 1, "data": result{"goods_key": "item", "name": "Test item"}}))
	case "/shopApi/Shop/getGoodsPrice":
		if id == p.failID {
			return response(encode(result{"code": 0, "msg": "quote failed"}))
		}
		return response(encode(result{"code": 1, "data": result{"original_amount": "1.00", "total_amount": "1.00"}}))
	default:
		return nil, fmt.Errorf("unexpected probe request %s", r.URL.Path)
	}
}

func configureProbeAdapters(t *testing.T, g *Gateway, s Shop, transport http.RoundTripper) {
	t.Helper()
	for _, id := range s.channelIDs() {
		route := s.forChannel(id)
		a, err := g.adapter(route)
		require.NoError(t, err)
		a.client, err = sz.NewClient(sz.Config{
			BaseURL:    catFKBase,
			Token:      route.Token,
			HTTPClient: &http.Client{Transport: transport},
		})
		require.NoError(t, err)
	}
}

func newProbeShop() Shop {
	return Shop{
		ID: "probe-shop", Name: "probe", Base: catFKBase, Token: "token",
		Goods: "item", Channel: "1", Channels: []string{"1", "4"},
		Fees: map[string]platformFee{"1": {"0", "0.00"}, "4": {"0", "0.00"}},
		Rate: "0", Minimum: "0.00", Single: "0", Daily: "0", Enabled: true,
	}
}

func TestProbeEndpointsCheckEveryConfiguredChannel(t *testing.T) {
	for _, endpoint := range []string{"cloud", "admin"} {
		for _, tc := range []struct {
			name     string
			failID   string
			unopened bool
			token    string
			wantCode int
			goodID   string
			badID    string
		}{
			{name: "all channels pass without token", token: "", wantCode: 200, goodID: "1、4", badID: "无"},
			{name: "all channels pass with token", token: "token", wantCode: 200, goodID: "1、4", badID: "无"},
			{name: "first success second failure", failID: "4", token: "", wantCode: 502, goodID: "1", badID: "4"},
			{name: "first failure second success", failID: "1", token: "", wantCode: 502, goodID: "4", badID: "1"},
			{name: "token channel not opened", unopened: true, token: "token", wantCode: 502, goodID: "1", badID: "4"},
		} {
			t.Run(endpoint+"/"+tc.name, func(t *testing.T) {
				g, u := channelGateway(t)
				s := newProbeShop()
				s.Token = tc.token
				require.True(t, storeConfig(g.db, "shops", s.ID, s, ""))
				if endpoint == "cloud" {
					_, err := g.db.Exec("INSERT INTO cloud_resources(kind,id,uid) VALUES('shops',$1,$2)", s.ID, u.ID)
					require.NoError(t, err)
				}
				transport := &probeTransport{failID: tc.failID, unopened: tc.unopened}
				configureProbeAdapters(t, g, s, transport)

				w := httptest.NewRecorder()
				req := httptest.NewRequest("POST", "/"+endpoint+"/probe", strings.NewReader(`{"id":"probe-shop"}`))
				if endpoint == "cloud" {
					g.cloudResources(w, req, u)
				} else {
					g.admin(w, req)
				}
				require.Equal(t, tc.wantCode, w.Code, w.Body.String())
				require.Contains(t, w.Body.String(), "1")
				require.Contains(t, w.Body.String(), "4")
				if tc.wantCode != 200 || endpoint == "cloud" {
					require.Contains(t, w.Body.String(), "正常渠道："+tc.goodID)
					require.Contains(t, w.Body.String(), "失败渠道："+tc.badID)
				} else {
					require.Contains(t, w.Body.String(), "1 AlipayPc")
					require.Contains(t, w.Body.String(), "4 WeixinNative")
				}
				if tc.token == "" && (tc.wantCode != 200 || endpoint == "cloud") {
					require.Contains(t, w.Body.String(), "免 Token")
				}
			})
		}
	}
}

func TestShopHTTPRejectsNullChannelsAndAdminEditRetainsFees(t *testing.T) {
	for _, endpoint := range []string{"cloud", "admin"} {
		t.Run(endpoint+" null", func(t *testing.T) {
			g, u := channelGateway(t)
			s := newProbeShop()
			s.Token = ""
			require.True(t, storeConfig(g.db, "shops", s.ID, s, ""))
			if endpoint == "cloud" {
				_, err := g.db.Exec("INSERT INTO cloud_resources(kind,id,uid) VALUES('shops',$1,$2)", s.ID, u.ID)
				require.NoError(t, err)
			}
			var before string
			require.NoError(t, g.db.QueryRow("SELECT data FROM shops WHERE id=$1", s.ID).Scan(&before))
			body := strings.Replace(encode(s), `"channels":["1","4"]`, `"channels":null`, 1)
			body = strings.Replace(body, `"channel":"1"`, `"channel":"1"`, 1)
			w := httptest.NewRecorder()
			req := httptest.NewRequest("POST", "/"+endpoint+"/shop", strings.NewReader(body))
			if endpoint == "cloud" {
				g.cloudResources(w, req, u)
			} else {
				g.admin(w, req)
			}
			require.Equal(t, 400, w.Code, w.Body.String())
			var after string
			require.NoError(t, g.db.QueryRow("SELECT data FROM shops WHERE id=$1", s.ID).Scan(&after))
			require.Equal(t, before, after)
		})
	}

	t.Run("admin name edit keeps channels and fees", func(t *testing.T) {
		g, _ := channelGateway(t)
		s := newProbeShop()
		s.Token = "admin-token"
		s.Fees = map[string]platformFee{"1": {"1.20", "0.01"}, "4": {"3.00", "0.50"}}
		s.Rate, s.Minimum = s.Fees["1"].Rate, s.Fees["1"].Minimum
		require.True(t, storeConfig(g.db, "shops", s.ID, s, ""))
		old, err := readConfig[Shop](g.db, "shops", s.ID)
		require.NoError(t, err)
		input := old
		input.Name = "renamed"
		w := httptest.NewRecorder()
		g.admin(w, httptest.NewRequest("POST", "/admin/shop", strings.NewReader(encode(input))))
		require.Equal(t, 200, w.Code, w.Body.String())
		got, err := readConfig[Shop](g.db, "shops", s.ID)
		require.NoError(t, err)
		require.Equal(t, input.Name, got.Name)
		require.Equal(t, old.Channels, got.Channels)
		require.Equal(t, old.Fees, got.Fees)
		require.Equal(t, old.Rate, got.Rate)
		require.Equal(t, old.Minimum, got.Minimum)
	})
}

func TestReleaseDisabledSubscriptionAllowsImmediateRetryWithForeignKeys(t *testing.T) {
	for _, foreignKeys := range []int{0, 1} {
		t.Run(fmt.Sprintf("foreign_keys_%d", foreignKeys), func(t *testing.T) {
			g, u := subscriptionFixture(t)
			_, err := g.db.Exec(fmt.Sprintf("PRAGMA foreign_keys = %d", foreignKeys))
			require.NoError(t, err)
			first := Order{Summary: Summary{
				Trade: "disabled-subscription", Out: "disabled-subscription", PID: subscriptionPID,
				Money: "10.00", Type: "alipay", Shop: "cloud-alipay", Created: time.Now().Unix(),
			}, Token: "disabled-token", Due: time.Now().Unix() + 120}
			require.NoError(t, g.reserveSubscription(u.ID, "starter", first, 1018))
			require.NoError(t, g.releaseDisabledOrder(first.Trade))

			retry := first
			retry.Trade, retry.Out, retry.Type, retry.Shop, retry.Token = "retry-subscription", "retry-subscription", "wxpay", "cloud-wxpay", "retry-token"
			require.NoError(t, g.reserveSubscription(u.ID, "starter", retry, 1060))
			var count int
			require.NoError(t, g.db.QueryRow("SELECT COUNT(*) FROM subscriptions WHERE uid=$1 AND granted=0", u.ID).Scan(&count))
			require.Equal(t, 1, count)
		})
	}
}
