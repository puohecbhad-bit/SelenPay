package main

import (
	"database/sql"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

func withProof(t *testing.T, db *sql.DB, raw string) string {
	t.Helper()
	var body result
	require.NoError(t, json.Unmarshal([]byte(raw), &body))
	proof := secret(24)
	_, err := db.Exec("INSERT INTO cap_once VALUES($1,$2)", authDigest("proof:"+proof), time.Now().Unix()+60)
	require.NoError(t, err)
	body["cap_token"] = proof
	return encode(body)
}

type testMailTransport func(*http.Request) (*http.Response, error)

func (f testMailTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestCapAndMail(t *testing.T) {
	t.Setenv("RESEND_API_KEY", "test-local")
	t.Setenv("RESEND_FROM", "test@example.test")
	db, err := openDB(":memory:")
	require.NoError(t, err)
	defer db.Close()
	g := Gateway{db: db, origin: "https://test.example", adminToken: secret(32)}
	h := g.handler()
	var lastCode string
	sends := 0
	old := resendClient
	defer func() { resendClient = old }()
	resendClient = &http.Client{Transport: testMailTransport(func(r *http.Request) (*http.Response, error) {
		require.Equal(t, "https://api.resend.com/emails", r.URL.String())
		require.Equal(t, "Bearer test-local", r.Header.Get("Authorization"))
		var mail struct {
			Text string
			To   []string
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&mail))
		require.Equal(t, []string{"tester@example.test"}, mail.To)
		lastCode = regexp.MustCompile("[A-Z2-7]{16}").FindString(mail.Text)
		require.NotEmpty(t, lastCode)
		sends++
		return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
	})}
	postAuth := func(op, raw string, status int) {
		t.Helper()
		req := httptest.NewRequest("POST", g.origin+"/cloud/"+op, strings.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", g.origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, w.Body.String())
	}
	_, err = db.Exec("INSERT INTO cloud_codes(digest,plan,days,valid_until) VALUES($1,'starter',30,$2)", billingDigest("invite"), time.Now().Unix()+3600)
	require.NoError(t, err)
	body := result{"email": "tester@example.test", "password": "this is a test"}
	for _, op := range []string{"register", "verify", "login", "forgot", "reset"} {
		postAuth(op, encode(body), 400)
	}
	postAuth("register", withProof(t, db, encode(body)), 400)
	body["terms_version"] = policyVersion
	body["privacy_version"] = "expired"
	postAuth("register", withProof(t, db, encode(body)), 400)
	body["privacy_version"] = policyVersion
	require.Zero(t, sends)
	raw := withProof(t, db, encode(body))
	postAuth("register", raw, 200)
	postAuth("register", raw, 400)
	require.Equal(t, 1, sends)
	var n int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM cloud_codes WHERE used_by IS NULL").Scan(&n))
	require.Equal(t, 1, n)
	body["code"] = lastCode
	postAuth("verify", withProof(t, db, encode(body)), 200)
	var plan string
	require.NoError(t, db.QueryRow("SELECT plan FROM cloud_users WHERE email=$1", body["email"]).Scan(&plan))
	require.Equal(t, "free", plan)
	var versions string
	require.NoError(t, db.QueryRow("SELECT object FROM cloud_audit WHERE action='register.policies' AND uid=(SELECT id FROM cloud_users WHERE email=$1)", body["email"]).Scan(&versions))
	require.JSONEq(t, encode(result{"terms_accepted": policyVersion, "privacy_read": policyVersion}), versions)
	postAuth("verify", withProof(t, db, encode(body)), 400)
	postAuth("forgot", withProof(t, db, encode(body)), 200)
	require.Equal(t, 2, sends)
	body["code"] = lastCode
	body["password"] = "updated password"
	postAuth("reset", withProof(t, db, encode(body)), 200)
	postAuth("login", withProof(t, db, encode(body)), 200)
}
