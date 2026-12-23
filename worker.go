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
	"sync"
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
	dialer := &net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second, Control: publicDial}
	return &http.Client{Transport: &http.Transport{
		DialContext:           dialer.DialContext,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   16,
		MaxConnsPerHost:       32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   3 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
		ForceAttemptHTTP2:     true,
	}, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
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

const liveConfirmCooldown = time.Second
const liveConfirmTimeout = 1500 * time.Millisecond

type confirmCall struct {
	done  chan struct{}
	order Order
}

type confirmCheck struct {
	mu       sync.Mutex
	last     time.Time
	inFlight *confirmCall
}

func liveConfirmable(o Order, now int64) bool {
	return o.State == "pending" && o.Created+900 > now && o.Upstream != "" && o.Confirmed != "" && o.Confirmed == o.Pay
}

func (g *Gateway) latestOrder(fallback Order) Order {
	if latest, err := g.order("trade=$1", fallback.Trade); err == nil {
		return latest
	}
	return fallback
}

func (g *Gateway) refreshOrder(ctx context.Context, o Order) Order {
	if o.Trade == "" || !liveConfirmable(o, time.Now().Unix()) {
		return o
	}
	value, _ := g.confirmChecks.LoadOrStore(o.Trade, &confirmCheck{})
	check := value.(*confirmCheck)
	now := time.Now()
	check.mu.Lock()
	if check.inFlight != nil {
		call := check.inFlight
		check.mu.Unlock()
		select {
		case <-call.done:
			return call.order
		case <-ctx.Done():
			return g.latestOrder(o)
		}
	}
	if !check.last.IsZero() && now.Sub(check.last) < liveConfirmCooldown {
		check.mu.Unlock()
		return g.latestOrder(o)
	}
	call := &confirmCall{done: make(chan struct{})}
	check.inFlight = call
	check.mu.Unlock()

	refreshed := g.refreshOrderOnce(ctx, o)
	check.mu.Lock()
	check.last = time.Now()
	check.inFlight = nil
	call.order = refreshed
	close(call.done)
	check.mu.Unlock()
	if !liveConfirmable(refreshed, time.Now().Unix()) {
		g.confirmChecks.Delete(o.Trade)
	}
	g.cleanupConfirmChecks()
	return refreshed
}

func (g *Gateway) refreshOrderOnce(ctx context.Context, o Order) Order {
	probeCtx, cancel := context.WithTimeout(ctx, liveConfirmTimeout)
	defer cancel()
	candidate := o
	if err := g.confirm(probeCtx, &candidate); err != nil || candidate.State != "paid" {
		return g.latestOrder(o)
	}
	if err := g.save(&candidate); err != nil {
		return g.latestOrder(o)
	}
	g.signalWorker()
	if candidate.PID != subscriptionPID {
		go func(order Order) {
			deliverCtx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			_ = g.deliverPaid(deliverCtx, order)
		}(candidate)
	}
	return candidate
}

func (g *Gateway) cleanupConfirmChecks() {
	cutoff := time.Now().Add(-time.Minute)
	g.confirmChecks.Range(func(key, value any) bool {
		check := value.(*confirmCheck)
		check.mu.Lock()
		stale := check.inFlight == nil && !check.last.IsZero() && check.last.Before(cutoff)
		check.mu.Unlock()
		if stale {
			g.confirmChecks.Delete(key)
		}
		return true
	})
}

func (g *Gateway) signalWorker() {
	g.wakeMu.Lock()
	defer g.wakeMu.Unlock()
	if g.wake != nil {
		select {
		case g.wake <- struct{}{}:
		default:
		}
	}
}

func (g *Gateway) deliverPaid(ctx context.Context, o Order) error {
	if o.PID == subscriptionPID {
		return nil
	}
	if g.callbacks == nil {
		return nil
	}
	now := time.Now().Unix()
	if o.Notify == "sending" && o.Due > now {
		return errSending
	}
	if o.Notify == "success" || o.Notify == "failed" {
		return nil
	}
	o.Notify = "sending"
	o.Attempts++
	o.Due = now + 60
	if err := g.save(&o); err != nil {
		return err
	}
	if g.deliver(ctx, o) {
		o.Notify = "success"
		o.Due = 0
		return g.save(&o)
	}
	o.Notify = "retry"
	o.Due = now + min(int64(3600), 2<<min(max(0, o.Attempts-1), 10))
	if o.Attempts >= maxCallbackAttempts {
		o.Notify = "failed"
		o.Due = 0
	}
	if err := g.save(&o); err != nil {
		return err
	}
	return errors.New("notification not acknowledged")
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
		return g.deliverPaid(ctx, o)
	}
	o.Due = now + 60
	if err := g.save(&o); err != nil {
		return err
	}
	var failure error
	wasPending := o.State == "pending"
	age := now - o.Created
	switch {
	case age >= 900:
		if o.State == "pending" {
			o.State = "expired"
		}
		o.Due = now + 600
	case age >= 300:
		o.Due = now + 5
	case age >= 120:
		o.Due = now + 3
	default:
		o.Due = now + 2
	}
	if failure = g.confirm(ctx, &o); failure != nil {
		o.Due = max(o.Due, now+3)
		if o.Confirmed == "" {
			o.Due = 0
		}
	}
	if failure == nil && o.State == "paid" {
		if err := g.save(&o); err != nil {
			return err
		}
		if wasPending && o.PID != subscriptionPID {
			return g.deliverPaid(ctx, o)
		}
		return nil
	}
	if err := g.save(&o); err != nil {
		return err
	}
	return failure
}

func (g *Gateway) run(ctx context.Context) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	slots := make(chan struct{}, 32)
	g.wakeMu.Lock()
	if g.wake == nil {
		g.wake = make(chan struct{}, 1)
	}
	wake := g.wake
	g.wakeMu.Unlock()
	defer func() {
		g.wakeMu.Lock()
		if g.wake == wake {
			g.wake = nil
		}
		g.wakeMu.Unlock()
	}()
	var cleanup time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			g.runDue(ctx, now, slots, &cleanup)
		case <-wake:
			g.runDue(ctx, time.Now(), slots, &cleanup)
		}
	}
}

func (g *Gateway) runDue(ctx context.Context, now time.Time, slots chan struct{}, cleanup *time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	if !now.Before(*cleanup) {
		*cleanup = now.Add(time.Hour)
		if _, err := g.db.ExecContext(ctx, "DELETE FROM callback_logs WHERE created < $1", now.Unix()-callbackRetention); err != nil {
			log.Print("worker: callback cleanup failed")
		}
	}
	free := cap(slots) - len(slots)
	if free == 0 {
		return
	}
	orders, err := g.orders("WHERE due>0 AND due<=$1 ORDER BY due,trade LIMIT $2", time.Now().Unix(), free)
	if err != nil {
		log.Print("worker: database unavailable")
		return
	}
	for _, o := range orders {
		slots <- struct{}{}
		go func() {
			defer func() { <-slots }()
			if err := g.process(ctx, o); err != nil && !errors.Is(err, errConcurrentUpdate) && !errors.Is(err, errSending) {
				log.Printf("worker: check or delivery failed for %s", o.Trade)
			}
		}()
	}
}
