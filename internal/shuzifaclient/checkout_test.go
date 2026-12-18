// SPDX-License-Identifier: LicenseRef-SelenPay-Community-1.0
// Adapted from the iroha-new-api Shuzifa overlay.

package shuzifa_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"selenpay/internal/shuzifaclient"
)

type checkoutTransport func(*http.Request) (*http.Response, error)

func (f checkoutTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestShuzifaCheckoutQR(t *testing.T) {
	const wechat = "weixin://wxpay/bizpayurl?pr=sample"
	wechatPage := `<img class="code" src="/payApi/common/generateQrcode.html?str=` + url.QueryEscape(url.QueryEscape(wechat)) + `">`
	const jspay = "https://shop.test/payApi/WeixinJspay/pay.html?trade_no=private-order"
	jspayPage := `<img class="code" src="/payApi/common/generateQrcode.html?str=` + url.QueryEscape(url.QueryEscape(jspay)) + `">`
	const alipay = "https://qr.alipay.com/upx_sample123"
	const form = `<form id='alipaysubmit' action='https://openapi.alipay.com/gateway.do?charset=UTF-8' method='POST'><input type='hidden' name='biz_content' value='{&quot;subject&quot;:&quot;A&amp;B&quot;}'/><input type='hidden' name='sign' value='private-sign'/></form>`
	for _, tc := range []struct {
		name, code, page, final, payURL, action, redirect, initialRedirect, want, kind, wantErr string
		hops, requests, redirectStatus, status                                                  int
		transportError                                                                          bool
	}{
		{name: "wechat double encoding", code: "WeixinNative", page: wechatPage, want: wechat, kind: "wechat", requests: 1},
		{name: "wechat jspay URL QR", code: "WeixinJspay", page: jspayPage, want: jspay, kind: "wechat", requests: 1},
		{name: "wechat jspay foreign host", code: "WeixinJspay", page: `<img src='/payApi/common/generateQrcode.html?str=https%253A%252F%252Fevil.test%252Fpay'>`, requests: 1},
		{name: "wechat jspay shop root path", code: "WeixinJspay", page: `<img src='/payApi/common/generateQrcode.html?str=` + url.QueryEscape(url.QueryEscape("https://shop.test/")) + `'>`, requests: 1},
		{name: "wechat same host redirect", code: "WeixinNative", initialRedirect: "https://SHOP.TEST/payApi/WeixinNative/pay.html?trade_no=private-order", page: wechatPage, want: wechat, kind: "wechat", requests: 2},
		{name: "wechat missing", code: "WeixinNative", page: `<p>No QR</p>`, requests: 1},
		{name: "wechat invalid scheme", code: "WeixinNative", page: `<img src='/payApi/common/generateQrcode.html?str=https%253A%252F%252Fevil.test'>`, requests: 1},
		{name: "alipay same host redirect and complete chain", initialRedirect: "/payApi/AlipayPc/pay.html?trade_no=private-order", want: alipay, kind: "alipay", requests: 5},
		{name: "alipay app link fallback", final: `<a href='alipays://platformapi/startApp?appId=20000067&amp;qrcode=` + url.QueryEscape(alipay) + `'>Pay</a>`, want: alipay, kind: "alipay", requests: 4},
		{name: "form action credentials redacted", action: "https://evil.test/private-sign", requests: 1},
		{name: "non https form action", action: "http://openapi.alipay.com/gateway", requests: 1},
		{name: "redirect path credentials redacted", initialRedirect: "https://alipay.com.evil.test/private-order?token=private-order#private-fragment", wantErr: "checkout redirect rejected", requests: 1},
		{name: "redirect userinfo redacted", redirect: "https://private-user:private-pass@excashier.alipay.com/pay?token=private-order#private-fragment", wantErr: "checkout redirect rejected", requests: 2},
		{name: "non https redirect", redirect: "http://excashier.alipay.com/pay?token=private-order", wantErr: "checkout redirect rejected", requests: 2},
		{name: "six redirects shared across initial page and form", initialRedirect: "/payApi/AlipayPc/pay.html", hops: 5, want: alipay, kind: "alipay", requests: 8},
		{name: "seventh shared redirect rejected", initialRedirect: "/payApi/AlipayPc/pay.html", hops: 6, wantErr: "checkout redirect limit exceeded", requests: 8},
		{name: "form redirect back to shop uses GET", redirect: "https://SHOP.TEST/paid?token=private-order", want: alipay, kind: "alipay", requests: 3},
		{name: "form preserving redirect back to shop rejected", redirect: "https://shop.test/paid?token=private-order", redirectStatus: http.StatusTemporaryRedirect, wantErr: "checkout form redirect rejected", requests: 2},
		{name: "form preserving redirect to alipay rejected", redirectStatus: http.StatusPermanentRedirect, wantErr: "checkout form redirect rejected", requests: 2},
		{name: "risk redirect", redirect: "https://excashier.alipay.com/home/error.htm?errorCode=FISHING_RISK&payOrderId=private-order", requests: 2},
		{name: "risk response", final: `FISHING_RISK ` + alipay, requests: 4},
		{name: "missing token", final: `<html>No QR</html>`, requests: 4},
		{name: "invalid token", final: `<div>https://qr.alipay.com/upx-invalid</div>`, requests: 4},
		{name: "invalid token suffix", final: `<div>https://qr.alipay.com/upx_valid?extra=bad</div>`, requests: 4},
		{name: "oversized initial response", page: strings.Repeat("x", (2<<20)+1), requests: 1},
		{name: "oversized final response", final: strings.Repeat("x", (2<<20)+1), requests: 4},
		{name: "pay URL path credentials redacted", payURL: "http://shop.test/private-order", requests: 0},
		{name: "pay URL host credentials redacted", payURL: "https://private-sign.evil.test/pay", requests: 0},
		{name: "transport error redacted", payURL: "https://shop.test/pay?token=private-order", transportError: true, wantErr: "checkout request failed", requests: 1},
		{name: "unsuccessful status redacted", payURL: "https://shop.test/pay?token=private-order", status: http.StatusServiceUnavailable, wantErr: "checkout returned unsuccessful status: 503", requests: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := tc.code
			if code == "" {
				code = "AlipayPc"
			}
			payURL := tc.payURL
			if payURL == "" {
				payURL = "https://shop.test/pay"
			}
			calls, gatewayCalls := 0, 0
			jar, err := cookiejar.New(nil)
			require.NoError(t, err)
			initial, _ := url.Parse("https://shop.test")
			jar.SetCookies(initial, []*http.Cookie{{Name: "shared", Value: "must-not-be-used"}})
			client := newTestClient(t, shuzifa.Config{BaseURL: "https://shop.test/shopApi", HTTPClient: &http.Client{Jar: jar, Transport: checkoutTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				deadline, ok := r.Context().Deadline()
				assert.True(t, ok)
				assert.LessOrEqual(t, time.Until(deadline), 15*time.Second)
				assert.NotEmpty(t, r.UserAgent())
				recorder := httptest.NewRecorder()
				switch strings.ToLower(r.URL.Hostname()) {
				case "shop.test":
					assert.Equal(t, http.MethodGet, r.Method)
					body, err := io.ReadAll(r.Body)
					require.NoError(t, err)
					assert.Empty(t, body)
					assert.Empty(t, r.Header.Get("Content-Type"))
					if calls == 1 {
						assert.Empty(t, r.Cookies())
					} else {
						assert.Equal(t, "checkout=session", r.Header.Get("Cookie"))
					}
					if tc.transportError {
						return nil, fmt.Errorf("transport failure %s private-sign", r.URL)
					}
					if tc.status != 0 {
						recorder.WriteHeader(tc.status)
						break
					}
					http.SetCookie(recorder, &http.Cookie{Name: "checkout", Value: "session", Path: "/", Domain: "shop.test", Secure: true})
					if r.URL.Path == "/pay" && tc.initialRedirect != "" {
						recorder.Header().Set("Location", tc.initialRedirect)
						recorder.WriteHeader(http.StatusFound)
						break
					}
					if r.URL.Path == "/paid" {
						_, _ = recorder.WriteString(`<div>` + alipay + `</div>`)
						break
					}
					page := tc.page
					if page == "" {
						page = form
					}
					if tc.action != "" {
						page = strings.ReplaceAll(page, "https://openapi.alipay.com/gateway.do?charset=UTF-8", tc.action)
					}
					_, _ = recorder.WriteString(page)
				case "openapi.alipay.com":
					gatewayCalls++
					assert.Empty(t, r.Cookies())
					assert.Equal(t, http.MethodPost, r.Method)
					require.NoError(t, r.ParseForm())
					assert.Equal(t, `{"subject":"A&B"}`, r.PostForm.Get("biz_content"))
					assert.Equal(t, "private-sign", r.PostForm.Get("sign"))
					assert.Equal(t, "application/x-www-form-urlencoded", r.Header.Get("Content-Type"))
					assert.Equal(t, "https://shop.test/", r.Referer())
					assert.Equal(t, "https://shop.test", r.Header.Get("Origin"))
					http.SetCookie(recorder, &http.Cookie{Name: "chain", Value: "present", Domain: "alipay.com", Path: "/", Secure: true})
					next := "https://unitradeprod.alipay.com/appAssign.htm?hop=1"
					if tc.redirect != "" {
						next = tc.redirect
					}
					recorder.Header().Set("Location", next)
					status := tc.redirectStatus
					if status == 0 {
						status = http.StatusFound
					}
					recorder.WriteHeader(status)
				case "unitradeprod.alipay.com", "excashier.alipay.com":
					assert.Equal(t, http.MethodGet, r.Method)
					cookie, err := r.Cookie("chain")
					require.NoError(t, err)
					assert.Equal(t, "present", cookie.Value)
					assert.Equal(t, "chain=present", r.Header.Get("Cookie"))
					hop := 1
					_, _ = fmt.Sscan(r.URL.Query().Get("hop"), &hop)
					hops := tc.hops
					if hops == 0 {
						hops = 2
					}
					if hop < hops {
						recorder.Header().Set("Location", fmt.Sprintf("https://excashier.alipay.com/standard/auth.htm?payOrderId=private-order&hop=%d", hop+1))
						recorder.WriteHeader(http.StatusFound)
					} else {
						final := tc.final
						if final == "" {
							final = `<div>` + alipay + `</div>`
						}
						_, _ = recorder.WriteString(final)
					}
				default:
					t.Fatalf("unexpected outbound host %s", r.URL.Hostname())
				}
				response := recorder.Result()
				response.Request = r
				return response, nil
			})}})
			content, kind, err := client.CheckoutQR(context.Background(), payURL, code)
			if tc.want == "" {
				require.Error(t, err)
				for _, secret := range []string{"private-sign", "private-order", "private-user", "private-pass", "private-fragment", "?", "#"} {
					assert.NotContains(t, err.Error(), secret)
				}
				if tc.wantErr != "" {
					assert.EqualError(t, err, tc.wantErr)
				}
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.want, content)
			assert.Equal(t, tc.kind, kind)
			assert.Equal(t, tc.requests, calls)
			if code == "AlipayPc" && tc.requests > 1 {
				assert.Equal(t, 1, gatewayCalls)
			}
		})
	}
}
