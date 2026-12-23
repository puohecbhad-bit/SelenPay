package main

import (
	"context"
	"database/sql"
	"image/png"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/boombuler/barcode"
	"github.com/boombuler/barcode/qr"
	"selenpay/web"
)

type Gateway struct {
	db                 *sql.DB
	origin, adminToken string
	now                func() time.Time
	checkinRoll        func() (int, error)
	callbacks          *http.Client
	adapters           sync.Map
	shopHealth         sync.Map
	confirmChecks      sync.Map
	wakeMu             sync.Mutex
	wake               chan struct{}
}

func (g *Gateway) currentTime() time.Time {
	if g.now != nil {
		return g.now()
	}
	return time.Now()
}

func isPostgres(dsn string) bool {
	return strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://")
}

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(encode(v)))
}

func (g *Gateway) checkout(w http.ResponseWriter, r *http.Request) {
	o, err := g.order("token=$1", r.PathValue("token"))
	if err != nil {
		respond(w, 404, result{"msg": "订单不存在"})
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/qr/") && liveConfirmable(o, time.Now().Unix()) {
		o = g.refreshOrder(r.Context(), o)
	}
	expires := o.Created + 900
	if o.State == "pending" && time.Now().Unix() >= expires {
		o.State = "expired"
	}
	if o.State != "pending" {
		o.Checkout = ""
		o.QR = ""
	}
	if strings.HasPrefix(r.URL.Path, "/qr/") {
		if o.QR == "" {
			http.NotFound(w, r)
			return
		}
		code, err := qr.Encode(o.QR, qr.M, qr.Auto)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		scaled, err := barcode.Scale(code, 400, 400)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_ = png.Encode(w, scaled)
		return
	}
	back := ""
	if o.PID == subscriptionPID && o.State == "paid" {
		back = g.origin + "/dashboard/billing"
	}
	if o.State == "paid" && o.ReturnURL != "" {
		if m, err := g.paymentMerchant(o.PID); err == nil && allowedURL(o.ReturnURL, m) {
			back = o.signedURL(o.ReturnURL, m.Key)
		}
	}
	respond(w, 200, result{"subscription": o.PID == subscriptionPID, "name": o.Name, "trade_no": o.Trade, "out_trade_no": o.Out, "money": o.Money, "pay_amount": o.Pay, "fee": o.Fee, "type": o.Type, "state": o.State, "qr": o.QR != "", "checkout": o.Checkout, "return_url": back, "expires": expires})
}

func (g *Gateway) handler() http.Handler {
	mux := http.NewServeMux()
	g.registerCloud(mux)
	for _, route := range []string{"GET /submit.php", "POST /submit.php", "POST /mapi.php", "GET /api.php", "POST /api.php"} {
		mux.HandleFunc(route, g.epay)
	}
	mux.HandleFunc("POST /api/v1/payments", g.restCreatePayment)
	mux.HandleFunc("GET /api/v1/payments/{id}", g.restGetPayment)
	for _, route := range []string{"POST /admin/login", "POST /admin/logout", "GET /admin/state", "POST /admin/shop", "POST /admin/merchant", "POST /admin/probe", "POST /admin/check", "POST /admin/resend"} {
		mux.HandleFunc(route, g.adminAccess(g.admin))
	}
	mux.HandleFunc("GET /checkout/{token}", g.checkout)
	mux.HandleFunc("GET /qr/{token}", g.checkout)
	mux.Handle("GET /assets/", http.FileServerFS(web.FS))
	for path, file := range map[string]string{"GET /admin": "admin.html", "GET /cashier/{token}": "cashier.html"} {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if file == "admin.html" && !g.adminOrigin(r) {
				http.Redirect(w, r, g.origin+"/admin", http.StatusSeeOther)
				return
			}
			http.ServeFileFS(w, r, web.FS, file)
		})
	}
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		if g.db.PingContext(r.Context()) != nil {
			respond(w, 503, result{"ok": false})
			return
		}
		respond(w, 200, result{"ok": true})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; object-src 'none'")
		r.Body = http.MaxBytesReader(w, r.Body, 32768)
		mux.ServeHTTP(w, r)
	})
}

func main() {
	syscall.Umask(0077)
	origin := strings.TrimRight(os.Getenv("PUBLIC_URL"), "/")
	admin := os.Getenv("ADMIN_TOKEN")
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || origin != "https://"+u.Host || len(admin) < 32 {
		log.Fatal("require PUBLIC_URL (HTTPS origin) and ADMIN_TOKEN (32+ bytes)")
	}
	if len(os.Getenv("CLOUD_VAULT_KEY")) < 32 {
		log.Fatal("CLOUD_VAULT_KEY must contain at least 32 bytes")
	}
	if m := cloudMailer(); (m.resendKey != "" || m.resendFrom != "") && !m.enabled() {
		log.Fatal("Resend configuration incomplete")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "gateway.db?_busy_timeout=5000&_journal_mode=WAL"
	}
	db, err := openDB(dsn)
	if err != nil {
		log.Fatal("database initialization failed")
	}
	defer db.Close()
	if isPostgres(dsn) {
		db.SetMaxOpenConns(24)
		db.SetMaxIdleConns(12)
		db.SetConnMaxLifetime(5 * time.Minute)
	} else {
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
	}
	g := Gateway{db: db, origin: origin, adminToken: admin, callbacks: notificationClient()}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go g.run(ctx)
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	server := http.Server{Handler: g.handler(), Addr: addr, ReadTimeout: 15 * time.Second, WriteTimeout: 100 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 32768}
	go func() {
		if err := server.ListenAndServe(); err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdown)
}
