package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	_ "github.com/lib/pq"
	_ "github.com/mattn/go-sqlite3"
)

type Merchant struct {
	Shops     []string `json:"shops,omitempty"`
	Fixed     bool     `json:"fixed,omitempty"`
	NotifyURL string   `json:"notify_url,omitempty"`
	ReturnURL string   `json:"return_url,omitempty"`
	PID       string   `json:"pid"`
	Name      string   `json:"name"`
	Key       string   `json:"key,omitempty"`
	Enabled   bool     `json:"enabled"`
	Domains   []string `json:"domains"`
	Methods   []string `json:"methods"`
	Rotate    bool     `json:"rotate,omitempty"`
}

type Shop struct {
	// Exact stored JSON for optimistic locking, even after normalization or routing.
	snapshot       string
	PrincipalLimit string                 `json:"principal_limit,omitempty"`
	ID             string                 `json:"id"`
	Name           string                 `json:"name"`
	Base           string                 `json:"base"`
	Token          string                 `json:"token,omitempty"`
	Goods          string                 `json:"goods"`
	Channel        string                 `json:"channel"`
	Channels       []string               `json:"channels,omitempty"`
	Fees           map[string]platformFee `json:"fees,omitempty"`
	Priority       int                    `json:"priority"`
	Enabled        bool                   `json:"enabled"`
	Rate           string                 `json:"rate"`
	Minimum        string                 `json:"minimum"`
	Single         string                 `json:"single"`
	Daily          string                 `json:"daily"`
}

type Summary struct {
	PID      string `json:"pid"`
	Trade    string `json:"trade_no"`
	Out      string `json:"out_trade_no"`
	Upstream string `json:"upstream"`
	Shop     string `json:"shop"`
	Channel  string `json:"channel,omitempty"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Money    string `json:"money"`
	Fee      string `json:"fee"`
	Pay      string `json:"pay_amount"`
	State    string `json:"state"`
	Notify   string `json:"notify"`
	Created  int64  `json:"created"`
}

// Only Summary may be sent to the admin UI. The checkout capability and
// merchant URLs stay private. Base is frozen for historical queries.
type Order struct {
	app         *Merchant
	appSnapshot string
	Summary
	Token, Base, Checkout, QR, NotifyURL, ReturnURL, Param, Confirmed string
	PaidAt, Due                                                       int64
	Attempts                                                          int
	revision                                                          int64
}

const schema = `
CREATE TABLE IF NOT EXISTS admin_sessions(digest TEXT PRIMARY KEY, expires BIGINT NOT NULL);
CREATE INDEX IF NOT EXISTS admin_session_expiry ON admin_sessions(expires);
CREATE TABLE IF NOT EXISTS merchants(id TEXT PRIMARY KEY, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS shops(id TEXT PRIMARY KEY, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS orders(
 trade TEXT PRIMARY KEY, pid TEXT NOT NULL, merchant_ref TEXT NOT NULL,
 token TEXT NOT NULL UNIQUE, created BIGINT NOT NULL,
 shop TEXT NOT NULL, upstream TEXT UNIQUE, reserved BIGINT NOT NULL,
 due BIGINT NOT NULL, revision BIGINT NOT NULL, data TEXT NOT NULL,
 UNIQUE(pid,merchant_ref)
);
CREATE INDEX IF NOT EXISTS order_due ON orders(due);
CREATE INDEX IF NOT EXISTS order_due_trade ON orders(due,trade);
CREATE INDEX IF NOT EXISTS order_shop ON orders(shop,created);
CREATE INDEX IF NOT EXISTS order_created ON orders(created);
CREATE INDEX IF NOT EXISTS order_pid ON orders(pid,created);
`

func openDB(dsn string) (*sql.DB, error) {
	driver := "sqlite3"
	if isPostgres(dsn) {
		driver = "postgres"
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, err
	}
	if driver == "sqlite3" {
		db.SetMaxOpenConns(1)
		for _, pragma := range []string{
			"PRAGMA journal_mode=WAL",
			"PRAGMA synchronous=NORMAL",
			"PRAGMA temp_store=MEMORY",
			"PRAGMA cache_size=-16000",
			"PRAGMA busy_timeout=5000",
		} {
			if _, err = db.Exec(pragma); err != nil {
				_ = db.Close()
				return nil, err
			}
		}
	}
	tx, err := db.Begin()
	if err == nil {
		if _, err = tx.Exec(schema + cloudSchema + checkinSchema + authSchema + resourceSchema + orderSchema + billingSchema + capSchema + subscriptionSchema); err == nil {
			err = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func encode(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// Keep database decoding separate from HTTP input. In particular, an omitted
// fee in a request must not implicitly retain a historical custom fee.
func decodeConfig(data []byte, dst any) error {
	if err := json.Unmarshal(data, dst); err != nil {
		return err
	}
	if s, ok := dst.(*Shop); ok {
		s.snapshot = string(data)
		if !s.normalizeChannels() {
			return errors.New("invalid shop channels")
		}
	}
	return nil
}

func readConfig[T any](db *sql.DB, table, id string) (T, error) {
	var v T
	var data string
	err := db.QueryRow("SELECT data FROM "+table+" WHERE id=$1", id).Scan(&data)
	if err == nil {
		err = decodeConfig([]byte(data), &v)
	}
	return v, err
}

func configs[T any](db *sql.DB, table string) ([]T, error) {
	rows, err := db.Query("SELECT data FROM " + table + " ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []T{}
	for rows.Next() {
		var data []byte
		var v T
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		if err := decodeConfig(data, &v); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

func (g *Gateway) order(where string, args ...any) (Order, error) {
	var o Order
	var data []byte
	err := g.db.QueryRow("SELECT data,revision FROM orders WHERE "+where, args...).Scan(&data, &o.revision)
	if err == nil {
		err = json.Unmarshal(data, &o)
	}
	return o, err
}

func (g *Gateway) orders(where string, args ...any) ([]Order, error) {
	rows, err := g.db.Query("SELECT data,revision FROM orders "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Order{}
	for rows.Next() {
		var data []byte
		var o Order
		if err := rows.Scan(&data, &o.revision); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &o); err != nil {
			return nil, err
		}
		result = append(result, o)
	}
	return result, rows.Err()
}

func dayStart(t int64) int64 {
	d := time.Unix(t, 0).In(time.FixedZone("UTC+8", 8*3600))
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, d.Location()).Unix()
}

// Use a per-shop write lock even on Postgres. Reserve before sending
// /Pay/order. A crash after that point must never trigger a second create.
func (g *Gateway) reserve(o *Order, s Shop, amount int64) error {
	if !s.allows(fen(o.Money)) {
		return errCatFKLimit
	}
	tx, err := g.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	uid, err := g.lockScope(tx, o, s)
	if err != nil {
		return err
	}
	snapshot := s.snapshot
	if snapshot == "" {
		snapshot = encode(s)
	}
	res, err := tx.Exec("UPDATE shops SET data=data WHERE id=$1 AND data=$2", s.ID, snapshot)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errors.New("shop changed")
	}
	if ok, err := fits(tx, s, o.Created, amount, 0); err != nil {
		return err
	} else if !ok {
		return errors.New("shop limit")
	}
	o.Shop = s.ID
	o.Channel = s.Channel
	o.Base = s.Base
	o.State = "creating"
	o.Due = time.Now().Unix() + 120
	_, err = tx.Exec(`INSERT INTO orders(trade,pid,merchant_ref,token,created,shop,reserved,due,data,revision)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,0)`, o.Trade, o.PID, o.Out, o.Token, o.Created, s.ID, amount, o.Due, encode(o))
	if err != nil {
		return err
	}
	if uid != "" {
		if _, err = tx.Exec("INSERT INTO cloud_meter(trade,uid,created) VALUES($1,$2,$3)", o.Trade, uid, o.Created); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Only an explicit upstream rejection permits a retry. Release the meter
// atomically too, including on SQLite connections without FK cascades.
func (g *Gateway) releaseDisabledOrder(trade string) error {
	tx, err := g.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec("DELETE FROM orders WHERE trade=$1 AND revision=0", trade)
	if err != nil {
		return err
	}
	if rows, err := res.RowsAffected(); err != nil || rows != 1 {
		return errConcurrentUpdate
	}
	if _, err = tx.Exec("DELETE FROM cloud_meter WHERE trade=$1", trade); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM subscriptions WHERE trade=$1 AND granted=0", trade); err != nil {
		return err
	}
	return tx.Commit()
}

func fits(tx *sql.Tx, s Shop, created, total, previous int64) (bool, error) {
	if limit := fen(s.Single); limit > 0 && total > limit {
		return false, nil
	}
	if limit := fen(s.Daily); limit > 0 {
		var used int64
		if err := tx.QueryRow("SELECT COALESCE(SUM(reserved),0) FROM orders WHERE shop=$1 AND created >= $2", s.ID, dayStart(created)).Scan(&used); err != nil {
			return false, err
		}
		return used-previous+total <= limit, nil
	}
	return true, nil
}

// A shop can switch between the original and fee-inclusive price after
// quoting. Never publish a checkout that no longer fits the reserved limits.
func (g *Gateway) freeze(o *Order, s Shop, quoted int64) error {
	if o.Confirmed == "" || fen(o.Pay) == quoted {
		return g.save(o)
	}
	tx, err := g.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("UPDATE shops SET data=data WHERE id=$1", s.ID); err != nil {
		return err
	}
	total := fen(o.Pay)
	ok, err := fits(tx, s, o.Created, total, quoted)
	if err != nil {
		return err
	}
	if !ok {
		o.State = "unknown"
		o.Checkout = ""
	}
	if _, err = tx.Exec("UPDATE orders SET reserved=$1 WHERE trade=$2", total, o.Trade); err != nil {
		return err
	}
	if err = saveOrder(tx, o); err != nil {
		return err
	}
	return tx.Commit()
}

type executor interface {
	Exec(string, ...any) (sql.Result, error)
}

var errConcurrentUpdate = errors.New("concurrent update")

// Optimistic locking also fences concurrent manual checks and worker claims.
func saveOrder(db executor, o *Order) error {
	var ref any
	if o.Upstream != "" {
		ref = o.Upstream
	}
	res, err := db.Exec(`UPDATE orders SET data=$1,due=$2,upstream=$3,revision=revision+1 WHERE trade=$4 AND revision=$5`, encode(o), o.Due, ref, o.Trade, o.revision)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errConcurrentUpdate
	}
	o.revision++
	return nil
}
