package main

import (
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
)

var errScope = errors.New("payment scope changed")

func (g *Gateway) routingShops(o Order) ([]Shop, error) {
	uid, err := ownerOf(g.db, "merchants", o.PID)
	if err != nil {
		return nil, err
	}
	if uid != "" {
		u, err := loadAccount(g.db, uid)
		now := g.currentTime()
		if err != nil || !u.activeAt(now) || o.app == nil {
			return nil, errScope
		}
		limit, limitErr := g.effectiveQuota(g.db, u, now)
		if n, err := g.usageAt(uid, now); err != nil || limitErr != nil || n >= limit {
			return nil, errScope
		}
	}
	shops, err := g.routingShopConfigs(uid, o.app)
	if err != nil {
		return nil, err
	}
	return shops, nil
}

// routingShopConfigs keeps the unowned-admin path identical to scopedConfigs,
// while tenant routing only decodes shops attached to the selected merchant.
func (g *Gateway) routingShopConfigs(uid string, app *Merchant) ([]Shop, error) {
	if uid == "" {
		return scopedConfigs[Shop](g.db, "shops", uid)
	}
	if app == nil || len(app.Shops) == 0 {
		return []Shop{}, nil
	}

	placeholders := make([]string, len(app.Shops))
	args := make([]any, 0, len(app.Shops)+1)
	args = append(args, uid)
	for i, id := range app.Shops {
		placeholders[i] = "$" + strconv.Itoa(i+2)
		args = append(args, id)
	}
	rows, err := g.db.Query(`
		SELECT t.data
		FROM shops t
		JOIN cloud_resources r ON r.id=t.id AND r.kind='shops' AND r.uid=$1
		WHERE t.id IN (`+strings.Join(placeholders, ",")+
		`)
		ORDER BY t.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	shops := make([]Shop, 0, len(app.Shops))
	for rows.Next() {
		var data []byte
		var shop Shop
		if err = rows.Scan(&data); err != nil {
			return nil, err
		}
		if err = decodeConfig(data, &shop); err != nil {
			return nil, err
		}
		shops = append(shops, shop)
	}
	return shops, rows.Err()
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
	now := g.currentTime()
	if err != nil || !u.activeAt(now) {
		return "", errScope
	}
	var raw string
	if err = tx.QueryRow("SELECT data FROM merchants WHERE id=$1", o.PID).Scan(&raw); err != nil || raw != o.appSnapshot {
		return "", errScope
	}
	var count int
	// Pending checkouts reserve one slot until their payment window closes.
	err = tx.QueryRow("SELECT COUNT(*) FROM cloud_meter WHERE uid=$1 AND (paid>=$2 OR (paid=0 AND created>$3))", uid, monthStartAt(now), now.Unix()-900).Scan(&count)
	limit, limitErr := g.effectiveQuota(tx, u, now)
	if err != nil || limitErr != nil || count >= limit {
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
