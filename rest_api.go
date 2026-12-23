package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type restCreatePaymentRequest struct {
	OutTradeNo string `json:"out_trade_no"`
	Type       string `json:"type"`
	Money      string `json:"money"`
	Name       string `json:"name"`
	NotifyURL  string `json:"notify_url,omitempty"`
	ReturnURL  string `json:"return_url,omitempty"`
	Param      string `json:"param,omitempty"`
}

type restMerchantAuth struct {
	merchant Merchant
	snapshot string
}

func restHasControlOrWhitespace(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	})
}

func (g *Gateway) restAuthenticate(w http.ResponseWriter, r *http.Request) (restMerchantAuth, bool) {
	unauthorized := func() (restMerchantAuth, bool) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="SelenPay"`)
		respond(w, http.StatusUnauthorized, result{"error": result{"code": "unauthorized", "message": "商户认证失败"}})
		return restMerchantAuth{}, false
	}

	header := r.Header.Get("Authorization")
	if header == "" || strings.ContainsFunc(header, unicode.IsControl) {
		return unauthorized()
	}
	header = strings.TrimSpace(header)
	separator := strings.IndexFunc(header, unicode.IsSpace)
	if separator <= 0 || !strings.EqualFold(header[:separator], "Bearer") {
		return unauthorized()
	}
	credential := strings.TrimSpace(header[separator:])
	if credential == "" || restHasControlOrWhitespace(credential) {
		return unauthorized()
	}
	pid, key, ok := strings.Cut(credential, ":")
	if !ok || pid == "" || key == "" || restHasControlOrWhitespace(pid) || restHasControlOrWhitespace(key) || pid == subscriptionPID {
		return unauthorized()
	}

	m, err := readConfig[Merchant](g.db, "merchants", pid)
	snapshot := encode(m)
	if err == nil {
		m.Key, err = g.openSecret(m.Key)
	}
	if err != nil || !equal(m.Key, key) {
		return unauthorized()
	}
	return restMerchantAuth{merchant: m, snapshot: snapshot}, true
}

func restError(w http.ResponseWriter, status int, code, message string) {
	respond(w, status, result{"error": result{"code": code, "message": message}})
}

func restDecodeCreateRequest(r *http.Request, req *restCreatePaymentRequest) error {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || !strings.EqualFold(media, "application/json") {
		return errRestUnsupportedMedia
	}

	dec := json.NewDecoder(r.Body)
	var raw json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return errRestInvalidJSON
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' || !utf8.Valid(raw) {
		return errRestInvalidJSON
	}
	inner := json.NewDecoder(bytes.NewReader(raw))
	token, err := inner.Token()
	if err != nil || token != json.Delim('{') {
		return errRestInvalidJSON
	}
	seen := make(map[string]bool)
	for inner.More() {
		token, err := inner.Token()
		key, ok := token.(string)
		if err != nil || !ok || seen[key] {
			return errRestInvalidJSON
		}
		seen[key] = true

		var value string
		token, err = inner.Token()
		if err != nil {
			return errRestInvalidJSON
		}
		value, ok = token.(string)
		if !ok {
			return errRestInvalidJSON
		}
		switch key {
		case "out_trade_no":
			req.OutTradeNo = value
		case "type":
			req.Type = value
		case "money":
			req.Money = value
		case "name":
			req.Name = value
		case "notify_url":
			req.NotifyURL = value
		case "return_url":
			req.ReturnURL = value
		case "param":
			req.Param = value
		default:
			return errRestInvalidJSON
		}
	}
	if _, err := inner.Token(); err != nil {
		return errRestInvalidJSON
	}
	if err := inner.Decode(&struct{}{}); err != io.EOF {
		return errRestInvalidJSON
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errRestInvalidJSON
	}
	return nil
}

var (
	errRestUnsupportedMedia = errors.New("unsupported media type")
	errRestInvalidJSON      = errors.New("invalid json")
)

func restValidText(s string, extra string) bool {
	return utf8.ValidString(s) && !strings.ContainsAny(s, "\x00\r\n"+extra)
}

func restValidateCreateRequest(req *restCreatePaymentRequest, m Merchant) bool {
	if fen(req.Money) <= 0 || !orderID.MatchString(req.OutTradeNo) || !slices.Contains(m.Methods, req.Type) {
		return false
	}
	if !restValidText(req.Name, "") || strings.TrimSpace(req.Name) == "" || len(req.Name) > 256 {
		return false
	}
	if !restValidText(req.Param, "&=") || len(req.Param) > 512 || strings.TrimSpace(req.Param) != req.Param {
		return false
	}
	if m.Fixed || req.NotifyURL == "" {
		req.NotifyURL = m.NotifyURL
	}
	if m.Fixed || req.ReturnURL == "" {
		req.ReturnURL = m.ReturnURL
	}
	if !restValidText(req.NotifyURL, "") || !restValidText(req.ReturnURL, "") {
		return false
	}
	return allowedURL(req.NotifyURL, m) && (req.ReturnURL == "" || allowedURL(req.ReturnURL, m))
}

func restPaymentResponse(g *Gateway, o Order) result {
	expires := o.Created + 900
	state := o.State
	if state == "pending" && time.Now().Unix() >= expires {
		state = "expired"
	}

	payURL, qrCode, qrImageURL, checkoutURL := "", "", "", ""
	if state == "pending" {
		payURL = g.origin + "/cashier/" + o.Token
		qrCode = o.QR
		if o.QR != "" {
			qrImageURL = g.origin + "/qr/" + o.Token
		}
		checkoutURL = o.Checkout
	}

	var paidAt *int64
	if o.PaidAt != 0 {
		paidAt = &o.PaidAt
	}
	return result{
		"pid":          o.PID,
		"trade_no":     o.Trade,
		"out_trade_no": o.Out,
		"name":         o.Name,
		"type":         o.Type,
		"state":        state,
		"money":        o.Money,
		"fee":          o.Fee,
		"pay_amount":   o.Pay,
		"param":        o.Param,
		"pay_url":      payURL,
		"qr_code":      qrCode,
		"qr_image_url": qrImageURL,
		"checkout_url": checkoutURL,
		"created_at":   o.Created,
		"expires_at":   expires,
		"paid_at":      paidAt,
	}
}

func (g *Gateway) restCreatePayment(w http.ResponseWriter, r *http.Request) {
	auth, ok := g.restAuthenticate(w, r)
	if !ok {
		return
	}
	if !auth.merchant.Enabled {
		restError(w, http.StatusForbidden, "merchant_disabled", "商户已停用")
		return
	}

	var req restCreatePaymentRequest
	if err := restDecodeCreateRequest(r, &req); err != nil {
		if errors.Is(err, errRestUnsupportedMedia) {
			restError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "仅支持 application/json")
		} else {
			restError(w, http.StatusBadRequest, "invalid_request", "请求参数无效")
		}
		return
	}
	if !restValidateCreateRequest(&req, auth.merchant) {
		restError(w, http.StatusBadRequest, "invalid_request", "订单参数无效")
		return
	}

	now := time.Now()
	o := Order{
		app:         &auth.merchant,
		appSnapshot: auth.snapshot,
		Summary: Summary{
			PID:     auth.merchant.PID,
			Out:     req.OutTradeNo,
			Trade:   now.UTC().Format("20060102150405") + secret(8),
			Money:   amount(fen(req.Money)),
			Type:    req.Type,
			Name:    req.Name,
			Created: now.Unix(),
			Notify:  "waiting",
		},
		Token:     secret(24),
		NotifyURL: req.NotifyURL,
		ReturnURL: req.ReturnURL,
		Param:     req.Param,
	}
	o, err := g.create(r.Context(), o)
	if err != nil {
		restCreateError(w, err)
		return
	}
	respond(w, http.StatusOK, restPaymentResponse(g, o))
}

func restCreateError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errUnknown):
		restError(w, http.StatusConflict, "order_pending_verification", "订单状态待核实")
	case errors.Is(err, errCatFKLimit):
		restError(w, http.StatusUnprocessableEntity, "principal_limit_exceeded", "订单本金超过店铺保证金额度")
	case errors.Is(err, errScope):
		restError(w, http.StatusForbidden, "quota_or_scope_unavailable", "商户额度或支付范围不可用")
	case errors.Is(err, errOrderConflict), errors.Is(err, errOrderFinished):
		restError(w, http.StatusConflict, "order_conflict", err.Error())
	default:
		restError(w, http.StatusUnprocessableEntity, "create_failed", "无法建单，请检查订单号、商品数量、店铺和限额")
	}
}

func (g *Gateway) restGetPayment(w http.ResponseWriter, r *http.Request) {
	auth, ok := g.restAuthenticate(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !orderID.MatchString(id) {
		restError(w, http.StatusBadRequest, "invalid_id", "订单号无效")
		return
	}
	q, parseErr := url.ParseQuery(r.URL.RawQuery)
	if parseErr != nil {
		restError(w, http.StatusBadRequest, "invalid_query", "查询方式无效")
		return
	}
	values, present := q["by"]
	if present && (len(values) != 1 || (values[0] != "trade_no" && values[0] != "out_trade_no")) {
		restError(w, http.StatusBadRequest, "invalid_query", "查询方式无效")
		return
	}
	by := ""
	if present {
		by = values[0]
	}

	var (
		o   Order
		err error
	)
	switch by {
	case "out_trade_no":
		o, err = g.order("pid=$1 AND merchant_ref=$2", auth.merchant.PID, id)
	default:
		o, err = g.order("pid=$1 AND trade=$2", auth.merchant.PID, id)
		if by == "" && errors.Is(err, sql.ErrNoRows) {
			o, err = g.order("pid=$1 AND merchant_ref=$2", auth.merchant.PID, id)
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		restError(w, http.StatusNotFound, "not_found", "订单不存在")
		return
	}
	if err != nil {
		restError(w, http.StatusInternalServerError, "query_failed", "订单查询失败")
		return
	}
	if liveConfirmable(o, time.Now().Unix()) {
		o = g.refreshOrder(r.Context(), o)
	}
	if o.State == "unknown" || o.State == "creating" {
		restError(w, http.StatusConflict, "order_pending_verification", "订单状态待核实")
		return
	}
	respond(w, http.StatusOK, restPaymentResponse(g, o))
}
