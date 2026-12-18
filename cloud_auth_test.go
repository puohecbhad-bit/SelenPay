package main

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func TestCloudAuthLifecycle(t *testing.T) {
	t.Setenv("SMTP_HOST", "")
	t.Setenv("RESEND_API_KEY", "")
	t.Setenv("RESEND_FROM", "")
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	g := &Gateway{db: db}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(cloudSchema + authSchema + billingSchema + capSchema)
	exec("INSERT INTO cloud_codes(digest,plan,days,valid_until) VALUES($1,'free',0,$2)", billingDigest("invite"), time.Now().Unix()+3600)
	var cookie *http.Cookie
	call := func(op, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		if op != "logout" && op != "config" {
			body = withProof(t, db, body)
		}
		r := httptest.NewRequest("POST", "/cloud/"+op, strings.NewReader(body))
		if op == "config" {
			r.Method = "GET"
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		g.cloudAuth(w, r)
		if w.Code != status {
			t.Fatalf("%s: %d %s", op, w.Code, w.Body)
		}
		return w
	}
	const login = `{"email":"A@example.com","password":"long password"}`
	if !strings.Contains(call("config", "", 200).Body.String(), `"email_enabled":false`) {
		t.Fatal("SMTP enabled")
	}
	call("register", login, 503)
	call("register", `{"email":"a@example.com","password":"long password","code":"invite"}`, 503)
	pass, err := bcrypt.GenerateFromPassword([]byte("long password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO cloud_challenges VALUES('a@example.com','verify',$1,$2,$3)", authDigest("first"), encode(registrationProof{TermsVersion: policyVersion, PrivacyVersion: policyVersion, AcknowledgedAt: time.Now().Unix(), PasswordHash: string(pass)}), time.Now().Unix()+60)
	w := call("verify", `{"email":"a@example.com","code":"first"}`, 200)
	if len(w.Result().Cookies()) != 0 {
		t.Fatal("unexpected session")
	}
	var uid, hash, digest string
	if err = db.QueryRow("SELECT id,password FROM cloud_users WHERE email='a@example.com'").Scan(&uid, &hash); err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte("long password")) != nil {
		t.Fatal("password storage", err)
	}
	valid := func(want bool) {
		t.Helper()
		r := httptest.NewRequest("GET", "/cloud/state", nil)
		r.AddCookie(cookie)
		if u, ok := g.cloudUser(r); ok != want || ok && u.ID != uid {
			t.Fatalf("session valid=%v", ok)
		}
	}
	cookie = call("login", login, 200).Result().Cookies()[0]
	if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
		t.Fatal("cookie flags")
	}
	if err = db.QueryRow("SELECT digest FROM cloud_sessions").Scan(&digest); err != nil || digest != authDigest(cookie.Value) {
		t.Fatal("session storage", err)
	}
	valid(true)
	exec("UPDATE cloud_users SET disabled=1")
	valid(false)
	exec("UPDATE cloud_users SET disabled=0")
	call("logout", "{}", 200)
	valid(false)
	cookie = call("login", login, 200).Result().Cookies()[0]
	exec("INSERT INTO cloud_challenges VALUES('a@example.com','reset',$1,$2,$3)", authDigest("resetcode"), uid, time.Now().Unix()+60)
	const reset = `{"email":"a@example.com","password":"new password","code":"resetcode"}`
	call("reset", reset, 200)
	valid(false)
	call("reset", reset, 400)
	call("login", login, 401)
	cookie = call("login", `{"email":"a@example.com","password":"new password"}`, 200).Result().Cookies()[0]
	valid(true)
	exec("UPDATE cloud_sessions SET expires=0")
	valid(false)
	exec("INSERT INTO cloud_codes(digest,plan,days,valid_until) VALUES($1,'free',0,$2)", billingDigest("second"), time.Now().Unix()+3600)
	exec("INSERT INTO cloud_challenges VALUES('b@example.com','verify',$1,$2,$3)", authDigest("verifycode"), encode(registrationProof{PasswordHash: hash, InviteDigest: billingDigest("second"), TermsVersion: policyVersion, PrivacyVersion: policyVersion, AcknowledgedAt: time.Now().Unix()}), time.Now().Unix()+60)
	const verify = `{"email":"b@example.com","code":"verifycode"}`
	call("verify", verify, 200)
	call("verify", verify, 400)
	call("forgot", login, 400)
	if !g.authAllow("test", 1, 600) || g.authAllow("test", 1, 601) || !g.authAllow("test", 1, 1200) {
		t.Fatal("rate limit window")
	}
}
