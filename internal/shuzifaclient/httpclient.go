// SPDX-License-Identifier: LicenseRef-SelenPay-Community-1.0
// Adapted from the iroha-new-api Shuzifa overlay.

package shuzifa

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	fingerprinthttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"
)

const maxRequestBodyBytes = 1 << 20

// httpDoer is the request surface shared by the standard library client used
// in tests and the browser-fingerprint client used against live shops.
type httpDoer interface {
	Do(*http.Request) (*http.Response, error)
}

// browserClient adapts a Chrome-fingerprint TLS client to net/http. Some shops
// reject Go and curl TLS handshakes while accepting browser handshakes; the
// adapter keeps the rest of the shop client unchanged.
type browserClient struct {
	client tls_client.HttpClient
}

func newBrowserClient(timeout time.Duration, jar tls_client.CookieJar, proxyURL string) (*browserClient, error) {
	proxyURL = strings.TrimSpace(proxyURL)
	if proxyURL != "" {
		parsed, err := url.Parse(proxyURL)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return nil, errors.New("shuzifa: invalid proxy configuration")
		}
	}
	options := []tls_client.HttpClientOption{
		tls_client.WithTimeoutSeconds(int(timeout.Seconds())),
		tls_client.WithClientProfile(profiles.Chrome_152),
		tls_client.WithNotFollowRedirects(),
	}
	if jar != nil {
		options = append(options, tls_client.WithCookieJar(jar))
	}
	if proxyURL != "" {
		options = append(options, tls_client.WithProxyUrl(proxyURL))
	}
	client, err := tls_client.NewHttpClient(tls_client.NewNoopLogger(), options...)
	if err != nil {
		return nil, err
	}
	return &browserClient{client: client}, nil
}

// Do copies the request into the browser client, preserving headers, context,
// body and host. The response is converted back to net/http so callers retain
// their existing redirect, cookie and body-limit handling.
func (c *browserClient) Do(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, errors.New("shuzifa: invalid request")
	}
	var body []byte
	if req.Body != nil {
		var err error
		body, err = io.ReadAll(io.LimitReader(req.Body, maxRequestBodyBytes+1))
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
		if len(body) > maxRequestBodyBytes {
			return nil, errors.New("shuzifa: request body too large")
		}
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	fReq, err := fingerprinthttp.NewRequestWithContext(req.Context(), req.Method, req.URL.String(), reader)
	if err != nil {
		return nil, err
	}
	for key, values := range req.Header {
		for _, value := range values {
			fReq.Header.Add(key, value)
		}
	}
	if req.Host != "" {
		fReq.Host = req.Host
	}
	fResp, err := c.client.Do(fReq)
	if err != nil {
		return nil, err
	}
	return &http.Response{
		Status:           fResp.Status,
		StatusCode:       fResp.StatusCode,
		Proto:            fResp.Proto,
		ProtoMajor:       fResp.ProtoMajor,
		ProtoMinor:       fResp.ProtoMinor,
		Header:           http.Header(fResp.Header),
		Body:             fResp.Body,
		ContentLength:    fResp.ContentLength,
		TransferEncoding: fResp.TransferEncoding,
		Uncompressed:     fResp.Uncompressed,
		Request:          req,
	}, nil
}
