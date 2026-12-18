package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Self-hosted Cap SHA-256 protocol. The database is shared by issuers and
// validators so a restart or another worker cannot redeem a proof twice.
const capSchema = `
CREATE TABLE IF NOT EXISTS cap_once (digest TEXT PRIMARY KEY,expires BIGINT NOT NULL);
CREATE INDEX IF NOT EXISTS cap_expiry ON cap_once(expires);`
const capCount = 50

func capPart(seed string, size int) string {
	var out strings.Builder
	state := uint32(2166136261)
	for i := 0; i < len(seed); i++ {
		state = (state ^ uint32(seed[i])) * 16777619
	}
	for out.Len() < size {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		fmt.Fprintf(&out, "%08x", state)
	}
	return out.String()[:size]
}

func (g *Gateway) takeCap(kind, value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	r, err := g.db.Exec("DELETE FROM cap_once WHERE digest=$1 AND expires>$2", authDigest(kind+":"+value), time.Now().Unix())
	if err != nil {
		return false
	}
	n, err := r.RowsAffected()
	return err == nil && n == 1
}

func (g *Gateway) capHandler(w http.ResponseWriter, r *http.Request) {
	fail := func(n int) { respond(w, n, result{"success": false, "message": "验证未完成，请重试"}) }
	if !g.adminOrigin(r) || r.Header.Get("Origin") != g.origin {
		fail(403)
		return
	}
	now := time.Now().Unix()
	if !g.authAllow("cap/"+clientAddress(r), 360, now) {
		fail(429)
		return
	}
	challenge := r.URL.Path == "/cloud/cap/challenge"
	kind, token := "proof", secret(24)
	if challenge {
		kind, token = "challenge", secret(25)
		if _, err := g.db.Exec("DELETE FROM cap_once WHERE expires<=$1", now); err != nil {
			fail(503)
			return
		}
	} else {
		var input struct {
			Token     string
			Solutions []uint64
		}
		if json.NewDecoder(r.Body).Decode(&input) != nil || len(input.Token) != 50 || len(input.Solutions) != capCount || !g.takeCap("challenge", input.Token) {
			fail(400)
			return
		}
		for i, v := range input.Solutions {
			seed := input.Token + strconv.Itoa(i+1)
			if v > 1<<53-1 || !strings.HasPrefix(authDigest(capPart(seed, 32)+strconv.FormatUint(v, 10)), capPart(seed+"d", 4)) {
				fail(400)
				return
			}
		}
	}
	until := now + 300
	if _, err := g.db.Exec("INSERT INTO cap_once(digest,expires) VALUES($1,$2)", authDigest(kind+":"+token), until); err != nil {
		fail(503)
		return
	}
	data := result{"token": token, "expires": until * 1000}
	if challenge {
		data["challenge"] = result{"c": capCount, "s": 32, "d": 4}
	} else {
		data["success"] = true
	}
	respond(w, 200, data)
}
