package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	sz "selenpay/internal/shuzifaclient"
)

func TestShopGoodsLink(t *testing.T) {
	for _, in := range []string{"Ab-3", "https://catfk.com/item/Ab-3?ref=a", "https://www.catfk.com/item/Ab-3/"} {
		require.Equal(t, "Ab-3", shopGoodsID(catFKBase, in))
	}
	require.Equal(t, "abc", shopGoodsID(cloudShopBase, "https://www.shuzifa.com/item/abc"))
	for _, in := range []string{"https://catfk.com/item/Ab-3", "http://www.shuzifa.com/item/id", "https://www.shuzifa.com/shop/x", "https://invalid.example/item/x", "https://www.shuzifa.com/item/a/b", "https://www.shuzifa.com/item/%2F", " "} {
		require.Empty(t, shopGoodsID(cloudShopBase, in))
	}
}
func TestShopInspectionReadOnly(t *testing.T) {
	for _, base := range []string{catFKBase, cloudShopBase} {
		t.Run(base, func(t *testing.T) {
			var calls []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var b result
				if json.NewDecoder(r.Body).Decode(&b) != nil {
					t.Error("bad request")
				}
				calls = append(calls, r.URL.Path)
				var data any
				switch r.URL.Path {
				case "/Shop/getUserChannel":
					if b["token"] != "test-shop" {
						t.Error("missing shop token")
					}
					data = []result{{"id": 1, "code": "AlipayPc", "status": 0}, {"id": "5", "code": "WeixinJspay", "status": 1}, {"id": 9, "code": "other"}}
				case "/Shop/goodsInfo":
					data = result{"name": "测试商品", "goods_key": "abc", "extend": result{"stock_count": 9, "limit_count": 2}}
				case "/Shop/getGoodsPrice":
					if b["quantity"] != float64(2) || b["channel_id"] != "5" {
						t.Error("wrong channel or quantity")
					}
					data = result{"original_amount": "2.00", "total_amount": "2.10"}
				default:
					t.Error("unexpected endpoint")
				}
				respond(w, 200, result{"code": 1, "data": data})
			}))
			defer srv.Close()
			c, e := sz.NewClient(sz.Config{BaseURL: srv.URL, Token: "test-shop", HTTPClient: srv.Client()})
			require.NoError(t, e)
			got, e := previewShop(t.Context(), c, Shop{Base: base, Goods: "abc", Token: "test-shop"})
			require.NoError(t, e)
			require.Equal(t, []string{"/Shop/getUserChannel", "/Shop/goodsInfo", "/Shop/getGoodsPrice"}, calls)
			require.Equal(t, []result{{"id": "5", "name": "微信 JSPay", "quantity": 2, "principal": "2.00", "unit": "1.00", "total": "2.10", "fee": "0.10"}}, got["channels"])
			require.NotContains(t, encode(got), "test-shop")
		})
	}
}
func TestShopEmbedScope(t *testing.T) {
	f := setup(t)
	h := f.g.handler()
	const (
		publicCSP    = "frame-src 'none'; default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; worker-src 'self' blob:; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; object-src 'none'; form-action 'self'"
		dashboardCSP = "frame-src https://catfk.com https://www.shuzifa.com; default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; worker-src 'self' blob:; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; object-src 'none'; form-action 'self'"
	)
	assertCSP := func(method, path, expected string) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		require.Equal(t, http.StatusOK, w.Code, method+" "+path)
		require.Equal(t, []string{expected}, w.Header().Values("Content-Security-Policy"), method+" "+path)
		require.Equal(t, expected, w.Header().Get("Content-Security-Policy"), method+" "+path)
		require.Contains(t, expected, "frame-ancestors 'none'")
		require.Contains(t, expected, "base-uri 'none'")
		require.Contains(t, expected, "object-src 'none'")
		require.Contains(t, expected, "form-action 'self'")
	}
	for _, method := range []string{"GET", "HEAD"} {
		for _, path := range []string{"/", "/login", "/register", "/verify", "/forgot", "/reset", "/docs", "/terms", "/privacy"} {
			assertCSP(method, path, publicCSP)
		}
		for _, path := range []string{"/dashboard", "/dashboard/", "/dashboard/shops", "/dashboard/apps", "/dashboard/orders", "/dashboard/settings"} {
			assertCSP(method, path, dashboardCSP)
		}
		for _, path := range []string{"/dashboardX", "/dashboard-old", "/dashboards", "/foo/dashboard"} {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
			policy := strings.Join(w.Header().Values("Content-Security-Policy"), "\n")
			require.NotContains(t, policy, "frame-src https://catfk.com https://www.shuzifa.com", method+" "+path)
			require.NotEqual(t, dashboardCSP, w.Header().Get("Content-Security-Policy"), method+" "+path)
		}
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", f.g.origin+"/cloud/inspect", strings.NewReader("{}"))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", f.g.origin)
	h.ServeHTTP(w, r)
	require.Equal(t, 401, w.Code)
}

func TestKnownChannelPreview(t *testing.T) {
	f := setupChannelMode(t, false)
	a, e := f.g.adapter(f.shop)
	require.NoError(t, e)
	out, e := previewShop(t.Context(), a.client, f.shop)
	require.NoError(t, e)
	require.Equal(t, "known", out["channel_source"])
	quotes := out["channels"].([]result)
	require.Len(t, quotes, 3)
	for i, id := range []string{"1", "4", "5"} {
		require.Equal(t, id, quotes[i]["id"])
	}
	require.Zero(t, f.calls.Load())
}
func TestNoTokenAndExplicitRemoval(t *testing.T) {
	f := setup(t)
	g := f.g
	_, e := g.db.Exec("INSERT INTO cloud_users(id,email,password) VALUES('user','a@example.test','x')")
	require.NoError(t, e)
	u := cloudAccount{ID: "user", Plan: "free"}
	body := result{"base": catFKBase, "name": "Shop", "goods": "https://catfk.com/item/demo", "channel": "5", "rate": "0", "minimum": "0", "single": "0", "daily": "0"}
	save := func(status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		g.cloudResources(w, httptest.NewRequest("POST", "/cloud/shop", strings.NewReader(encode(body))), u)
		require.Equal(t, status, w.Code, w.Body.String())
		var out Shop
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		return out.ID
	}
	id := save(200)
	body["id"] = id
	check := func(has bool) {
		t.Helper()
		state, e := g.orderState(u)
		require.NoError(t, e)
		raw := encode(state["shops"])
		require.NotContains(t, raw, "sensitive")
		require.NotContains(t, raw, "\"token\":")
		var views []struct {
			Has bool `json:"has_token"`
		}
		require.NoError(t, json.Unmarshal([]byte(raw), &views))
		require.Len(t, views, 1)
		require.Equal(t, has, views[0].Has)
		s, e := readConfig[Shop](g.db, "shops", id)
		require.NoError(t, e)
		require.Equal(t, "demo", s.Goods)
		require.Equal(t, has, s.Token != "")
	}
	check(false)
	body["token"] = "sensitive"
	save(200)
	check(true)
	body["token"] = ""
	save(200)
	check(true)
	body["clear_token"] = true
	body["token"] = "other"
	save(400)
	check(true)
	body["token"] = ""
	save(200)
	check(false)
}
