package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCloudOrderDelivery(t *testing.T) {
	f := setup(t)
	g := f.g
	u := cloudAccount{ID: "owner", Email: "owner@example.org", Plan: "free"}
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := g.db.Exec(query, args...)
		require.NoError(t, err)
	}
	exec("INSERT INTO cloud_users(id,email,password) VALUES($1,$2,'unused')", u.ID, u.Email)
	exec("INSERT INTO cloud_resources(kind,id,uid) VALUES('merchants',$1,$2),('shops',$3,$2)", f.merchant.PID, u.ID, f.shop.ID)
	call := func(uid, path string) *httptest.ResponseRecorder {
		method := "GET"
		if path == "/cloud/resend" || path == "/cloud/check" {
			method = "POST"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(`{"trade_no":"trade1"}`))
		w := httptest.NewRecorder()
		account := u
		account.ID = uid
		g.cloudOrders(w, r, account)
		return w
	}
	var concurrent atomic.Int32
	receiver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		concurrent.Store(int32(call(u.ID, "/cloud/resend").Code))
		http.Error(w, "private-response", 503)
	}))
	defer receiver.Close()
	g.callbacks = receiver.Client()
	m := f.merchant
	m.Domains = []string{strings.TrimPrefix(receiver.URL, "https://")}
	var err error
	m.Key, err = g.sealSecret(m.Key)
	require.NoError(t, err)
	exec("UPDATE merchants SET data=$1 WHERE id=$2", encode(m), m.PID)
	o := Order{Summary: Summary{PID: m.PID, Trade: "trade1", Out: "ref1", Created: time.Now().Unix(), State: "paid", Pay: "1.23", Upstream: "private-upstream"}, Attempts: maxCallbackAttempts - 1, Token: "private-token", NotifyURL: receiver.URL + "/private-path"}
	exec(`INSERT INTO orders(trade,pid,merchant_ref,token,created,shop,reserved,due,revision,data) VALUES($1,$2,$3,$4,$5,'fixture',123,0,0,$6)`, o.Trade, o.PID, o.Out, o.Token, o.Created, encode(o))
	for _, p := range []string{"/cloud/resend", "/cloud/check"} {
		require.Equal(t, 404, call("other", p).Code)
	}
	require.Equal(t, 400, call(u.ID, "/cloud/check").Code)
	require.Equal(t, 502, call(u.ID, "/cloud/resend").Code)
	require.Equal(t, 409, int(concurrent.Load()))
	saved, err := g.order("trade=$1", o.Trade)
	require.NoError(t, err)
	require.Zero(t, saved.Due)
	require.Equal(t, "failed", saved.Notify)
	state := call(u.ID, "/cloud/state")
	require.Equal(t, 200, state.Code)
	body := state.Body.String()
	for _, v := range []string{"private-", m.Key, f.merchant.Key, f.shop.Token} {
		require.NotContains(t, body, v)
	}
	for _, v := range []string{`"total":"1.23"`, `"status":503`, `"reason":"http_error"`, `"attempt":12`} {
		require.Contains(t, body, v)
	}
	for _, path := range []string{"/cloud/orders", "/cloud/logs"} {
		require.Contains(t, call(u.ID, path+"?q=trade1").Body.String(), "trade1")
		for _, suffix := range []string{"?page=2", "?q=trade", "?q=%25"} {
			require.Contains(t, call(u.ID, path+suffix).Body.String(), "[]")
		}
		require.Contains(t, call("other", path).Body.String(), "[]")
	}
	require.Contains(t, call(u.ID, "/cloud/orders?q=ref1").Body.String(), "trade1")
	exec("UPDATE callback_logs SET created=0")
	require.Contains(t, call(u.ID, "/cloud/logs").Body.String(), "[]")
}
