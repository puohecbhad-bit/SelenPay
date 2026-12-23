// SPDX-License-Identifier: LicenseRef-SelenPay-Community-1.0
// Adapted from the iroha-new-api Shuzifa overlay.

package shuzifa

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	htmlparser "golang.org/x/net/html"
)

const (
	checkoutBodyLimit = 2 << 20
	checkoutUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36"
)

var (
	alipayContent  = regexp.MustCompile(`^https://qr\.alipay\.com/[A-Za-z0-9_]+$`)
	alipayLinks    = regexp.MustCompile(`https://qr\.alipay\.com/[^\s"'<>\\]+`)
	alipayAppLinks = regexp.MustCompile(`alipays://[^\s"'<>\\]+`)
)

// CheckoutQR starts at the fresh checkout page. URLs, response contents and
// transport errors stay private because any of them can contain credentials.
func (c *Client) CheckoutQR(ctx context.Context, payURL, code string) (content, kind string, err error) {
	if code != "WeixinNative" && code != "WeixinJspay" && code != "AlipayPc" {
		return "", "", errors.New("unsupported checkout channel")
	}
	target, parseErr := url.Parse(payURL)
	base, baseErr := url.Parse(c.baseURL)
	if parseErr != nil || baseErr != nil || !checkoutHTTPS(target) || base.Hostname() == "" || !strings.EqualFold(target.Hostname(), base.Hostname()) {
		return "", "", errors.New("checkout URL rejected")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	client, err := c.newCheckout()
	if err != nil {
		return "", "", errors.New("checkout client unavailable")
	}
	redirects := 0
	raw, err := checkoutPage(ctx, client, target, base.Hostname(), nil, &redirects)
	if err != nil {
		return "", "", err
	}
	if code == "WeixinNative" || code == "WeixinJspay" {
		tokenizer := htmlparser.NewTokenizer(strings.NewReader(raw))
		for {
			tokenType := tokenizer.Next()
			if tokenType == htmlparser.ErrorToken {
				break
			}
			if tokenType != htmlparser.StartTagToken && tokenType != htmlparser.SelfClosingTagToken {
				continue
			}
			token := tokenizer.Token()
			if token.Data != "img" {
				continue
			}
			for _, attr := range token.Attr {
				if attr.Key != "src" {
					continue
				}
				imageURL, err := url.Parse(attr.Val)
				if err != nil || !strings.HasSuffix(imageURL.Path, "/generateQrcode.html") {
					continue
				}
				// Query.Get removes the first layer; the upstream payload has two layers.
				value, err := url.QueryUnescape(imageURL.Query().Get("str"))
				if err != nil {
					continue
				}
				if code == "WeixinNative" {
					if strings.HasPrefix(value, "weixin://wxpay/") {
						return value, "wechat", nil
					}
					continue
				}
				// JSPay's QR payload is the shop-hosted cashier URL rather than a
				// weixin:// scheme. Accept only the channel's HTTPS cashier path on
				// the configured shop.
				target, err := url.Parse(value)
				if err == nil && checkoutHTTPS(target) && target.User == nil && strings.EqualFold(target.Hostname(), base.Hostname()) && target.Path == "/payApi/WeixinJspay/pay.html" {
					return value, "wechat", nil
				}
			}
		}
		return "", "", errors.New("checkout QR not found")
	}
	action, fields, err := alipayForm(raw)
	if err != nil {
		return "", "", err
	}
	raw, err = checkoutPage(ctx, client, action, base.Hostname(), fields, &redirects)
	if err != nil {
		return "", "", err
	}
	if value, ok := findAlipayQR(raw); ok {
		return value, "alipay", nil
	}
	return "", "", errors.New("checkout QR not found")
}

// findAlipayQR scans the common unescaped case without copying the complete
// checkout page. The fallback keeps the previous entity-decoding behavior for
// pages that encode a URL through HTML entities.
func findAlipayQR(raw string) (string, bool) {
	if value, ok := findAlipayQRInText(raw); ok {
		return value, true
	}
	if strings.IndexByte(raw, '&') == -1 {
		return "", false
	}
	return findAlipayQRInText(html.UnescapeString(raw))
}

func findAlipayQRInText(raw string) (string, bool) {
	for offset := 0; offset < len(raw); {
		match := alipayLinks.FindStringIndex(raw[offset:])
		if match == nil {
			break
		}
		candidate := html.UnescapeString(raw[offset+match[0] : offset+match[1]])
		if alipayContent.MatchString(candidate) {
			return candidate, true
		}
		offset += match[1]
	}
	for offset := 0; offset < len(raw); {
		match := alipayAppLinks.FindStringIndex(raw[offset:])
		if match == nil {
			break
		}
		candidate := html.UnescapeString(raw[offset+match[0] : offset+match[1]])
		appURL, err := url.Parse(candidate)
		if err == nil && alipayContent.MatchString(appURL.Query().Get("qrcode")) {
			return appURL.Query().Get("qrcode"), true
		}
		offset += match[1]
	}
	return "", false
}

func checkoutHTTPS(target *url.URL) bool {
	return target != nil && target.Scheme == "https" && target.Hostname() != "" && target.User == nil
}

// checkoutPage allows GET redirects to the base host and Alipay subdomains. The
// initial page and signed form POST share the overall deadline and redirect budget.
func checkoutPage(ctx context.Context, client httpDoer, target *url.URL, baseHost string, fields url.Values, redirects *int) (string, error) {
	method, payload := http.MethodGet, ""
	if fields != nil {
		method, payload = http.MethodPost, fields.Encode()
	}
	for {
		if strings.Contains(target.Query().Get("errorCode"), "FISHING_RISK") {
			return "", errors.New("checkout risk rejection")
		}
		req, err := http.NewRequestWithContext(ctx, method, target.String(), strings.NewReader(payload))
		if err != nil {
			return "", errors.New("checkout request rejected")
		}
		req.Header.Set("User-Agent", checkoutUserAgent)
		req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8")
		req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Referer", "https://"+baseHost+"/")
			req.Header.Set("Origin", "https://"+baseHost)
		}
		resp, err := client.Do(req)
		if err != nil {
			return "", errors.New("checkout request failed")
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, checkoutBodyLimit+1))
		_ = resp.Body.Close()
		if readErr != nil || len(raw) > checkoutBodyLimit {
			return "", errors.New("checkout response unreadable or too large")
		}
		switch resp.StatusCode {
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
			next, err := resp.Location()
			if err != nil || !checkoutHTTPS(next) || (!strings.HasSuffix(strings.ToLower(next.Hostname()), ".alipay.com") && !strings.EqualFold(next.Hostname(), baseHost)) {
				return "", errors.New("checkout redirect rejected")
			}
			if *redirects >= 6 {
				return "", errors.New("checkout redirect limit exceeded")
			}
			*redirects++
			if resp.StatusCode == http.StatusSeeOther || ((resp.StatusCode == http.StatusMovedPermanently || resp.StatusCode == http.StatusFound) && method == http.MethodPost) {
				method, payload = http.MethodGet, ""
			}
			// Never forward a signed form to another redirect target.
			if method == http.MethodPost {
				return "", errors.New("checkout form redirect rejected")
			}
			target = next
		case http.StatusOK:
			if strings.Contains(string(raw), "FISHING_RISK") {
				return "", errors.New("checkout risk rejection")
			}
			return string(raw), nil
		default:
			return "", fmt.Errorf("checkout returned unsuccessful status: %d", resp.StatusCode)
		}
	}
}

func alipayForm(raw string) (*url.URL, url.Values, error) {
	tokenizer := htmlparser.NewTokenizer(strings.NewReader(raw))
	fields := make(url.Values)
	var action *url.URL
	inForm := false
	for {
		tokenType := tokenizer.Next()
		if tokenType == htmlparser.ErrorToken {
			break
		}
		token := tokenizer.Token()
		if tokenType == htmlparser.EndTagToken && token.Data == "form" && inForm {
			break
		}
		if tokenType != htmlparser.StartTagToken && tokenType != htmlparser.SelfClosingTagToken {
			continue
		}
		attrs := make(map[string]string, len(token.Attr))
		for _, attr := range token.Attr {
			attrs[attr.Key] = attr.Val
		}
		if token.Data == "form" && attrs["id"] == "alipaysubmit" {
			var err error
			action, err = url.Parse(attrs["action"])
			if err != nil || !checkoutHTTPS(action) || !strings.EqualFold(action.Hostname(), "openapi.alipay.com") || !strings.EqualFold(attrs["method"], "POST") {
				return nil, nil, errors.New("checkout form rejected")
			}
			inForm = true
		}
		if inForm && token.Data == "input" && strings.EqualFold(attrs["type"], "hidden") && attrs["name"] != "" {
			fields.Add(attrs["name"], attrs["value"])
		}
	}
	if action == nil || len(fields) == 0 {
		return nil, nil, errors.New("checkout form missing")
	}
	return action, fields, nil
}
