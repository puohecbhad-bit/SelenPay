package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func restCall(t *testing.T, h http.Handler, method, path, pid, key string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw := ""
	if body != nil {
		raw = encode(body)
	}
	req := httptest.NewRequest(method, path, strings.NewReader(raw))
	if pid != "" || key != "" {
		req.Header.Set("Authorization", "Bearer "+pid+":"+key)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func restJSON(t *testing.T, w *httptest.ResponseRecorder) result {
	t.Helper()
	var out result
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out), w.Body.String())
	return out
}

func restPaymentBody(out, name string) result {
	return result{
		"out_trade_no": out,
		"type":         "wxpay",
		"money":        "10.00",
		"name":         name,
		"notify_url":   "https://merchant.test/notify",
		"return_url":   "https://merchant.test/return",
		"param":        "order-param",
	}
}

func TestRESTCreatePaymentReturnsUsableLinks(t *testing.T) {
	f := setup(t)
	h := f.g.handler()
	w := restCall(t, h, http.MethodPost, "/api/v1/payments", f.merchant.PID, f.merchant.Key, restPaymentBody("rest-success", "充值"))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	out := restJSON(t, w)
	require.Equal(t, f.merchant.PID, out["pid"])
	require.Equal(t, "10.00", out["money"])
	require.Equal(t, "0.60", out["fee"])
	require.Equal(t, "10.60", out["pay_amount"])
	require.NotEmpty(t, out["pay_url"])
	require.Equal(t, "weixin://wxpay/bizpayurl?pr=sample", out["qr_code"])
	require.NotEmpty(t, out["qr_image_url"])
	require.NotEmpty(t, out["checkout_url"])
	require.NotZero(t, out["expires_at"])
	require.Nil(t, out["paid_at"])

	image := httptest.NewRecorder()
	h.ServeHTTP(image, httptest.NewRequest(http.MethodGet, out["qr_image_url"].(string), nil))
	require.Equal(t, http.StatusOK, image.Code)
	require.Equal(t, "image/png", image.Header().Get("Content-Type"))
	checkout := httptest.NewRecorder()
	h.ServeHTTP(checkout, httptest.NewRequest(http.MethodGet, out["pay_url"].(string), nil))
	require.Equal(t, http.StatusOK, checkout.Code)
}

func TestRESTCreatePaymentWithoutQRDoesNotPublishBrokenImageURL(t *testing.T) {
	f := setup(t)
	h := f.g.handler()
	w := restCall(t, h, http.MethodPost, "/api/v1/payments", f.merchant.PID, f.merchant.Key, restPaymentBody("rest-no-qr", "充值"))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	o, err := f.g.order("merchant_ref=$1", "rest-no-qr")
	require.NoError(t, err)
	o.QR = ""
	require.NoError(t, f.g.save(&o))

	w = restCall(t, h, http.MethodGet, "/api/v1/payments/"+o.Trade, f.merchant.PID, f.merchant.Key, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	out := restJSON(t, w)
	require.NotEmpty(t, out["pay_url"])
	require.Empty(t, out["qr_code"])
	require.Empty(t, out["qr_image_url"])
	require.NotEmpty(t, out["checkout_url"])
}

func TestRESTIdempotencyAndLookupModes(t *testing.T) {
	f := setup(t)
	h := f.g.handler()
	body := restPaymentBody("rest-idempotent", "充值")
	first := restCall(t, h, http.MethodPost, "/api/v1/payments", f.merchant.PID, f.merchant.Key, body)
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	a := restJSON(t, first)
	second := restCall(t, h, http.MethodPost, "/api/v1/payments", f.merchant.PID, f.merchant.Key, body)
	require.Equal(t, http.StatusOK, second.Code, second.Body.String())
	b := restJSON(t, second)
	require.Equal(t, a["trade_no"], b["trade_no"])
	require.Equal(t, a["pay_url"], b["pay_url"])
	require.EqualValues(t, 1, f.calls.Load())

	mismatch := restPaymentBody("rest-idempotent", "different")
	w := restCall(t, h, http.MethodPost, "/api/v1/payments", f.merchant.PID, f.merchant.Key, mismatch)
	require.Equal(t, http.StatusConflict, w.Code)
	require.Equal(t, "order_conflict", restJSON(t, w)["error"].(map[string]any)["code"])

	trade := a["trade_no"].(string)
	out := a["out_trade_no"].(string)
	for _, path := range []string{"/api/v1/payments/" + trade, "/api/v1/payments/" + trade + "?by=trade_no", "/api/v1/payments/" + out + "?by=out_trade_no", "/api/v1/payments/" + out} {
		w = restCall(t, h, http.MethodGet, path, f.merchant.PID, f.merchant.Key, nil)
		require.Equal(t, http.StatusOK, w.Code, path+" "+w.Body.String())
		require.Equal(t, trade, restJSON(t, w)["trade_no"])
	}
	w = restCall(t, h, http.MethodGet, "/api/v1/payments/"+trade+"?by=foo", f.merchant.PID, f.merchant.Key, nil)
	require.Equal(t, http.StatusBadRequest, w.Code)
}

func TestRESTRejectsInvalidLookupAndCreateJSON(t *testing.T) {
	f := setup(t)
	h := f.g.handler()
	created := restCall(t, h, http.MethodPost, "/api/v1/payments", f.merchant.PID, f.merchant.Key, restPaymentBody("rest-query-validation", "充值"))
	require.Equal(t, http.StatusOK, created.Code, created.Body.String())
	trade := restJSON(t, created)["trade_no"].(string)

	for _, query := range []string{"?by=", "?by=trade_no&by=out_trade_no"} {
		w := restCall(t, h, http.MethodGet, "/api/v1/payments/"+trade+query, f.merchant.PID, f.merchant.Key, nil)
		require.Equal(t, http.StatusBadRequest, w.Code, query+" "+w.Body.String())
	}

	for _, raw := range []string{
		`{"OutTradeNo":"rest-case-variant","type":"wxpay","money":"1.00","name":"充值"}`,
		`{"out_trade_no":"rest-duplicate-key","type":"wxpay","money":"1.00","money":"10.00","name":"充值"}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/payments", strings.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+f.merchant.PID+":"+f.merchant.Key)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		require.Equal(t, http.StatusBadRequest, w.Code, raw)
	}
}

func TestRESTPaidAndExpiredResponsesHidePaymentCapabilities(t *testing.T) {
	t.Run("paid", func(t *testing.T) {
		f := setup(t)
		h := f.g.handler()
		w := restCall(t, h, http.MethodPost, "/api/v1/payments", f.merchant.PID, f.merchant.Key, restPaymentBody("rest-paid", "充值"))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		o, err := f.g.order("merchant_ref=$1", "rest-paid")
		require.NoError(t, err)
		o.State = "paid"
		o.PaidAt = time.Now().Unix()
		require.NoError(t, f.g.save(&o))
		w = restCall(t, h, http.MethodGet, "/api/v1/payments/"+o.Trade, f.merchant.PID, f.merchant.Key, nil)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		out := restJSON(t, w)
		require.Equal(t, "paid", out["state"])
		require.NotNil(t, out["paid_at"])
		for _, field := range []string{"pay_url", "qr_code", "qr_image_url", "checkout_url"} {
			require.Equal(t, "", out[field], field)
		}
	})

	t.Run("expired", func(t *testing.T) {
		f := setup(t)
		h := f.g.handler()
		w := restCall(t, h, http.MethodPost, "/api/v1/payments", f.merchant.PID, f.merchant.Key, restPaymentBody("rest-expired", "充值"))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		o, err := f.g.order("merchant_ref=$1", "rest-expired")
		require.NoError(t, err)
		o.Created = time.Now().Unix() - 901
		require.NoError(t, f.g.save(&o))
		w = restCall(t, h, http.MethodGet, "/api/v1/payments/"+o.Trade, f.merchant.PID, f.merchant.Key, nil)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		out := restJSON(t, w)
		require.Equal(t, "expired", out["state"])
		for _, field := range []string{"pay_url", "qr_code", "qr_image_url", "checkout_url"} {
			require.Equal(t, "", out[field], field)
		}
	})
}

func TestRESTAuthenticationIsolationAndDisabledMerchant(t *testing.T) {
	f := setup(t)
	h := f.g.handler()
	for _, header := range []string{"", "Basic " + f.merchant.PID + ":" + f.merchant.Key, "Bearer " + f.merchant.PID, "Bearer " + f.merchant.PID + ":wrong", "Bearer  " + f.merchant.PID + ":" + f.merchant.Key + " extra"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/payments/missing", nil)
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		require.Equal(t, http.StatusUnauthorized, w.Code, header)
		require.Equal(t, `Bearer realm="SelenPay"`, w.Header().Get("WWW-Authenticate"))
		require.NotContains(t, w.Body.String(), f.merchant.PID)
		require.NotContains(t, w.Body.String(), f.merchant.Key)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/payments/missing", nil)
	req.Header.Set("Authorization", "Bearer "+subscriptionPID+":"+secret(16))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	require.Equal(t, http.StatusUnauthorized, w.Code)

	owned := restCall(t, h, http.MethodPost, "/api/v1/payments", f.merchant.PID, f.merchant.Key, restPaymentBody("disabled-history", "充值"))
	require.Equal(t, http.StatusOK, owned.Code, owned.Body.String())
	ownedTrade := restJSON(t, owned)["trade_no"].(string)
	shop, err := readConfig[Shop](f.g.db, "shops", f.shop.ID)
	require.NoError(t, err)
	previousShop := shop.snapshot
	shop.Daily = "0"
	require.True(t, storeConfig(f.g.db, "shops", shop.ID, shop, previousShop))

	other, ok := f.g.merchant(Merchant{Name: "other", Enabled: true, Domains: []string{"merchant.test"}, Methods: []string{"wxpay"}})
	require.True(t, ok)
	created := restCall(t, h, http.MethodPost, "/api/v1/payments", other.PID, other.Key, restPaymentBody("foreign-order", "充值"))
	require.Equal(t, http.StatusOK, created.Code, created.Body.String())
	foreign := restJSON(t, created)
	for _, path := range []string{"/api/v1/payments/" + foreign["trade_no"].(string), "/api/v1/payments/" + foreign["out_trade_no"].(string) + "?by=out_trade_no"} {
		w = restCall(t, h, http.MethodGet, path, f.merchant.PID, f.merchant.Key, nil)
		require.Equal(t, http.StatusNotFound, w.Code, path+" "+w.Body.String())
	}

	m, err := readConfig[Merchant](f.g.db, "merchants", f.merchant.PID)
	require.NoError(t, err)
	previous := encode(m)
	m.Enabled = false
	require.True(t, storeConfig(f.g.db, "merchants", m.PID, m, previous))
	w = restCall(t, h, http.MethodPost, "/api/v1/payments", m.PID, f.merchant.Key, restPaymentBody("disabled-order", "充值"))
	require.Equal(t, http.StatusForbidden, w.Code)
	w = restCall(t, h, http.MethodGet, "/api/v1/payments/"+ownedTrade, m.PID, f.merchant.Key, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
}

func TestRESTValidationDefaultsAndJSONFraming(t *testing.T) {
	f := setup(t)
	h := f.g.handler()
	badURL := restPaymentBody("bad-url", "充值")
	badURL["notify_url"] = "https://foreign.test/notify"
	w := restCall(t, h, http.MethodPost, "/api/v1/payments", f.merchant.PID, f.merchant.Key, badURL)
	require.Equal(t, http.StatusBadRequest, w.Code)

	m, err := readConfig[Merchant](f.g.db, "merchants", f.merchant.PID)
	require.NoError(t, err)
	previous := encode(m)
	m.Fixed = true
	m.NotifyURL = "https://merchant.test/fixed-notify"
	m.ReturnURL = "https://merchant.test/fixed-return"
	require.True(t, storeConfig(f.g.db, "merchants", m.PID, m, previous))
	forced := restPaymentBody("fixed-defaults", "充值")
	forced["notify_url"] = "https://foreign.test/ignored"
	forced["return_url"] = "https://foreign.test/ignored"
	w = restCall(t, h, http.MethodPost, "/api/v1/payments", m.PID, f.merchant.Key, forced)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	o, err := f.g.order("merchant_ref=$1", "fixed-defaults")
	require.NoError(t, err)
	require.Equal(t, m.NotifyURL, o.NotifyURL)
	require.Equal(t, m.ReturnURL, o.ReturnURL)

	unknown := restPaymentBody("unknown-field", "充值")
	unknown["extra"] = true
	w = restCall(t, h, http.MethodPost, "/api/v1/payments", m.PID, f.merchant.Key, unknown)
	require.Equal(t, http.StatusBadRequest, w.Code)

	raw := `{"out_trade_no":"trailing","type":"wxpay","money":"10.00","name":"充值"}{}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/payments", strings.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+m.PID+":"+f.merchant.Key)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	require.Equal(t, http.StatusBadRequest, w.Code)

	req = httptest.NewRequest(http.MethodPost, "/api/v1/payments", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+m.PID+":"+f.merchant.Key)
	req.Header.Set("Content-Type", "text/plain")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	require.Equal(t, http.StatusUnsupportedMediaType, w.Code)
}

func TestRESTCloudQuotaAndPendingStates(t *testing.T) {
	f := setup(t)
	db := f.g.db
	uid := "rest-cloud-user"
	_, err := db.Exec("INSERT INTO cloud_users(id,email,password) VALUES($1,$2,'x')", uid, uid+"@example.test")
	require.NoError(t, err)
	m, err := readConfig[Merchant](db, "merchants", f.merchant.PID)
	require.NoError(t, err)
	previous := encode(m)
	m.Shops = []string{f.shop.ID}
	require.True(t, storeConfig(db, "merchants", m.PID, m, previous))
	_, err = db.Exec("INSERT INTO cloud_resources(kind,id,uid) VALUES('merchants',$1,$2),('shops',$3,$2)", m.PID, uid, f.shop.ID)
	require.NoError(t, err)
	h := f.g.handler()
	w := restCall(t, h, http.MethodPost, "/api/v1/payments", m.PID, f.merchant.Key, restPaymentBody("cloud-paid", "充值"))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	o, err := f.g.order("merchant_ref=$1", "cloud-paid")
	require.NoError(t, err)
	o.State = "paid"
	o.PaidAt = time.Now().Unix()
	require.NoError(t, f.g.save(&o))
	used, err := f.g.usage(uid)
	require.NoError(t, err)
	require.Equal(t, 1, used)

	for i := 0; i < 29; i++ {
		trade := fmt.Sprintf("filled-%02d", i)
		fake := Order{Summary: Summary{PID: m.PID, Trade: trade, Out: trade, Type: "wxpay", Money: "1.00", Pay: "1.00", Created: time.Now().Unix(), State: "paid"}, Token: secret(24), PaidAt: time.Now().Unix()}
		_, err = db.Exec(`INSERT INTO orders(trade,pid,merchant_ref,token,created,shop,reserved,due,data,revision) VALUES($1,$2,$3,$4,$5,$6,$7,0,$8,0)`, trade, m.PID, trade, fake.Token, fake.Created, f.shop.ID, 100, encode(fake))
		require.NoError(t, err)
		_, err = db.Exec("INSERT INTO cloud_meter(trade,uid,created,paid) VALUES($1,$2,$3,$4)", trade, uid, fake.Created, fake.PaidAt)
		require.NoError(t, err)
	}
	w = restCall(t, h, http.MethodPost, "/api/v1/payments", m.PID, f.merchant.Key, restPaymentBody("cloud-over-quota", "充值"))
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	require.Equal(t, "quota_or_scope_unavailable", restJSON(t, w)["error"].(map[string]any)["code"])

	// A pending order from a separate public merchant can be moved into either
	// uncertain state to verify the GET safety response.
	f2 := setup(t)
	h2 := f2.g.handler()
	restCall(t, h2, http.MethodPost, "/api/v1/payments", f2.merchant.PID, f2.merchant.Key, restPaymentBody("rest-pending-state", "充值"))
	for _, state := range []string{"unknown", "creating"} {
		o, e := f2.g.order("merchant_ref=$1", "rest-pending-state")
		require.NoError(t, e)
		o.State = state
		require.NoError(t, f2.g.save(&o))
		w = restCall(t, h2, http.MethodGet, "/api/v1/payments/"+o.Trade, f2.merchant.PID, f2.merchant.Key, nil)
		require.Equal(t, http.StatusConflict, w.Code, state+" "+w.Body.String())
		require.Equal(t, "order_pending_verification", restJSON(t, w)["error"].(map[string]any)["code"])
		if state == "unknown" {
			o.State = "pending"
			require.NoError(t, f2.g.save(&o))
		}
	}
}
