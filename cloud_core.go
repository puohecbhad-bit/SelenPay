package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"log"
	"os"
	"strings"
	"time"
)

const cloudSchema = `
CREATE TABLE IF NOT EXISTS cloud_users(id TEXT PRIMARY KEY,email TEXT UNIQUE NOT NULL,password TEXT NOT NULL,plan TEXT NOT NULL DEFAULT 'free',expires BIGINT NOT NULL DEFAULT 0,disabled INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS cloud_resources(kind TEXT NOT NULL,id TEXT NOT NULL,uid TEXT NOT NULL REFERENCES cloud_users(id),PRIMARY KEY(kind,id));
CREATE INDEX IF NOT EXISTS resource_owner ON cloud_resources(uid,kind);
CREATE TABLE IF NOT EXISTS cloud_audit(uid TEXT NOT NULL,action TEXT NOT NULL,object TEXT NOT NULL,created BIGINT NOT NULL);
CREATE INDEX IF NOT EXISTS audit_created ON cloud_audit(created);
CREATE TABLE IF NOT EXISTS cloud_meter(trade TEXT PRIMARY KEY REFERENCES orders(trade) ON DELETE CASCADE, uid TEXT NOT NULL REFERENCES cloud_users(id),created BIGINT NOT NULL, paid BIGINT NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS meter_period ON cloud_meter(uid,paid,created);
`

type cloudAccount struct {
	ID, Email, Plan string
	Expires         int64
	Disabled        bool
}
type planLimits struct{ Quota, Apps, Shops int }

func (u cloudAccount) limits() planLimits {
	switch u.Plan {
	case "free":
		return planLimits{30, 1, 1}
	case "starter":
		return planLimits{1000, 3, 2}
	case "pro":
		return planLimits{10000, 10, 10}
	case "business":
		return planLimits{50000, 50, 30}
	}
	return planLimits{}
}
func (u cloudAccount) active() bool {
	return u.activeAt(time.Now())
}
func (u cloudAccount) activeAt(now time.Time) bool {
	return !u.Disabled && u.limits().Quota > 0 && (u.Expires > now.Unix() || (u.Plan == "free" && u.Expires == 0))
}

type rowReader interface{ QueryRow(string, ...any) *sql.Row }

func loadAccount(db rowReader, id string) (cloudAccount, error) {
	var u cloudAccount
	var disabled int
	err := db.QueryRow("SELECT id,email,plan,expires,disabled FROM cloud_users WHERE id=$1", id).Scan(&u.ID, &u.Email, &u.Plan, &u.Expires, &disabled)
	u.Disabled = disabled != 0
	return u, err
}
func owns(db rowReader, uid, kind, id string) bool {
	var v int
	return db.QueryRow("SELECT 1 FROM cloud_resources WHERE uid=$1 AND kind=$2 AND id=$3", uid, kind, id).Scan(&v) == nil
}
func ownerOf(db rowReader, kind, id string) (string, error) {
	var owner string
	err := db.QueryRow("SELECT uid FROM cloud_resources WHERE kind=$1 AND id=$2", kind, id).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return owner, err
}
func (g *Gateway) audit(uid, action, object string) {
	if _, err := g.db.Exec("INSERT INTO cloud_audit(uid,action,object,created) VALUES($1,$2,$3,$4)", uid, action, object, g.currentTime().Unix()); err != nil {
		log.Print("audit write failed")
	}
}

// Production startup requires CLOUD_VAULT_KEY. In-process test gateways use
// their ephemeral admin token so encrypted fixtures are isolated per instance.
func (g *Gateway) vault() (cipher.AEAD, error) {
	key := os.Getenv("CLOUD_VAULT_KEY")
	if key == "" {
		key = g.adminToken
	}
	if len(key) < 32 {
		return nil, errors.New("missing vault key")
	}
	digest := sha256.Sum256([]byte("selenpay/cloud/v1/" + key))
	block, err := aes.NewCipher(digest[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

const sealedPrefix = "sealed:v1:"

func (g *Gateway) sealSecret(value string) (string, error) {
	a, err := g.vault()
	if err != nil {
		return "", err
	}
	return sealedPrefix + base64.RawStdEncoding.EncodeToString(a.Seal(nil, nil, []byte(value), nil)), nil
}
func (g *Gateway) openSecret(value string) (string, error) {
	raw, ok := strings.CutPrefix(value, sealedPrefix)
	if !ok {
		return value, nil
	}
	data, err := base64.RawStdEncoding.DecodeString(raw)
	if err != nil {
		return "", err
	}
	a, err := g.vault()
	if err != nil {
		return "", err
	}
	plain, err := a.Open(nil, nil, data, nil)
	return string(plain), err
}
func scopedConfigs[T any](db *sql.DB, kind, uid string) ([]T, error) {
	if kind != "merchants" && kind != "shops" {
		return nil, errors.New("invalid resource")
	}
	rows, err := db.Query("SELECT t.data FROM "+kind+" t LEFT JOIN cloud_resources r ON r.id=t.id AND r.kind=$1 WHERE COALESCE(r.uid,'')=$2 ORDER BY t.id", kind, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var data []byte
		var cfg T
		if err = rows.Scan(&data); err != nil {
			return nil, err
		}
		if err = decodeConfig(data, &cfg); err != nil {
			return nil, err
		}
		out = append(out, cfg)
	}
	return out, rows.Err()
}
func (g *Gateway) tenantConfigs(uid string) ([]Merchant, []Shop, error) {
	if uid == "" {
		return nil, nil, errors.New("missing owner")
	}
	ms, err := scopedConfigs[Merchant](g.db, "merchants", uid)
	if err != nil {
		return nil, nil, err
	}
	ss, err := scopedConfigs[Shop](g.db, "shops", uid)
	if err != nil {
		return nil, nil, err
	}
	for i := range ms {
		ms[i].Key, err = g.openSecret(ms[i].Key)
		if err != nil {
			return nil, nil, err
		}
	}
	for i := range ss {
		ss[i].Token, err = g.openSecret(ss[i].Token)
		if err != nil {
			return nil, nil, err
		}
	}
	return ms, ss, nil
}
func (g *Gateway) paymentMerchant(pid string) (Merchant, error) {
	m, err := readConfig[Merchant](g.db, "merchants", pid)
	if err == nil {
		m.Key, err = g.openSecret(m.Key)
	}
	return m, err
}
func monthStart() int64 {
	return monthStartAt(time.Now())
}
func monthStartAt(now time.Time) int64 {
	now = now.In(time.FixedZone("UTC+8", 8*3600))
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).Unix()
}
func (g *Gateway) usage(uid string) (int, error) {
	return g.usageAt(uid, g.currentTime())
}
func (g *Gateway) usageAt(uid string, now time.Time) (int, error) {
	var count int
	err := g.db.QueryRow("SELECT COUNT(*) FROM cloud_meter WHERE uid=$1 AND paid>=$2", uid, monthStartAt(now)).Scan(&count)
	return count, err
}
