package main

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"

	"github.com/shopspring/decimal"
)

// Validate the actual destination after DNS resolution. Never forward a
// signed notification to a redirect, proxy or private network.
func publicDial(_, address string, _ syscall.RawConn) error {
	addr, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	ip := addr.Addr().Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip) || netip.MustParsePrefix("64:ff9b::/96").Contains(ip) {
		return errors.New("non-public destination")
	}
	return nil
}

func notificationClient() *http.Client {
	dialer := net.Dialer{Control: publicDial}
	return &http.Client{Transport: &http.Transport{DialContext: dialer.DialContext, IdleConnTimeout: time.Minute}, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

const callbackRetention = 90 * 86400
const maxCallbackAttempts = 12

var errSending = errors.New("notification in progress")

func (g *Gateway) deliver(ctx context.Context, o Order) (ok bool) {
	start := time.Now()
	status := 0
	reason := "invalid_destination"
	defer func() {
		success := 0
		if ok {
			success = 1
			reason = "success"
		}
		_, err := g.db.Exec(`INSERT INTO callback_logs(trade,attempt,created,status,elapsed_ms,success,reason)
 VALUES($1,$2,$3,$4,$5,$6,$7)`, o.Trade, max(1, o.Attempts), start.Unix(), status, time.Since(start).Milliseconds(), success, reason)
		if err != nil {
			log.Print("worker: cannot record callback")
		}
	}()
	m, err := readConfig[Merchant](g.db, "merchants", o.PID)
	if err != nil || !allowedURL(o.NotifyURL, m) {
		return false
	}
	reason = "invalid_key"
	key, err := g.openSecret(m.Key)
	if err != nil || key == "" {
		return false
	}
	reason = "invalid_request"
	req, err := http.NewRequestWithContext(ctx, "GET", o.signedURL(o.NotifyURL, key), nil)
	if err != nil {
		return false
	}
	reason = "network_error"
	resp, err := g.callbacks.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	status = resp.StatusCode
	if status < 200 || status >= 300 {
		reason = "http_error"
		return false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1025))
	if err != nil {
		reason = "read_error"
		return false
	}
	reason = "invalid_ack"
	return len(body) <= 1024 && strings.TrimSpace(string(body)) == "success"
}

func (g *Gateway) confirm(ctx context.Context, o *Order) error {
	if o.Upstream == "" || o.Confirmed == "" || o.Confirmed != o.Pay || fen(o.Pay) <= 0 {
		return errors.New("missing shop confirmation")
	}
	a, err := g.adapter(Shop{Base: o.Base})
	if err != nil {
		return err
	}
	q, err := a.client.QueryPay(ctx, o.Upstream)
	if err != nil {
		return err
	}
	if q.TradeNo != "" && q.TradeNo != o.Upstream {
		return errors.New("identity mismatch")
	}
	if !q.Paid {
		return nil
	}
	if q.HasAmount {
		d, err := decimal.NewFromString(q.AmountText)
		if err != nil || upstreamFen(d) != fen(o.Pay) {
			return errors.New("payment amount mismatch")
		}
	}
	o.State = "paid"
	o.PaidAt = time.Now().Unix()
	o.Due = o.PaidAt
	return nil
}

func (g *Gateway) process(ctx context.Context, o Order) error {
	now := time.Now().Unix()
	if o.PID == subscriptionPID && o.State == "paid" {
		return nil
	}
	if o.State == "creating" {
		if now < o.Due {
			return errUnknown
		}
		o.State = "unknown"
		o.Due = 0
		return g.save(&o)
	}
	// Persist a short claim before any I/O. A crashed worker becomes
	// eligible again after the lease, including after a lost acknowledgement.
	if o.State == "paid" {
		if o.Notify == "sending" && o.Due > now {
			return errSending
		}
		o.Notify = "sending"
		o.Attempts++
	}
	o.Due = now + 60
	if err := g.save(&o); err != nil {
		return err
	}
	var failure error
	if o.State == "paid" {
		if g.deliver(ctx, o) {
			o.Notify = "success"
			o.Due = 0
		} else {
			o.Notify = "retry"
			o.Due = now + min(int64(3600), 5<<min(o.Attempts, 10))
			if o.Attempts >= maxCallbackAttempts {
				o.Notify = "failed"
				o.Due = 0
			}
			failure = errors.New("notification not acknowledged")
		}
	} else {
		age := now - o.Created
		switch {
		case age >= 900:
			if o.State == "pending" {
				o.State = "expired"
			}
			o.Due = now + 600
		case age >= 300:
			o.Due = now + 15
		default:
			o.Due = now + 5
		}
		if failure = g.confirm(ctx, &o); failure != nil {
			o.Due = max(o.Due, now+30)
			if o.Confirmed == "" {
				o.Due = 0
			}
		}
	}
	if err := g.save(&o); err != nil {
		return err
	}
	return failure
}

func (g *Gateway) run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	slots := make(chan struct{}, 8)
	var cleanup time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if !now.Before(cleanup) {
				cleanup = now.Add(time.Hour)
				if _, err := g.db.ExecContext(ctx, "DELETE FROM callback_logs WHERE created < $1", now.Unix()-callbackRetention); err != nil {
					log.Print("worker: callback cleanup failed")
				}
			}
			free := cap(slots) - len(slots)
			if free == 0 {
				continue
			}
			orders, err := g.orders("WHERE due>0 AND due<=$1 ORDER BY due,trade LIMIT $2", time.Now().Unix(), free)
			if err != nil {
				log.Print("worker: database unavailable")
				continue
			}
			for _, o := range orders {
				slots <- struct{}{}
				go func() {
					defer func() { <-slots }()
					if err := g.process(ctx, o); err != nil {
						log.Printf("worker: check or delivery failed for %s", o.Trade)
					}
				}()
			}
		}
	}
}
