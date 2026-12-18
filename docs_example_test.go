package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Exercise the published merchant sample against the real Go handlers and
// simulated upstream, without an external network, credentials, or payments.
func TestMerchantDocsExample(t *testing.T) {
	example, err := cloudFiles.ReadFile("cloudstatic/merchant.py")
	if err != nil {
		t.Skip("build frontend before testing documentation")
	}
	if _, err = exec.LookPath("python3"); err != nil {
		t.Skip("requires Python 3")
	}
	f := setup(t)
	h := f.g.handler()
	for _, path := range []string{"/terms", "/privacy", "/docs", "/docs/merchant.py"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		require.Equal(t, 200, w.Code)
		if path == "/docs/merchant.py" {
			require.Equal(t, example, w.Body.Bytes())
		} else {
			require.Contains(t, w.Body.String(), "support@selenpay.selenapi.com")
			if path != "/docs" {
				require.Contains(t, w.Body.String(), policyVersion)
			}
		}
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "merchant.py"), example, 0600))
	run := func(input []byte, args ...string) string {
		t.Helper()
		cmd := exec.Command("python3", args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "PYTHONUTF8=1", "PUBLIC_URL=" + f.g.origin, "PID=" + f.merchant.PID, "KEY=" + f.merchant.Key, "NOTIFY_URL=https://merchant.test/notify", "MONEY=10.00"}
		cmd.Stdin = bytes.NewReader(input)
		output, err := cmd.CombinedOutput()
		require.NoError(t, err, string(output))
		return strings.TrimSpace(string(output))
	}
	link, err := url.Parse(run(nil, "merchant.py", "create"))
	require.NoError(t, err)
	require.Equal(t, "/submit.php", link.Path)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", link.String(), nil))
	require.Equal(t, http.StatusSeeOther, w.Code, w.Body.String())
	o, err := f.g.order("merchant_ref=$1", link.Query().Get("out_trade_no"))
	require.NoError(t, err)
	o.State = "paid"
	o.PaidAt = time.Now().Unix()
	require.NoError(t, f.g.save(&o))
	signed, err := url.Parse(o.signedURL(o.NotifyURL, f.merchant.Key))
	require.NoError(t, err)
	params := fields{}
	for k := range signed.Query() {
		params[k] = signed.Query().Get(k)
	}
	lookup := post(h, "/api.php", url.Values{"act": {"order"}, "pid": {o.PID}, "key": {f.merchant.Key}, "trade_no": {o.Trade}, "out_trade_no": {o.Out}})
	var reply result
	require.NoError(t, json.Unmarshal(lookup.Body.Bytes(), &reply))
	run([]byte(encode([]any{params, reply})), "-c", `
import merchant as m,io,json,sys
p,reply=json.load(sys.stdin)
class Local:
    def open(self,url,body,timeout):
        assert url==m.origin+'/api.php'
        q=dict(m.parse_qsl(body.decode()))
        assert q==dict(pid=m.pid,key=m.key,trade_no=p['trade_no'],out_trade_no=p['out_trade_no'],act='order')
        return io.BytesIO(json.dumps(reply).encode())
m.build_opener=lambda *args:Local()
assert not m.accept({**p,'sign':'bad'})
reply['money']='0.01'
assert not m.accept(p)
reply['money']=p['money']
assert m.accept(p) and m.accept(p)
assert m.db.execute('select count(*) from deliveries').fetchone()[0]==1
`)
}

func TestDocumentConsentVersions(t *testing.T) {
	f := setup(t)
	g := f.g
	email := "version-check@example.test"
	code := secret(10)
	proof := registrationProof{PasswordHash: "dummy", TermsVersion: "outdated", PrivacyVersion: policyVersion, AcknowledgedAt: time.Now().Unix()}
	_, err := g.db.Exec("INSERT INTO cloud_challenges(email,purpose,digest,payload,expires) VALUES($1,'verify',$2,$3,$4)", email, authDigest(code), encode(proof), time.Now().Unix()+900)
	require.NoError(t, err)
	body := withProof(t, g.db, encode(result{"email": email, "code": code}))
	r := httptest.NewRequest("POST", g.origin+"/cloud/verify", strings.NewReader(body))
	r.Header.Set("Origin", g.origin)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	g.handler().ServeHTTP(w, r)
	require.Equal(t, 400, w.Code)
	var accounts int
	require.NoError(t, g.db.QueryRow("SELECT count(*) FROM cloud_users WHERE email=$1", email).Scan(&accounts))
	require.Zero(t, accounts)
}
