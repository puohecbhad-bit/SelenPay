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

func TestCloudShopPlatforms(t *testing.T) {
	f := setup(t)
	db := f.g.db
	_, err := db.Exec("INSERT INTO cloud_users(id,email,password,plan,expires) VALUES('a','a@example.org','x','pro',4102444800)")
	require.NoError(t, err)
	save := func(s Shop, status int) string {
		t.Helper()
		r := httptest.NewRequest("POST", "/cloud/shop", strings.NewReader(encode(s)))
		w := httptest.NewRecorder()
		f.g.cloudResources(w, r, cloudAccount{ID: "a"})
		require.Equal(t, status, w.Code, w.Body.String())
		var item Shop
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &item))
		return item.ID
	}
	s := f.shop
	s.ID = ""
	s.Name = "CatFK"
	s.PrincipalLimit = "99.99"
	s.Base = catFKBase
	s.Channel = "5"
	for _, bad := range []string{"http://catfk.com/shopApi", "https://catfk.com.invalid/shopApi", "https://catfk.com/shopApi?target=x", "https://catfk.com@other.invalid/shopApi"} {
		invalid := s
		invalid.Base = bad
		save(invalid, 400)
	}
	s.ID = save(s, 200)
	require.NotEmpty(t, s.ID)
	require.True(t, s.allows(9999))
	require.Greater(t, s.ceiling(9999), int64(10000))
	require.False(t, s.allows(10000))
	require.Equal(t, "wxpay", s.method())
	s.Token = ""
	s.Base = cloudShopBase
	save(s, 400)
	s.Base = catFKBase
	save(s, 200)
	stored, err := readConfig[Shop](db, "shops", s.ID)
	require.NoError(t, err)
	require.Equal(t, catFKBase, stored.Base)
	require.Equal(t, "99.99", stored.PrincipalLimit)
	plain, err := f.g.openSecret(stored.Token)
	require.NoError(t, err)
	require.Equal(t, f.shop.Token, plain)
	s.ID = ""
	s.Base = cloudShopBase
	s.Token = secret(16)
	s.Name = "Shuzifa"
	s.ID = save(s, 200)
	require.True(t, s.allows(10000))
	require.NotEqual(t, s.ID, stored.ID)
}
func TestCatFKPrincipalRouting(t *testing.T) {
	f := setup(t)
	cat := f.shop
	cat.ID = "cat"
	cat.Base = catFKBase
	cat.Priority = -1
	cat.PrincipalLimit = "50"
	cat.Daily = "0"
	require.True(t, storeConfig(f.g.db, "shops", cat.ID, cat, ""))
	_, err := f.g.db.Exec("DELETE FROM shops WHERE id=$1", f.shop.ID)
	require.NoError(t, err)
	o := Order{Summary: Summary{PID: f.merchant.PID, Money: "100.00", Type: "wxpay", Out: "boundary", Trade: "test"}}
	_, err = f.g.create(t.Context(), o)
	require.ErrorIs(t, err, errCatFKLimit)
	// The independent mock shop accepts the request when bound as fallback.
	f.shop.Daily = "0"
	require.True(t, storeConfig(f.g.db, "shops", f.shop.ID, f.shop, ""))
	_, err = f.g.create(t.Context(), o)
	require.ErrorIs(t, err, errUnknown) // fixture intentionally quotes a mismatched final total
	require.EqualValues(t, 1, f.calls.Load())
	got, err := f.g.order("trade=$1", o.Trade)
	require.NoError(t, err)
	require.Equal(t, "fixture", got.Shop)
}

func TestCatFKStoreSpecificPrincipalLimit(t *testing.T) {
	for _, tc := range []struct {
		base, raw, want string
		valid           bool
		max             int64
	}{
		{catFKBase, "", "", true, 0}, {catFKBase, "0.00", "", true, 0},
		{catFKBase, "25", "25.00", true, 2500}, {catFKBase, "500.25", "500.25", true, 50025},
		{catFKBase, "-1", "", false, 0}, {catFKBase, "0.001", "", false, 0},
		{cloudShopBase, "25", "", true, 0},
	} {
		s := Shop{Base: tc.base, PrincipalLimit: tc.raw, Rate: "2.8", Minimum: "0"}
		require.Equal(t, tc.valid, s.normalizePrincipalLimit())
		if !tc.valid {
			continue
		}
		require.Equal(t, tc.want, s.PrincipalLimit)
		if tc.max == 0 {
			require.True(t, s.allows(100000))
			continue
		}
		require.True(t, s.allows(tc.max))
		require.Greater(t, s.ceiling(tc.max), tc.max)
		require.False(t, s.allows(tc.max+1))
	}
}
