package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type checkinTestClient struct {
	g      *Gateway
	h      http.Handler
	uid    string
	token  string
	cookie *http.Cookie
}

func newCheckinTestClient(t *testing.T, now time.Time) *checkinTestClient {
	t.Helper()
	db, err := openDB(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	uid := "checkin-user"
	token := "checkin-session"
	_, err = db.Exec("INSERT INTO cloud_users(id,email,password) VALUES($1,$2,'unused')", uid, uid+"@example.test")
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO cloud_sessions(uid,digest,expires) VALUES($1,$2,$3)", uid, authDigest(token), time.Now().Unix()+86400)
	require.NoError(t, err)
	g := &Gateway{db: db, origin: "https://gateway.test", adminToken: secret(32), now: func() time.Time { return now }, checkinRoll: func() (int, error) { return 5, nil }}
	return &checkinTestClient{g: g, h: g.handler(), uid: uid, token: token, cookie: &http.Cookie{Name: cloudCookie, Value: token}}
}

func (c *checkinTestClient) request(t *testing.T, method, path, body string, loggedIn bool) (*httptest.ResponseRecorder, result) {
	t.Helper()
	req := httptest.NewRequest(method, c.g.origin+path, strings.NewReader(body))
	req.Header.Set("Origin", c.g.origin)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if loggedIn {
		req.AddCookie(c.cookie)
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	var out result
	if rec.Body.Len() > 0 {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	}
	return rec, out
}

func TestCheckinFirstStateAndValidation(t *testing.T) {
	now := time.Date(2026, time.December, 23, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	c := newCheckinTestClient(t, now)
	rec, _ := c.request(t, "POST", "/cloud/checkin", `null`, true)
	require.Equal(t, 400, rec.Code)

	rec, out := c.request(t, "POST", "/cloud/checkin", `{}`, true)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Equal(t, "签到成功，随机获得 5 单当月收单额度", out["msg"])
	require.EqualValues(t, 5, out["bonus"])
	require.EqualValues(t, 35, out["quota"])
	require.EqualValues(t, 30, out["base_quota"])
	require.EqualValues(t, 5, out["bonus_quota"])
	checkin := out["checkin"].(map[string]any)
	require.Equal(t, true, checkin["checked_in"])
	require.Equal(t, "2026-12-23", checkin["today"])
	require.EqualValues(t, 1, checkin["min_reward"])
	require.EqualValues(t, 10, checkin["max_reward"])
	require.EqualValues(t, 5, checkin["today_bonus"])
	require.EqualValues(t, 5, checkin["month_bonus"])
	require.EqualValues(t, 1, checkin["month_days"])
	require.EqualValues(t, 1, checkin["streak"])

	var action, object string
	require.NoError(t, c.g.db.QueryRow("SELECT action,object FROM cloud_audit WHERE uid=$1 AND action='checkin'", c.uid).Scan(&action, &object))
	require.Equal(t, "checkin", action)
	require.Equal(t, "2026-12-23 +5", object)

	rec, out = c.request(t, "GET", "/cloud/state", "", true)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.EqualValues(t, 35, out["quota"])
	require.EqualValues(t, 30, out["base_quota"])
	require.EqualValues(t, 5, out["bonus_quota"])
	require.EqualValues(t, 5, out["checkin"].(map[string]any)["month_bonus"])

	rec, out = c.request(t, "POST", "/cloud/checkin", `{}`, true)
	require.Equal(t, 409, rec.Code, rec.Body.String())
	require.Equal(t, "今日已签到，明天再来", out["msg"])
	require.EqualValues(t, 35, out["quota"])
	require.EqualValues(t, 5, out["bonus_quota"])
	require.EqualValues(t, 5, out["checkin"].(map[string]any)["today_bonus"])
	rec, _ = c.request(t, "POST", "/cloud/checkin", `{"extra":true}`, true)
	require.Equal(t, 400, rec.Code)
	rec, _ = c.request(t, "POST", "/cloud/checkin", `{} trailing`, true)
	require.Equal(t, 400, rec.Code)
	rec, _ = c.request(t, "POST", "/cloud/checkin", `{}`, false)
	require.Equal(t, 401, rec.Code)

	_, err := c.g.db.Exec("UPDATE cloud_users SET plan='starter',expires=$1 WHERE id=$2", now.Add(-time.Hour).Unix(), c.uid)
	require.NoError(t, err)
	rec, out = c.request(t, "POST", "/cloud/checkin", `{}`, true)
	require.Equal(t, 403, rec.Code, rec.Body.String())
	require.Equal(t, "当前套餐已过期或不可用，无法签到", out["msg"])
}

func TestCheckinConcurrentOnlyOneWins(t *testing.T) {
	now := time.Date(2026, time.December, 23, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	c := newCheckinTestClient(t, now)
	var wg sync.WaitGroup
	type response struct {
		code int
		out  result
	}
	responses := make(chan response, 12)
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec, out := c.request(t, "POST", "/cloud/checkin", `{}`, true)
			responses <- response{rec.Code, out}
		}()
	}
	wg.Wait()
	close(responses)
	wins, duplicates := 0, 0
	var winner result
	duplicateResponses := []result{}
	for response := range responses {
		switch response.code {
		case 200:
			wins++
			winner = response.out
		case 409:
			duplicates++
			duplicateResponses = append(duplicateResponses, response.out)
		default:
			t.Fatalf("unexpected concurrent status %d", response.code)
		}
	}
	require.Equal(t, 1, wins)
	require.Equal(t, 11, duplicates)
	require.NotNil(t, winner)
	require.EqualValues(t, 5, winner["bonus"])
	require.EqualValues(t, 5, winner["checkin"].(map[string]any)["today_bonus"])
	for _, duplicate := range duplicateResponses {
		checkin := duplicate["checkin"].(map[string]any)
		require.Equal(t, winner["bonus_quota"], duplicate["bonus_quota"])
		require.Equal(t, winner["checkin"].(map[string]any)["today_bonus"], checkin["today_bonus"])
	}
	var count, bonus int
	require.NoError(t, c.g.db.QueryRow("SELECT COUNT(*),COALESCE(SUM(bonus),0) FROM cloud_checkins WHERE uid=$1", c.uid).Scan(&count, &bonus))
	require.Equal(t, 1, count)
	require.Equal(t, 5, bonus)
}

func TestRollCheckinRewardUsesSecureRange(t *testing.T) {
	first := 0
	different := false
	for i := 0; i < 128; i++ {
		reward, err := rollCheckinReward()
		require.NoError(t, err)
		require.GreaterOrEqual(t, reward, checkinMinReward)
		require.LessOrEqual(t, reward, checkinMaxReward)
		if i == 0 {
			first = reward
		} else if reward != first {
			different = true
		}
	}
	require.True(t, different)
}

func TestCheckinRandomRewardsAccumulateAndApplyToQuota(t *testing.T) {
	location := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, time.December, 1, 12, 0, 0, 0, location)
	c := newCheckinTestClient(t, now)
	rewards := map[string]int{"2026-12-01": 3, "2026-12-02": 10, "2026-12-03": 1}
	c.g.now = func() time.Time { return now }
	c.g.checkinRoll = func() (int, error) { return rewards[checkinDay(c.g.currentTime())], nil }
	for i, expected := range []int{3, 10, 1} {
		now = time.Date(2026, time.December, i+1, 12, 0, 0, 0, location)
		rec, out := c.request(t, "POST", "/cloud/checkin", `{}`, true)
		require.Equal(t, 200, rec.Code, rec.Body.String())
		require.EqualValues(t, expected, out["bonus"])
		checkin := out["checkin"].(map[string]any)
		require.EqualValues(t, expected, checkin["today_bonus"])
		require.EqualValues(t, []int{3, 13, 14}[i], checkin["month_bonus"])
		require.EqualValues(t, i+1, checkin["month_days"])
	}
	quota, err := c.g.effectiveQuota(c.g.db, cloudAccount{ID: c.uid, Plan: "free"}, now)
	require.NoError(t, err)
	require.Equal(t, 30+14, quota)
}

func TestCheckinRejectsOutOfRangeRoll(t *testing.T) {
	now := time.Date(2026, time.December, 23, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	for _, reward := range []int{0, 11} {
		c := newCheckinTestClient(t, now)
		c.g.checkinRoll = func() (int, error) { return reward, nil }
		rec, out := c.request(t, "POST", "/cloud/checkin", `{}`, true)
		require.Equal(t, 500, rec.Code, rec.Body.String())
		require.Equal(t, "签到失败，请稍后重试", out["msg"])
		var count int
		require.NoError(t, c.g.db.QueryRow("SELECT COUNT(*) FROM cloud_checkins WHERE uid=$1", c.uid).Scan(&count))
		require.Equal(t, 0, count)
	}
}

func TestCheckinCrossesDayAndMonth(t *testing.T) {
	location := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, time.December, 31, 23, 59, 0, 0, location)
	c := newCheckinTestClient(t, now)
	call := func() result {
		rec, out := c.request(t, "POST", "/cloud/checkin", `{}`, true)
		require.Equal(t, 200, rec.Code, rec.Body.String())
		return out
	}
	call()
	now = time.Date(2027, time.January, 1, 0, 0, 0, 0, location)
	c.g.now = func() time.Time { return now }
	out := call()
	checkin := out["checkin"].(map[string]any)
	require.Equal(t, "2027-01-01", checkin["today"])
	require.EqualValues(t, 5, checkin["month_bonus"])
	require.EqualValues(t, 1, checkin["month_days"])
	require.EqualValues(t, 2, checkin["streak"])
	require.EqualValues(t, 35, out["quota"])

	bonus, days, err := c.g.monthCheckinBonus(c.g.db, c.uid, now)
	require.NoError(t, err)
	require.Equal(t, 5, bonus)
	require.Equal(t, 1, days)
	var daysStored []string
	rows, err := c.g.db.Query("SELECT day FROM cloud_checkins WHERE uid=$1 ORDER BY day", c.uid)
	require.NoError(t, err)
	for rows.Next() {
		var day string
		require.NoError(t, rows.Scan(&day))
		daysStored = append(daysStored, day)
	}
	require.NoError(t, rows.Close())
	require.Equal(t, []string{"2026-12-31", "2027-01-01"}, daysStored)
}

func TestCheckinUsesTimeAfterAccountLock(t *testing.T) {
	location := time.FixedZone("UTC+8", 8*3600)
	t.Run("crosses day", func(t *testing.T) {
		before := time.Date(2026, time.December, 31, 23, 59, 59, 0, location)
		after := time.Date(2027, time.January, 1, 0, 0, 1, 0, location)
		c := newCheckinTestClient(t, before)
		calls := 0
		c.g.now = func() time.Time {
			calls++
			if calls == 1 {
				return before
			}
			return after
		}

		rec := httptest.NewRecorder()
		c.g.cloudCheckin(rec, httptest.NewRequest("POST", "/cloud/checkin", strings.NewReader(`{}`)), cloudAccount{ID: c.uid, Email: c.uid + "@example.test", Plan: "free"})
		var out result
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		require.Equal(t, 200, rec.Code, rec.Body.String())
		require.Equal(t, "2027-01-01", out["checkin"].(map[string]any)["today"])
		var day string
		var created int64
		require.NoError(t, c.g.db.QueryRow("SELECT day,created FROM cloud_checkins WHERE uid=$1", c.uid).Scan(&day, &created))
		require.Equal(t, "2027-01-01", day)
		require.Equal(t, after.Unix(), created)
	})

	t.Run("crosses expiry", func(t *testing.T) {
		before := time.Date(2026, time.December, 23, 12, 0, 0, 0, location)
		after := before.Add(time.Hour)
		c := newCheckinTestClient(t, before)
		_, err := c.g.db.Exec("UPDATE cloud_users SET plan='starter',expires=$1 WHERE id=$2", after.Unix(), c.uid)
		require.NoError(t, err)
		calls := 0
		c.g.now = func() time.Time {
			calls++
			if calls == 1 {
				return before
			}
			return after
		}

		rec := httptest.NewRecorder()
		c.g.cloudCheckin(rec, httptest.NewRequest("POST", "/cloud/checkin", strings.NewReader(`{}`)), cloudAccount{ID: c.uid, Email: c.uid + "@example.test", Plan: "starter", Expires: after.Unix()})
		var out result
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		require.Equal(t, 403, rec.Code, rec.Body.String())
		require.Equal(t, "当前套餐已过期或不可用，无法签到", out["msg"])
		var count int
		require.NoError(t, c.g.db.QueryRow("SELECT COUNT(*) FROM cloud_checkins WHERE uid=$1", c.uid).Scan(&count))
		require.Zero(t, count)
	})
}

func TestCheckinFutureDateIsIgnoredConsistently(t *testing.T) {
	db, err := openDB(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	location := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, time.December, 23, 12, 0, 0, 0, location)
	g := &Gateway{db: db, origin: "https://gateway.test", adminToken: secret(32), now: func() time.Time { return now }}
	uid := "future-checkin-user"
	shop := Shop{ID: "future-shop", Enabled: true, Channel: "4", Daily: "0", Single: "0"}
	merchant := Merchant{PID: "future-merchant", Enabled: true, Methods: []string{"wxpay"}, Shops: []string{shop.ID}}
	insert := func(query string, args ...any) {
		t.Helper()
		_, err := db.Exec(query, args...)
		require.NoError(t, err)
	}
	insert("INSERT INTO cloud_users(id,email,password) VALUES($1,$2,'unused')", uid, uid+"@example.test")
	insert("INSERT INTO merchants(id,data) VALUES($1,$2)", merchant.PID, encode(merchant))
	insert("INSERT INTO shops(id,data) VALUES($1,$2)", shop.ID, encode(shop))
	insert("INSERT INTO cloud_resources(kind,id,uid) VALUES('merchants',$1,$2),('shops',$3,$2)", merchant.PID, uid, shop.ID)
	insert("INSERT INTO cloud_checkins(uid,day,bonus,created) VALUES($1,$2,$3,$4)", uid, "2026-12-24", 7, now.Unix())

	makeOrder := func() Order {
		return Order{Summary: Summary{PID: merchant.PID, Trade: secret(12), Out: secret(12), Type: "wxpay", Created: now.Unix()}, Token: secret(16), app: &merchant, appSnapshot: encode(merchant)}
	}
	for range 30 {
		o := makeOrder()
		require.NoError(t, g.reserve(&o, shop, 100))
		o.State = "paid"
		o.PaidAt = now.Unix()
		require.NoError(t, g.save(&o))
	}

	u := cloudAccount{ID: uid, Email: uid + "@example.test", Plan: "free"}
	quota, err := g.effectiveQuota(db, u, now)
	require.NoError(t, err)
	require.Equal(t, 30, quota)
	_, err = g.routingShops(makeOrder())
	require.Error(t, err)
	tx, err := db.Begin()
	require.NoError(t, err)
	o := makeOrder()
	_, err = g.lockScope(tx, &o, shop)
	require.ErrorIs(t, err, errScope)
	require.NoError(t, tx.Rollback())

	rec := httptest.NewRecorder()
	g.cloudAdmin(rec, httptest.NewRequest("GET", "/admin/cloud", nil))
	require.Equal(t, 200, rec.Code, rec.Body.String())
	var admin result
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &admin))
	require.EqualValues(t, 30, admin["users"].([]any)[0].(map[string]any)["quota"])

	rec = httptest.NewRecorder()
	g.cloudOrders(rec, httptest.NewRequest("GET", "/cloud/state", nil), u)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	var state result
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &state))
	require.EqualValues(t, 30, state["quota"])
	require.EqualValues(t, 0, state["bonus_quota"])
	require.EqualValues(t, 0, state["checkin"].(map[string]any)["month_bonus"])
}

func TestCheckinDuplicateSkipsRandomReward(t *testing.T) {
	now := time.Date(2026, time.December, 23, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	c := newCheckinTestClient(t, now)
	rollCalls := 0
	c.g.checkinRoll = func() (int, error) {
		rollCalls++
		return 5, nil
	}
	rec, _ := c.request(t, "POST", "/cloud/checkin", `{}`, true)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Equal(t, 1, rollCalls)
	c.g.checkinRoll = func() (int, error) {
		rollCalls++
		return 0, errors.New("random source unavailable")
	}

	rec, out := c.request(t, "POST", "/cloud/checkin", `{}`, true)
	require.Equal(t, 409, rec.Code, rec.Body.String())
	require.Equal(t, "今日已签到，明天再来", out["msg"])
	require.EqualValues(t, 5, out["checkin"].(map[string]any)["today_bonus"])
	require.Equal(t, 1, rollCalls)
}

func TestCheckinQuotaAppliesToRoutingAndLock(t *testing.T) {
	db, err := openDB(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	f := &fixture{g: &Gateway{db: db, origin: "https://gateway.test", adminToken: secret(32), checkinRoll: func() (int, error) { return 5, nil }}}
	now := time.Date(2026, time.December, 23, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	f.g.now = func() time.Time { return now }
	uid := "quota-checkin-user"
	f.shop = Shop{ID: "quota-shop", Enabled: true, Channel: "4", Daily: "0", Single: "0"}
	f.merchant = Merchant{PID: "quota-merchant", Enabled: true, Methods: []string{"wxpay"}, Shops: []string{f.shop.ID}}
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := f.g.db.Exec(query, args...)
		require.NoError(t, err)
	}
	exec("INSERT INTO cloud_users(id,email,password) VALUES($1,$2,'unused')", uid, uid+"@example.test")
	m := f.merchant
	exec("INSERT INTO merchants(id,data) VALUES($1,$2)", m.PID, encode(m))
	exec("INSERT INTO shops(id,data) VALUES($1,$2)", f.shop.ID, encode(f.shop))
	exec("INSERT INTO cloud_resources(kind,id,uid) VALUES('merchants',$1,$2),('shops',$3,$2)", m.PID, uid, f.shop.ID)

	makeOrder := func() Order {
		return Order{Summary: Summary{PID: m.PID, Trade: secret(12), Out: secret(12), Type: "wxpay", Created: now.Unix()}, Token: secret(16), app: &m, appSnapshot: encode(m)}
	}
	for range 30 {
		o := makeOrder()
		require.NoError(t, f.g.reserve(&o, f.shop, 100))
		o.State = "paid"
		o.PaidAt = now.Unix()
		require.NoError(t, f.g.save(&o))
	}
	_, err = f.g.routingShops(makeOrder())
	require.Error(t, err)

	rec := httptest.NewRecorder()
	f.g.cloudCheckin(rec, httptest.NewRequest("POST", "/cloud/checkin", strings.NewReader(`{}`)), cloudAccount{ID: uid, Email: uid + "@example.test", Plan: "free"})
	require.Equal(t, 200, rec.Code, rec.Body.String())
	_, err = f.g.routingShops(makeOrder())
	require.NoError(t, err)
	for range 5 {
		o := makeOrder()
		require.NoError(t, f.g.reserve(&o, f.shop, 100))
		o.State = "paid"
		o.PaidAt = now.Unix()
		require.NoError(t, f.g.save(&o))
	}
	_, err = f.g.routingShops(makeOrder())
	require.Error(t, err)
	o := makeOrder()
	require.Error(t, f.g.reserve(&o, f.shop, 100))

	rec = httptest.NewRecorder()
	f.g.cloudAdmin(rec, httptest.NewRequest("GET", "/admin/cloud", nil))
	require.Equal(t, 200, rec.Code)
	var admin result
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &admin))
	users := admin["users"].([]any)
	row := users[0].(map[string]any)
	require.EqualValues(t, 35, row["quota"])
}
