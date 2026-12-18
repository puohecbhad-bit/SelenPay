package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

var resendClient = &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (m authMailer) sendResend(to, purpose, code string) error {
	action := "注册验证"
	if purpose == "reset" {
		action = "重置密码"
	}
	msg := result{
		"from": "SelenPay Cloud <" + m.resendFrom + ">", "to": []string{to}, "subject": "SelenPay Cloud · " + action,
		"text": fmt.Sprintf("你的%s验证码为 %s，15 分钟内有效。请勿将验证码转发给他人。如非本人操作，请忽略此邮件。", action, code),
		"html": fmt.Sprintf(`<div style="background:#000;color:#eee;padding:36px;font:16px/1.6 sans-serif"><div style="max-width:480px;margin:auto"><strong>☾　SelenPay Cloud</strong><h2 style="margin-top:40px">%s</h2><p>请在 SelenPay 页面输入以下验证码。</p><p style="font: bold 23px monospace;letter-spacing:2px;padding:16px 0;border-block:1px solid #333">%s</p><p style="font-size:14px;color:#bbb">验证码 15 分钟内有效。请勿转发给他人。如非本人操作，请忽略此邮件。</p></div></div>`, action, code),
	}
	req, err := http.NewRequest("POST", "https://api.resend.com/emails", strings.NewReader(encode(msg)))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+m.resendKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", authDigest(to+purpose+code))
	resp, err := resendClient.Do(req)
	if err != nil {
		return errors.New("resend unavailable")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8192))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("resend status %d", resp.StatusCode)
	}
	return nil
}

type registrationProof struct {
	PasswordHash, InviteDigest   string
	TermsVersion, PrivacyVersion string
	AcknowledgedAt               int64
}
