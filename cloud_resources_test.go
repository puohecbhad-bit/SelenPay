package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCloudResourceLifecycle(t *testing.T) {
	db, err := openDB(":memory:")
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(cloudSchema + resourceSchema + "INSERT INTO cloud_users(id,email,password) VALUES('a','a@example.org','x'),('b','b@example.org','x')")
	require.NoError(t, err)
	g := &Gateway{db: db, adminToken: secret(32)}
	post := func(uid, path string, in any, status int) result {
		t.Helper()
		w := httptest.NewRecorder()
		g.cloudResources(w, httptest.NewRequest("POST", "/cloud/"+path, strings.NewReader(encode(in))), cloudAccount{ID: uid, Plan: "free"})
		require.Equal(t, status, w.Code, w.Body.String())
		var out result
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	s := Shop{Name: "shop", Base: cloudShopBase + "/", Goods: "goods", Token: "sensitive", Channel: "4", Rate: "0", Minimum: "0", Single: "0", Daily: "0"}
	post("a", "shop", s, 400)
	s.Base = cloudShopBase
	out := post("a", "shop", s, 200)
	require.NotContains(t, out, "token")
	post("a", "shop", s, 400)
	other := post("b", "shop", s, 200)
	s.ID = out["id"].(string)
	post("b", "shop", s, 400)
	post("b", "probe", s, 400)
	s.Token = ""
	post("a", "shop", s, 200)
	raw, err := readConfig[Shop](db, "shops", s.ID)
	require.NoError(t, err)
	require.NotEqual(t, "sensitive", raw.Token)
	plain, err := g.openSecret(raw.Token)
	require.NoError(t, err)
	require.Equal(t, "sensitive", plain)
	m := Merchant{Name: "app", Methods: []string{"wxpay"}, Domains: []string{"example.org"}, Shops: []string{s.ID}}
	post("a", "app", m, 400)
	var txt string
	lookup := func(_ context.Context, name string) ([]string, error) {
		require.Equal(t, "_selenpay.example.org.", name)
		return []string{txt}, nil
	}
	challenge, err := g.domainChallenge(t.Context(), "a", "example.org", lookup)
	require.NoError(t, err)
	require.Equal(t, false, challenge["verified"])
	txt = challenge["value"].(string)
	verified, err := g.domainChallenge(t.Context(), "a", "example.org", lookup)
	require.NoError(t, err)
	require.Equal(t, true, verified["verified"])
	m.Shops[0] = other["id"].(string)
	post("a", "app", m, 400)
	post("b", "app", m, 400)
	m.Shops[0] = s.ID
	m.NotifyURL = "http://example.org"
	post("a", "app", m, 400)
	m.NotifyURL = "https://example.org/notify"
	app := post("a", "app", m, 200)
	require.NotEmpty(t, app["key"])
	post("a", "app", m, 400)
	m.PID = app["pid"].(string)
	m.Key = "injected"
	require.NotContains(t, post("a", "app", m, 200), "key")
	old, err := readConfig[Merchant](db, "merchants", m.PID)
	require.NoError(t, err)
	require.NotEqual(t, app["key"], old.Key)
	plain, err = g.openSecret(old.Key)
	require.NoError(t, err)
	require.Equal(t, app["key"], plain)
	m.Rotate = true
	post("b", "app", m, 400)
	rotated := post("a", "app", m, 200)
	require.NotEmpty(t, rotated["key"])
	require.NotEqual(t, app["key"], rotated["key"])
	require.False(t, g.saveResource(t.Context(), "a", "merchants", m.PID, encode(old), old))
}
