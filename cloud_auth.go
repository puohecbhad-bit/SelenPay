package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

const authSchema = `
CREATE TABLE IF NOT EXISTS cloud_sessions(uid TEXT NOT NULL,digest TEXT PRIMARY KEY,expires BIGINT NOT NULL);
CREATE INDEX IF NOT EXISTS cloud_sessions_uid ON cloud_sessions(uid);
CREATE INDEX IF NOT EXISTS cloud_sessions_exp ON cloud_sessions(expires);
CREATE TABLE IF NOT EXISTS cloud_challenges(email TEXT NOT NULL,purpose TEXT NOT NULL,digest TEXT NOT NULL,payload TEXT NOT NULL,expires BIGINT NOT NULL,PRIMARY KEY(email,purpose));
CREATE INDEX IF NOT EXISTS cloud_challenges_exp ON cloud_challenges(expires);
CREATE TABLE IF NOT EXISTS cloud_throttle(bucket TEXT PRIMARY KEY,hits INTEGER NOT NULL,expires BIGINT NOT NULL);
CREATE INDEX IF NOT EXISTS cloud_throttle_exp ON cloud_throttle(expires);`

const policyVersion = "2026-12-19"
const cloudCookie = "__Host-selenpay"
const cloudLifetime = 7 * 24 * 3600

func authDigest(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func (g *Gateway) cloudUser(r *http.Request) (cloudAccount, bool) {
	c, err := r.Cookie(cloudCookie)
	if err != nil || c.Value == "" {
		return cloudAccount{}, false
	}
	var uid string
	if g.db.QueryRow("SELECT uid FROM cloud_sessions WHERE digest=$1 AND expires>$2", authDigest(c.Value), time.Now().Unix()).Scan(&uid) != nil {
		return cloudAccount{}, false
	}
	u, err := loadAccount(g.db, uid)
	return u, err == nil && !u.Disabled
}

// Fixed windows shared by all instances. Never trust client-supplied forwarding headers.
func (g *Gateway) authAllow(key string, limit int, now int64) bool {
	res, err := g.db.Exec(`INSERT INTO cloud_throttle(bucket,hits,expires) VALUES($1,1,$2)
 ON CONFLICT(bucket) DO UPDATE SET hits=cloud_throttle.hits+1 WHERE cloud_throttle.hits<$3`, authDigest(fmt.Sprintf("%d/%s", now/600, key)), (now/600+1)*600, limit)
	if err != nil {
		return false
	}
	n, err := res.RowsAffected()
	return err == nil && n == 1
}

func authAddress(s string) bool {
	a, err := mail.ParseAddress(s)
	return len(s) <= 254 && err == nil && a.Address == s && !strings.ContainsAny(s, "\r\n")
}

type authMailer struct{ host, port, user, pass, from, resendKey, resendFrom string }

func cloudMailer() authMailer {
	m := authMailer{os.Getenv("SMTP_HOST"), os.Getenv("SMTP_PORT"), os.Getenv("SMTP_USER"), os.Getenv("SMTP_PASSWORD"), os.Getenv("SMTP_FROM"), os.Getenv("RESEND_API_KEY"), os.Getenv("RESEND_FROM")}
	if m.port == "" {
		m.port = "587"
	}
	return m
}
func (m authMailer) enabled() bool {
	if m.resendKey != "" || m.resendFrom != "" {
		return m.resendKey != "" && authAddress(m.resendFrom)
	}
	return m.host != "" && authAddress(m.from) && (m.user == "") == (m.pass == "")
}
func (m authMailer) send(to, subject, code string) error {
	if m.resendKey != "" {
		return m.sendResend(to, subject, code)
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(m.host, m.port), 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	cfg := &tls.Config{ServerName: m.host, MinVersion: tls.VersionTLS12}
	if m.port == "465" {
		conn = tls.Client(conn, cfg)
	}
	c, err := smtp.NewClient(conn, m.host)
	if err != nil {
		return err
	}
	defer c.Close()
	if m.port != "465" {
		if err = c.StartTLS(cfg); err != nil {
			return err
		}
	}
	if m.user != "" {
		if err = c.Auth(smtp.PlainAuth("", m.user, m.pass, m.host)); err != nil {
			return err
		}
	}
	if err = c.Mail(m.from); err != nil {
		return err
	}
	if err = c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(w, "From: %s\r\nTo: %s\r\nSubject: SelenPay Cloud %s\r\n\r\nYour %s code (valid for 15 minutes): %s\r\n", m.from, to, subject, subject, code); err != nil {
		return err
	}
	return w.Close()
}

func (g *Gateway) issueChallenge(m authMailer, email, purpose, payload string) error {
	code := rand.Text()[:16]
	digest := authDigest(code)
	_, err := g.db.Exec(`INSERT INTO cloud_challenges(email,purpose,digest,payload,expires) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(email,purpose) DO UPDATE SET digest=$3,payload=$4,expires=$5`, email, purpose, digest, payload, time.Now().Unix()+900)
	if err != nil {
		return err
	}
	if err = m.send(email, purpose, code); err != nil {
		g.db.Exec("DELETE FROM cloud_challenges WHERE email=$1 AND purpose=$2 AND digest=$3", email, purpose, digest)
	}
	return err
}

func (g *Gateway) cloudAuth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	reply := func(status int, msg string) { respond(w, status, result{"msg": msg}) }
	fail := func() { reply(500, "服务暂时不可用") }
	m := cloudMailer()
	op := strings.TrimPrefix(r.URL.Path, "/cloud/")
	if op == "config" {
		respond(w, 200, result{"email_enabled": m.enabled(), "invite_required": false, "cap_enabled": true})
		return
	}
	cookie := func(token string, age int) {
		http.SetCookie(w, &http.Cookie{Name: cloudCookie, Value: token, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: age})
	}
	if op == "logout" {
		if c, err := r.Cookie(cloudCookie); err == nil {
			if _, err = g.db.Exec("DELETE FROM cloud_sessions WHERE digest=$1", authDigest(c.Value)); err != nil {
				fail()
				return
			}
		}
		cookie("", -1)
		reply(200, "已退出")
		return
	}
	var in struct {
		Email, Password, Code string
		TermsVersion          string `json:"terms_version"`
		PrivacyVersion        string `json:"privacy_version"`
		CapToken              string `json:"cap_token"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		reply(400, "请求格式错误")
		return
	}
	if !g.takeCap("proof", in.CapToken) {
		reply(400, "请完成人机验证后重试")
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	code := strings.TrimSpace(in.Code)
	if !authAddress(email) {
		reply(400, "邮箱格式错误")
		return
	}
	now := time.Now().Unix()
	ip := clientAddress(r)
	var err error
	limit := 10
	if op == "forgot" || op == "register" {
		limit = 4
	}
	if !g.authAllow("ip/"+ip, 120, now) || !g.authAllow(op+"/"+email, limit, now) {
		reply(429, "请求过于频繁，请稍后再试")
		return
	}
	for _, table := range []string{"cloud_throttle", "cloud_sessions", "cloud_challenges"} {
		g.db.Exec("DELETE FROM "+table+" WHERE expires<=$1", now)
	}
	var uid, hash, inviteDigest string
	switch op {
	case "login":
		err = g.db.QueryRow("SELECT id,password FROM cloud_users WHERE email=$1 AND disabled=0", email).Scan(&uid, &hash)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			fail()
			return
		}
		if err != nil {
			hash = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
		}
		if len(in.Password) > 72 || bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil || uid == "" {
			reply(401, "邮箱或密码错误")
			return
		}
		token := rand.Text()
		// Serialize session creation with password resets.
		tx, e := g.db.Begin()
		if e != nil {
			fail()
			return
		}
		defer tx.Rollback()
		res, e := tx.Exec("UPDATE cloud_users SET password=password WHERE id=$1 AND password=$2 AND disabled=0", uid, hash)
		if e != nil {
			fail()
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			reply(401, "请重新登录")
			return
		}
		if _, e = tx.Exec("INSERT INTO cloud_sessions(uid,digest,expires) VALUES($1,$2,$3)", uid, authDigest(token), now+cloudLifetime); e != nil || tx.Commit() != nil {
			fail()
			return
		}
		cookie(token, cloudLifetime)
		reply(200, "登录成功")
		return
	case "forgot":
		if !m.enabled() {
			reply(400, "未开启邮件服务")
			return
		}
		err = g.db.QueryRow("SELECT id FROM cloud_users WHERE email=$1 AND disabled=0", email).Scan(&uid)
		if err == nil {
			g.issueChallenge(m, email, "reset", uid)
		} else if !errors.Is(err, sql.ErrNoRows) {
			fail()
			return
		}
		reply(200, "如邮箱已注册，请查收重置码")
		return
	case "register", "reset":
		if op == "register" && !m.enabled() {
			reply(503, "邮箱验证暂不可用，请稍后注册")
			return
		}
		if op == "register" && (in.TermsVersion != policyVersion || in.PrivacyVersion != policyVersion) {
			reply(400, "请刷新注册页，阅读并同意最新服务条款、确认已阅读隐私政策")
			return
		}
		if utf8.RuneCountInString(in.Password) < 12 || len(in.Password) > 72 {
			reply(400, "密码至少 12 个字符，最多 72 字节")
			return
		}
		b, e := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
		if e != nil {
			fail()
			return
		}
		hash = string(b)
		if op == "register" {
			if !g.authAllow("registration/"+ip, 12, now) || !g.authAllow("outgoing-registration", 200, now) {
				reply(429, "发送过于频繁，请稍后重试")
				return
			}
			if g.issueChallenge(m, email, "verify", encode(registrationProof{PasswordHash: hash, TermsVersion: in.TermsVersion, PrivacyVersion: in.PrivacyVersion, AcknowledgedAt: now})) != nil {
				fail()
				return
			}
			reply(200, "请查收邮箱验证码")
			return
		}
	case "verify":
	default:
		http.NotFound(w, r)
		return
	}
	tx, err := g.db.Begin()
	if err != nil {
		fail()
		return
	}
	defer tx.Rollback()
	var pending registrationProof
	if op != "register" {
		var payload string
		err = tx.QueryRow("DELETE FROM cloud_challenges WHERE email=$1 AND purpose=$2 AND digest=$3 AND expires>$4 RETURNING payload", email, op, authDigest(code), time.Now().Unix()).Scan(&payload)
		if errors.Is(err, sql.ErrNoRows) {
			reply(400, "验证码无效或已过期")
			return
		}
		if err != nil {
			fail()
			return
		}
		if op == "reset" {
			uid = payload
			res, e := tx.Exec("UPDATE cloud_users SET password=$1 WHERE id=$2 AND email=$3 AND disabled=0", hash, uid, email)
			if e != nil {
				fail()
				return
			}
			if n, _ := res.RowsAffected(); n != 1 {
				reply(400, "账号不可用")
				return
			}
			if _, e = tx.Exec("DELETE FROM cloud_sessions WHERE uid=$1", uid); e != nil || tx.Commit() != nil {
				fail()
				return
			}
			g.audit(uid, "reset", "")
			reply(200, "密码已重置，请重新登录")
			return
		}
		if json.Unmarshal([]byte(payload), &pending) != nil || pending.PasswordHash == "" || pending.TermsVersion != policyVersion || pending.PrivacyVersion != policyVersion || pending.AcknowledgedAt <= 0 {
			reply(400, "请重新注册")
			return
		}
		hash, inviteDigest = pending.PasswordHash, pending.InviteDigest
	}
	uid = rand.Text()
	res, err := tx.Exec("INSERT INTO cloud_users(id,email,password) VALUES($1,$2,$3) ON CONFLICT(email) DO NOTHING", uid, email, hash)
	if err != nil {
		fail()
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		reply(409, "邮箱已注册")
		return
	}
	if _, err = tx.Exec("INSERT INTO cloud_audit(uid,action,object,created) VALUES($1,$2,$3,$4)", uid, "register.policies", encode(result{"terms_accepted": pending.TermsVersion, "privacy_read": pending.PrivacyVersion}), pending.AcknowledgedAt); err != nil {
		fail()
		return
	}
	if inviteDigest != "" {
		if err = redeemDigest(tx, uid, inviteDigest); err != nil {
			reply(400, "旧激活码已失效，请重新注册")
			return
		}
	}
	if tx.Commit() != nil {
		fail()
		return
	}
	g.audit(uid, "register", "")
	reply(200, "注册成功，请登录")
}

func clientAddress(r *http.Request) string {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	// The local reverse proxy overwrites this header. Direct clients cannot opt in.
	if os.Getenv("TRUST_LOCAL_PROXY") == "1" && net.ParseIP(ip).IsLoopback() {
		if forwarded := net.ParseIP(r.Header.Get("X-Forwarded-For")); forwarded != nil {
			ip = forwarded.String()
		}
	}
	return ip
}
