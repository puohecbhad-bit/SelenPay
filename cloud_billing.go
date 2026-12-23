package main

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const billingSchema = `
CREATE TABLE IF NOT EXISTS cloud_codes (
 digest TEXT PRIMARY KEY, plan TEXT NOT NULL, days INTEGER NOT NULL,
 valid_until BIGINT NOT NULL, used_by TEXT, used_at BIGINT
);
`

var errBillingInput = errors.New("激活码无效、已使用、已过期或套餐不适用")

func billingDigest(code string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(code)))
	return hex.EncodeToString(sum[:])
}

func billingPlan(plan string, days int) bool {
	switch plan {
	case "free":
		return days == 0
	case "starter", "pro", "business":
		return days >= 1 && days <= 3650
	}
	return false
}

// The caller must roll back the transaction on any error.
func redeemCode(tx *sql.Tx, uid, code string) error {
	return redeemDigest(tx, uid, billingDigest(code))
}
func redeemDigest(tx *sql.Tx, uid, digest string) error {
	now := time.Now().Unix()
	var plan string
	var days int
	err := tx.QueryRow(`UPDATE cloud_codes SET used_by=$1,used_at=$2
 WHERE digest=$3 AND used_by IS NULL AND valid_until>$2 RETURNING plan,days`, uid, now, digest).Scan(&plan, &days)
	if errors.Is(err, sql.ErrNoRows) {
		return errBillingInput
	}
	if err != nil {
		return err
	}
	if !billingPlan(plan, days) {
		return errBillingInput
	}
	// Extend only like-for-like subscriptions. Free invitations cannot erase paid time.
	res, err := tx.Exec(`UPDATE cloud_users SET plan=$1, expires=CASE
 WHEN $1='free' THEN 0 WHEN plan=$1 AND expires>$2 THEN expires+$3 ELSE CAST($2 AS BIGINT)+CAST($3 AS BIGINT) END
 WHERE id=$4 AND disabled=0 AND ($1<>'free' OR plan='free')`, plan, now, int64(days)*86400, uid)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errBillingInput
	}
	return nil
}

func billingError(w http.ResponseWriter, err error) {
	if errors.Is(err, errBillingInput) {
		respond(w, 400, result{"msg": err.Error()})
		return
	}
	respond(w, 500, result{"msg": "操作失败，请刷新核实状态"})
}

func (g *Gateway) cloudRedeem(w http.ResponseWriter, r *http.Request, u cloudAccount) {
	var req struct{ Code string }
	if json.NewDecoder(r.Body).Decode(&req) != nil || strings.TrimSpace(req.Code) == "" {
		billingError(w, errBillingInput)
		return
	}
	tx, err := g.db.Begin()
	if err != nil {
		billingError(w, err)
		return
	}
	defer tx.Rollback()
	if err = redeemCode(tx, u.ID, req.Code); err == nil {
		err = tx.Commit()
	}
	if err != nil {
		billingError(w, err)
		return
	}
	g.audit(u.ID, "redeem", "plan")
	respond(w, 200, result{"msg": "激活成功"})
}

func (g *Gateway) cloudAdmin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.URL.Path {
	case "/admin/cloud":
		g.billingUsers(w)
	case "/admin/code":
		g.issueBillingCodes(w, r)
	case "/admin/account":
		g.changeBillingAccount(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (g *Gateway) billingUsers(w http.ResponseWriter) {
	rows, err := g.db.Query("SELECT id,email,plan,expires,disabled FROM cloud_users ORDER BY email")
	if err != nil {
		billingError(w, err)
		return
	}
	defer rows.Close()
	var accounts []cloudAccount
	for rows.Next() {
		var u cloudAccount
		if err = rows.Scan(&u.ID, &u.Email, &u.Plan, &u.Expires, &u.Disabled); err != nil {
			billingError(w, err)
			return
		}
		accounts = append(accounts, u)
	}
	if err = rows.Err(); err != nil {
		billingError(w, err)
		return
	}
	users := make([]result, 0, len(accounts))
	now := g.currentTime()
	for _, u := range accounts {
		used, err := g.usageAt(u.ID, now)
		if err != nil {
			billingError(w, err)
			return
		}
		quota, err := g.effectiveQuota(g.db, u, now)
		if err != nil {
			billingError(w, err)
			return
		}
		users = append(users, result{"id": u.ID, "email": u.Email, "plan": u.Plan, "expires": u.Expires, "disabled": u.Disabled, "used": used, "quota": quota})
	}
	respond(w, 200, result{"users": users})
}

func (g *Gateway) issueBillingCodes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Plan        string
		Days, Count int
		ValidDays   int `json:"valid_days"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil || !billingPlan(req.Plan, req.Days) || req.Count < 1 || req.Count > 100 || req.ValidDays < 1 || req.ValidDays > 365 {
		respond(w, 400, result{"msg": "请检查套餐、天数和数量"})
		return
	}
	tx, err := g.db.Begin()
	if err != nil {
		billingError(w, err)
		return
	}
	defer tx.Rollback()
	until := time.Now().Unix() + int64(req.ValidDays)*86400
	codes := make([]string, req.Count)
	for i := range codes {
		var buf [20]byte
		rand.Read(buf[:])
		codes[i] = hex.EncodeToString(buf[:])
		_, err = tx.Exec("INSERT INTO cloud_codes(digest,plan,days,valid_until) VALUES($1,$2,$3,$4)", billingDigest(codes[i]), req.Plan, req.Days, until)
		if err != nil {
			billingError(w, err)
			return
		}
	}
	if err = tx.Commit(); err != nil {
		billingError(w, err)
		return
	}
	g.audit("admin", "issue_codes", fmt.Sprintf("%s days=%d count=%d until=%d", req.Plan, req.Days, req.Count, until))
	respond(w, 200, result{"codes": codes, "valid_until": until})
}

func (g *Gateway) changeBillingAccount(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID, Plan string
		Days     int
		Disabled *bool
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || req.ID == "" || (req.Disabled == nil && !billingPlan(req.Plan, req.Days)) || (req.Disabled != nil && (req.Plan != "" || req.Days != 0)) {
		respond(w, 400, result{"msg": "账号或套餐参数无效"})
		return
	}
	tx, err := g.db.Begin()
	if err != nil {
		billingError(w, err)
		return
	}
	defer tx.Rollback()
	var res sql.Result
	var detail string
	if req.Disabled != nil {
		flag := 0
		if *req.Disabled {
			flag = 1
		}
		detail = fmt.Sprintf("disabled=%t", *req.Disabled)
		res, err = tx.Exec("UPDATE cloud_users SET disabled=$1 WHERE id=$2", flag, req.ID)
		if err == nil && *req.Disabled {
			_, err = tx.Exec("DELETE FROM cloud_sessions WHERE uid=$1", req.ID)
		}
	} else {
		var expires int64
		if req.Plan != "free" {
			expires = time.Now().Unix() + int64(req.Days)*86400
		}
		detail = fmt.Sprintf("%s expires=%d", req.Plan, expires)
		res, err = tx.Exec("UPDATE cloud_users SET plan=$1,expires=$2 WHERE id=$3", req.Plan, expires, req.ID)
	}
	if err != nil {
		billingError(w, err)
		return
	}
	n, err := res.RowsAffected()
	if err != nil {
		billingError(w, err)
		return
	}
	if n != 1 {
		respond(w, 404, result{"msg": "账号不存在"})
		return
	}
	if err = tx.Commit(); err != nil {
		billingError(w, err)
		return
	}
	g.audit(req.ID, "admin_account", detail)
	respond(w, 200, result{"msg": "账号已更新"})
}
