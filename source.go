package main

import (
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"strings"
)

//go:embed cloudstatic
var cloudFiles embed.FS

func (g *Gateway) registerCloud(mux *http.ServeMux) {
	static, _ := fs.Sub(cloudFiles, "cloudstatic")
	mux.HandleFunc("POST /cloud/cap/challenge", g.capHandler)
	mux.HandleFunc("POST /cloud/cap/redeem", g.capHandler)
	mux.HandleFunc("GET /docs/merchant.py", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="merchant.py"`)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		http.ServeFileFS(w, r, static, "merchant.py")
	})
	mux.Handle("GET /cloud-assets/", http.FileServerFS(static))
	for _, path := range []string{"/{$}", "/login", "/register", "/verify", "/forgot", "/reset", "/docs", "/terms", "/privacy", "/dashboard", "/dashboard/"} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			frames := "frame-src 'none'; "
			if r.URL.Path == "/dashboard" || strings.HasPrefix(r.URL.Path, "/dashboard/") {
				frames = "frame-src https://catfk.com https://www.shuzifa.com; "
			}
			w.Header().Set("Content-Security-Policy", frames+"default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; worker-src 'self' blob:; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; object-src 'none'; form-action 'self'")
			file := "index.html"
			switch r.URL.Path {
			case "/docs", "/terms", "/privacy":
				file = r.URL.Path[1:] + ".html"
			}
			http.ServeFileFS(w, r, static, file)
		})
	}
	for _, route := range []string{"GET /admin/cloud", "POST /admin/code", "POST /admin/account"} {
		mux.HandleFunc(route, g.adminAccess(g.cloudAdmin))
	}
	for _, route := range []string{"GET /cloud/config", "POST /cloud/register", "POST /cloud/verify", "POST /cloud/login", "POST /cloud/logout", "POST /cloud/forgot", "POST /cloud/reset", "GET /cloud/state", "GET /cloud/orders", "GET /cloud/logs", "POST /cloud/check", "POST /cloud/resend", "POST /cloud/checkin", "POST /cloud/shop", "POST /cloud/app", "POST /cloud/inspect", "POST /cloud/probe", "POST /cloud/domain", "POST /cloud/redeem", "POST /cloud/subscribe", "GET /cloud/subscription"} {
		mux.HandleFunc(route, g.cloudAPI)
	}
}
func (g *Gateway) cloudAPI(w http.ResponseWriter, r *http.Request) {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if !g.adminOrigin(r) || (r.Method == "POST" && (media != "application/json" || r.Header.Get("Origin") != g.origin)) {
		respond(w, 403, result{"msg": "请从本站 HTTPS 页面访问"})
		return
	}
	switch r.URL.Path {
	case "/cloud/config", "/cloud/register", "/cloud/verify", "/cloud/login", "/cloud/logout", "/cloud/forgot", "/cloud/reset":
		g.cloudAuth(w, r)
		return
	}
	u, ok := g.cloudUser(r)
	if !ok || u.Disabled {
		respond(w, 401, result{"msg": "请重新登录"})
		return
	}
	if r.URL.Path == "/cloud/checkin" {
		if !g.authAllow("checkin/"+u.ID, 20, g.currentTime().Unix()) {
			respond(w, 429, result{"msg": "操作频繁，请稍后再试"})
			return
		}
		g.cloudCheckin(w, r, u)
		return
	}
	if r.Method == "POST" && !g.authAllow("action/"+u.ID+r.URL.Path, 60, g.currentTime().Unix()) {
		respond(w, 429, result{"msg": "操作频繁，请稍后再试"})
		return
	}
	switch r.URL.Path {
	case "/cloud/state", "/cloud/orders", "/cloud/logs", "/cloud/check", "/cloud/resend":
		g.cloudOrders(w, r, u)
	case "/cloud/shop", "/cloud/app", "/cloud/domain", "/cloud/probe":
		g.cloudResources(w, r, u)
	case "/cloud/inspect":
		g.inspectShop(w, r, u)
	case "/cloud/subscribe":
		g.subscribe(w, r, u)
	case "/cloud/subscription":
		g.subscriptionList(w, u)
	case "/cloud/redeem":
		g.cloudRedeem(w, r, u)
	default:
		http.NotFound(w, r)
	}
}
