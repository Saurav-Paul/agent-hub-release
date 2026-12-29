package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net"
	"net/http"
	"sync"
	"time"
)

const pairTTL = 10 * time.Minute
const redeemPath = "/api/pair/redeem"

// A Home Screen app can inherit cookies from Safari, but not localStorage.
// Only keep a one-use ticket digest. Restarting the core, rotating its key
// or moving to a different host invalidates any outstanding handoff.
type phonePairings struct {
	mu      sync.Mutex
	tickets map[[32]byte]time.Time
}

func ticketID(host, key, token string) [32]byte {
	return sha256.Sum256([]byte(host + "\x00" + key + "\x00" + token))
}

func (p *phonePairings) issue(host, key string, now time.Time) string {
	var b [32]byte
	rand.Read(b[:])
	token := base64.RawURLEncoding.EncodeToString(b[:])
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.tickets == nil {
		p.tickets = make(map[[32]byte]time.Time)
	}
	for id, until := range p.tickets {
		if !now.Before(until) {
			delete(p.tickets, id)
		}
	}
	if len(p.tickets) >= 64 {
		return ""
	}
	p.tickets[ticketID(host, key, token)] = now.Add(pairTTL)
	return token
}

func (p *phonePairings) redeem(host, key, token string, now time.Time) bool {
	id := ticketID(host, key, token)
	p.mu.Lock()
	defer p.mu.Unlock()
	until, ok := p.tickets[id]
	delete(p.tickets, id)
	return ok && now.Before(until)
}

func (p *phonePairings) serve(w http.ResponseWriter, r *http.Request, key string, keyed bool) {
	w.Header().Set("Cache-Control", "no-store")
	// Serve overwrites X-Forwarded-Proto. Trust that header only from the
	// loopback proxy. An unauthenticated redemption never reaches the mux.
	peer, _, _ := net.SplitHostPort(r.RemoteAddr)
	https := r.TLS != nil || net.ParseIP(peer).IsLoopback() && r.Header.Get("X-Forwarded-Proto") == "https"
	site := r.Header.Get("Sec-Fetch-Site")
	if !https || r.Header.Get("Origin") != "https://"+r.Host || (site != "" && site != "same-origin") || r.Header.Get("Content-Type") != "application/json" {
		fail(w, 403, "pairing requires same-origin HTTPS")
		return
	}
	c := &http.Cookie{Name: "__Secure-agent-hub-pair", Path: redeemPath, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode}
	if r.URL.Path == redeemPath {
		c.MaxAge = -1
		http.SetCookie(w, c)
		ticket, err := r.Cookie(c.Name)
		if err != nil || !p.redeem(r.Host, key, ticket.Value, time.Now()) {
			fail(w, 401, "pairing expired or unavailable")
			return
		}
		writeJSON(w, 200, map[string]string{"key": key})
		return
	}
	if !keyed {
		fail(w, 401, "key required")
		return
	}
	c.Value = p.issue(r.Host, key, time.Now())
	if c.Value == "" {
		fail(w, 429, "too many pending pairings")
		return
	}
	c.MaxAge = int(pairTTL.Seconds())
	http.SetCookie(w, c)
	w.WriteHeader(http.StatusNoContent)
}
