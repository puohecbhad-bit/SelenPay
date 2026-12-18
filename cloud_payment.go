package main

import (
	"database/sql"
	"errors"
	"slices"
	"time"
)

var errScope = errors.New("payment scope changed")

func (g *Gateway) routingShops(o Order) ([]Shop, error) {
	uid, err := ownerOf(g.db, "merchants", o.PID)
	if err != nil {
		return nil, err
	}
	if uid != "" {
		u, err := loadAccount(g.db, uid)
		if err != nil || !u.active() || o.app == nil {
			return nil, errScope
		}
		if n, err := g.usage(uid); err != nil || n >= u.limits().Quota {
			return nil, errScope
		}
	}
	shops, err := scopedConfigs[Shop](g.db, "shops", uid)
	if err != nil {
		return nil, err
	}
	if uid != "" {
		shops = slices.DeleteFunc(shops, func(s Shop) bool { return !slices.Contains(o.app.Shops, s.ID) })
	}
	return shops, nil
}

// Re-check after quoting: neither a concurrent scope change nor a new
// subscription state may authorize a previously signed request.
func (g *Gateway) lockScope(tx *sql.Tx, o *Order, s Shop) (string, error) {
	uid, err := ownerOf(tx, "merchants", o.PID)
	if err != nil {
		return "", err
	}
	shopOwner, err := ownerOf(tx, "shops", s.ID)
	if err != nil || uid != shopOwner {
		return "", errScope
	}
	if uid == "" {
		return "", nil
	}
	if o.app == nil || !slices.Contains(o.app.Shops, s.ID) || !s.Enabled || s.method() != o.Type {
		return "", errScope
	}
	if _, err = tx.Exec("UPDATE cloud_users SET plan=plan WHERE id=$1", uid); err != nil {
		return "", err
	}
	u, err := loadAccount(tx, uid)
	if err != nil || !u.active() {
		return "", errScope
	}
	var raw string
	if err = tx.QueryRow("SELECT data FROM merchants WHERE id=$1", o.PID).Scan(&raw); err != nil || raw != o.appSnapshot {
		return "", errScope
	}
	var count int
	// Pending checkouts reserve one slot until their payment window closes.
	err = tx.QueryRow("SELECT COUNT(*) FROM cloud_meter WHERE uid=$1 AND (paid>=$2 OR (paid=0 AND created>$3))", uid, monthStart(), time.Now().Unix()-900).Scan(&count)
	if err != nil || count >= u.limits().Quota {
		return "", errScope
	}
	return uid, nil
}

func (g *Gateway) save(o *Order) error {
	if o.State != "paid" {
		return saveOrder(g.db, o)
	}
	tx, err := g.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if o.PID == subscriptionPID {
		o.Due = 0
		o.Notify = "internal"
	}
	if err = saveOrder(tx, o); err != nil {
		return err
	}
	if o.PID == subscriptionPID {
		if err = grantSubscription(tx, *o); err != nil {
			return err
		}
		return tx.Commit()
	}
	if _, err = tx.Exec("UPDATE cloud_meter SET paid=$1 WHERE trade=$2 AND paid=0", o.PaidAt, o.Trade); err != nil {
		return err
	}
	return tx.Commit()
}
