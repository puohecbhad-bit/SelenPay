package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBillingLifecycle(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	g := &Gateway{db: db}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO cloud_users(id,email,password) VALUES('u','u@example.org','private-password')")
	call := func(path, body string, status int) string {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		w := httptest.NewRecorder()
		if path == "/cloud/redeem" {
			g.cloudRedeem(w, r, cloudAccount{ID: "u"})
		} else {
			g.cloudAdmin(w, r)
		}
		if w.Code != status {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	call("/admin/code", `{"plan":"pro","days":30,"valid_days":1,"count":101}`, 400)
	call("/admin/code", `{"plan":"pro","days":30,"valid_days":0,"count":1}`, 400)
	var batch struct{ Codes []string }
	raw := call("/admin/code", `{"plan":"pro","days":30,"valid_days":1,"count":3}`, 200)
	if json.Unmarshal([]byte(raw), &batch) != nil || len(batch.Codes) != 3 {
		t.Fatal("invalid batch")
	}
	redeem := func(i, status int) { t.Helper(); call("/cloud/redeem", `{"code":"`+batch.Codes[i]+`"}`, status) }
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err = redeemCode(tx, "u", batch.Codes[0]); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	start := time.Now().Unix()
	redeem(0, 200)
	redeem(0, 400)
	u, err := loadAccount(db, "u")
	if err != nil || u.Plan != "pro" || u.Expires < start+30*86400 {
		t.Fatal(u, err)
	}
	redeem(1, 200)
	v, err := loadAccount(db, "u")
	if err != nil || v.Expires != u.Expires+30*86400 {
		t.Fatal(v, err)
	}
	exec("INSERT INTO cloud_sessions(uid,digest,expires) VALUES('u','private-session',123)")
	call("/admin/account", `{"id":"u","disabled":true}`, 200)
	var n int
	if err = db.QueryRow("SELECT COUNT(*) FROM cloud_sessions").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	redeem(2, 400)
	call("/admin/account", `{"id":"u","disabled":false}`, 200)
	exec("UPDATE cloud_codes SET valid_until=0 WHERE digest=$1", billingDigest(batch.Codes[2]))
	redeem(2, 400)
	call("/admin/account", `{"id":"u","plan":"invalid","days":1}`, 400)
	call("/admin/account", `{"id":"u","plan":"free","days":0}`, 200)
	raw = call("/admin/cloud", "", 200)
	var list struct{ Users []map[string]any }
	if json.Unmarshal([]byte(raw), &list) != nil || len(list.Users) != 1 {
		t.Fatal(raw)
	}
	row := list.Users[0]
	if len(row) != 7 || row["email"] != "u@example.org" || row["plan"] != "free" || row["expires"] != float64(0) || row["quota"] != float64(30) || row["used"] != float64(0) || row["disabled"] != false || row["id"] != "u" {
		t.Fatal(raw)
	}
}
