// SPDX-License-Identifier: LicenseRef-SelenPay-Community-1.0
package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strings"
	"time"
)

const (
	sessionName = "__Host-SelenPay"
	sessionTTL  = 8 * time.Hour
)

// Changing the administrator token invalidates sessions across all replicas.
func (g *Gateway) sessionDigest(value string) string {
	mac := hmac.New(sha256.New, []byte(g.adminToken))
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

func sessionCookie(value string, expires time.Time) *http.Cookie {
	c := &http.Cookie{Name: sessionName, Value: value, Path: "/", Expires: expires, MaxAge: int(sessionTTL.Seconds()), HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode}
	if value == "" {
		c.MaxAge = -1
	}
	return c
}

// The reverse proxy must preserve Host and overwrite X-Forwarded-Proto.
// Only the configured public HTTPS origin can submit administration forms.
func (g *Gateway) adminOrigin(r *http.Request) bool {
	return (r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https") && strings.EqualFold("https://"+r.Host, g.origin)
}

func (g *Gateway) adminAccess(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !g.adminOrigin(r) {
			respond(w, 403, result{"msg": "请使用配置的 HTTPS 管理地址"})
			return
		}
		if r.Method == http.MethodPost {
			media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || media != "application/json" || r.Header.Get("Origin") != g.origin {
				respond(w, 403, result{"msg": "管理请求来源或格式无效"})
				return
			}
		}
		var digest string
		if c, err := r.Cookie(sessionName); err == nil && len(c.Value) == 64 {
			digest = g.sessionDigest(c.Value)
		}
		now := time.Now()
		switch r.URL.Path {
		case "/admin/login":
			var in struct {
				Token string `json:"token"`
			}
			if json.NewDecoder(r.Body).Decode(&in) != nil || !equal(g.adminToken, in.Token) {
				respond(w, 401, result{"msg": "管理员令牌无效"})
				return
			}
			value := secret(32)
			expires := now.Add(sessionTTL)
			if err := g.createSession(digest, g.sessionDigest(value), now.Unix(), expires.Unix()); err != nil {
				respond(w, 503, result{"msg": "无法创建登录会话"})
				return
			}
			http.SetCookie(w, sessionCookie(value, expires))
			respond(w, 200, result{"ok": true})
		case "/admin/logout":
			if _, err := g.db.Exec("DELETE FROM admin_sessions WHERE digest=$1", digest); err != nil {
				respond(w, 503, result{"msg": "会话注销失败，请重试"})
				return
			}
			http.SetCookie(w, sessionCookie("", time.Unix(1, 0)))
			respond(w, 200, result{"ok": true})
		default:
			if digest != "" {
				var expires int64
				err := g.db.QueryRow("SELECT expires FROM admin_sessions WHERE digest=$1", digest).Scan(&expires)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					respond(w, 503, result{"msg": "无法验证登录会话"})
					return
				}
				if err == nil && expires > now.Unix() {
					next(w, r)
					return
				}
			}
			respond(w, 401, result{"msg": "请重新登录"})
		}
	}
}

func (g *Gateway) createSession(old, digest string, now, expires int64) error {
	tx, err := g.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM admin_sessions WHERE digest=$1 OR expires<=$2", old, now); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO admin_sessions(digest,expires) VALUES($1,$2)", digest, expires); err != nil {
		return err
	}
	return tx.Commit()
}
