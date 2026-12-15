// Command gate puts a Nostr login in front of the FIPS DNS admin pages.
//
// The hub (127.0.0.1:8080) and Pi-hole's admin page (127.0.0.1:8053) stay on
// this server's loopback. The gate listens on one home-network address and
// lets a browser through to them only after the owner's Nostr signer (a
// NIP-07 browser extension, or any signer such as a NIP-46 bunker through
// `nak`) has signed a one-time NIP-98 challenge (nip98.go). The owner is one
// public key, fixed in the config; every other key is refused.
//
// After a good login the browser gets a random session cookie: HttpOnly,
// SameSite=Strict, short-lived, kept only in this process's memory (a restart
// logs everyone out). Every request with it is proxied: /admin/ and /api/
// (except the hub's own /api/status) to Pi-hole, everything else to the hub.
// Pi-hole still asks for its own password behind the gate.
//
// Guards that do not depend on the login:
//   - GATE_LISTEN must be one concrete address; 0.0.0.0 and :: are refused,
//     so it can never come up on the mesh (fips0) or every interface.
//   - Upstreams must be loopback addresses.
//   - The Host header must be the gate's own address (DNS rebinding).
//   - Only private-range clients are served.
//
// Config (environment):
//
//	GATE_LISTEN   192.168.4.82:8088   required, an IP literal and port
//	GATE_OWNER    64-hex or npub      required, the only key that may log in
//	GATE_HUB      127.0.0.1:8080      hub upstream
//	GATE_PIHOLE   127.0.0.1:8053      Pi-hole upstream
//	GATE_SESSION  30m                 session life (1m to 12h)
package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	// Set on every proxied request (any value a client sent is replaced).
	viaGateHeader = "X-Fips-Dns-Gate"
	cookieName    = "fips_gate"
	maxSessions   = 32
	maxFailures   = 10
	lockout       = 5 * time.Minute
	maxLockouts   = 256
)

type config struct {
	listen  netip.AddrPort
	owner   string // 64 lowercase hex
	hub     netip.AddrPort
	pihole  netip.AddrPort
	session time.Duration
}

func loadConfig(get func(string) string) (*config, error) {
	c := &config{}
	listen := strings.TrimSpace(get("GATE_LISTEN"))
	if listen == "" {
		return nil, errors.New("GATE_LISTEN is required (this server's home-network address and a port, e.g. 192.168.4.82:8088)")
	}
	ap, err := netip.ParseAddrPort(listen)
	if err != nil {
		return nil, fmt.Errorf("GATE_LISTEN %q: want an IP address and port: %v", listen, err)
	}
	if ap.Addr().IsUnspecified() {
		return nil, fmt.Errorf("GATE_LISTEN %q listens on every interface, the mesh included; name the one home-network address", listen)
	}
	if ap.Port() == 0 {
		return nil, fmt.Errorf("GATE_LISTEN %q: port 0", listen)
	}
	c.listen = ap

	owner, err := parseOwner(get("GATE_OWNER"))
	if err != nil {
		return nil, err
	}
	c.owner = owner

	for _, u := range []struct {
		key, def string
		dst      *netip.AddrPort
	}{{"GATE_HUB", "127.0.0.1:8080", &c.hub}, {"GATE_PIHOLE", "127.0.0.1:8053", &c.pihole}} {
		v := strings.TrimSpace(get(u.key))
		if v == "" {
			v = u.def
		}
		ap, err := netip.ParseAddrPort(v)
		if err != nil || !ap.Addr().IsLoopback() {
			return nil, fmt.Errorf("%s %q: want a loopback address and port", u.key, v)
		}
		*u.dst = ap
	}

	c.session = 30 * time.Minute
	if v := strings.TrimSpace(get("GATE_SESSION")); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Minute || d > 12*time.Hour {
			return nil, fmt.Errorf("GATE_SESSION %q: want a duration from 1m to 12h", v)
		}
		c.session = d
	}
	return c, nil
}

func parseOwner(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	if strings.HasPrefix(v, "npub1") {
		k, err := decodeNpub(v)
		if err != nil {
			return "", fmt.Errorf("GATE_OWNER: %v", err)
		}
		return hex.EncodeToString(k[:]), nil
	}
	if !isHex(v, 64) {
		return "", errors.New("GATE_OWNER is required: the owner's public key, as an npub or 64 hex characters")
	}
	return v, nil
}

// origin is how browsers name the gate: the only Host it answers to.
func (c *config) origin() string { return "http://" + c.listen.String() }

type sessions struct {
	mu  sync.Mutex
	m   map[string]session // sha256(cookie) -> session
	now func() time.Time
}

// session is bound to the address that logged in: a cookie that leaks to
// another machine is worth nothing there.
type session struct {
	exp  time.Time
	addr netip.Addr
}

func sessionKey(tok string) string {
	h := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(h[:])
}

func (s *sessions) create(ttl time.Duration, addr netip.Addr) string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	tok := hex.EncodeToString(b[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for k, v := range s.m {
		if now.After(v.exp) {
			delete(s.m, k)
		}
	}
	for len(s.m) >= maxSessions {
		var oldest string
		var oldestExp time.Time
		for k, v := range s.m {
			if oldest == "" || v.exp.Before(oldestExp) {
				oldest, oldestExp = k, v.exp
			}
		}
		delete(s.m, oldest)
	}
	s.m[sessionKey(tok)] = session{exp: now.Add(ttl), addr: addr}
	return tok
}

func (s *sessions) valid(tok string, addr netip.Addr) bool {
	if !isHex(tok, 64) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := sessionKey(tok)
	v, ok := s.m[k]
	if ok && s.now().After(v.exp) {
		delete(s.m, k)
		return false
	}
	return ok && v.addr == addr
}

func (s *sessions) end(tok string) {
	s.mu.Lock()
	delete(s.m, sessionKey(tok))
	s.mu.Unlock()
}

// failures locks an address out after maxFailures refused logins.
type failures struct {
	mu  sync.Mutex
	m   map[netip.Addr]*failRec
	now func() time.Time
}

type failRec struct {
	n     int
	until time.Time
}

func (f *failures) locked(a netip.Addr) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.m[a]
	return r != nil && r.n >= maxFailures && f.now().Before(r.until)
}

func (f *failures) fail(a netip.Addr) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	r := f.m[a]
	if r == nil || now.After(r.until) {
		if len(f.m) >= maxLockouts {
			for k, v := range f.m {
				if now.After(v.until) {
					delete(f.m, k)
				}
			}
			if len(f.m) >= maxLockouts {
				return // full of live entries; the listener is LAN-only anyway
			}
		}
		r = &failRec{}
		f.m[a] = r
	}
	r.n++
	r.until = now.Add(lockout)
}

func (f *failures) clear(a netip.Addr) {
	f.mu.Lock()
	delete(f.m, a)
	f.mu.Unlock()
}

type gate struct {
	cfg        *config
	now        func() time.Time
	challenges *challenges
	sessions   *sessions
	failures   *failures
	hub        *httputil.ReverseProxy
	pihole     *httputil.ReverseProxy
}

func newGate(cfg *config, now func() time.Time) *gate {
	g := &gate{
		cfg:        cfg,
		now:        now,
		challenges: newChallenges(now),
		sessions:   &sessions{m: map[string]session{}, now: now},
		failures:   &failures{m: map[netip.Addr]*failRec{}, now: now},
	}
	g.hub = g.proxy(cfg.hub)
	g.pihole = g.proxy(cfg.pihole)
	return g
}

func (g *gate) proxy(up netip.AddrPort) *httputil.ReverseProxy {
	target := &url.URL{Scheme: "http", Host: up.String()}
	upOrigin := target.String()
	gateOrigin := g.cfg.origin()
	return &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			// Upstreams check that Host and Origin name their own loopback
			// address; to them, the gate is a browser on this computer.
			r.Out.Host = up.String()
			stripGateCookie(r.Out.Header)
			// Rewrite already drops X-Forwarded-*; nothing else a client
			// sends may claim an address either.
			r.Out.Header.Del("X-Real-IP")
			r.Out.Header.Del("Forwarded")
			// Tell the hub this browser is on the home network, not on this
			// computer: the Host above makes it look local, and the hub's
			// Reset is for this computer only (hub/reset.go).
			r.Out.Header.Set(viaGateHeader, "1")
			// ServeHTTP has already refused any foreign Origin.
			if o := r.Out.Header.Get("Origin"); o != "" {
				r.Out.Header.Set("Origin", upOrigin)
			}
			if ref := r.Out.Header.Get("Referer"); ref != "" {
				if rest, ok := cutPrefixFold(ref, gateOrigin); ok {
					r.Out.Header.Set("Referer", upOrigin+rest)
				} else {
					r.Out.Header.Del("Referer")
				}
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			if loc := resp.Header.Get("Location"); loc != "" {
				if rest, ok := cutPrefixFold(loc, upOrigin); ok {
					resp.Header.Set("Location", gateOrigin+rest)
				}
			}
			// An upstream never gets to set or clear the gate's own cookie.
			if sc := resp.Header.Values("Set-Cookie"); len(sc) > 0 {
				resp.Header.Del("Set-Cookie")
				for _, c := range sc {
					if !strings.HasPrefix(strings.TrimSpace(c), cookieName+"=") {
						resp.Header.Add("Set-Cookie", c)
					}
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			log.Printf("upstream %s: %v", up, err)
			http.Error(w, "That admin page is not answering on this server right now.", http.StatusBadGateway)
		},
	}
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		rest := s[len(prefix):]
		if rest == "" || rest[0] == '/' || rest[0] == '?' {
			return rest, true
		}
	}
	return "", false
}

func stripGateCookie(h http.Header) {
	cs := h.Values("Cookie")
	if len(cs) == 0 {
		return
	}
	h.Del("Cookie")
	var keep []string
	for _, line := range cs {
		for _, part := range strings.Split(line, ";") {
			p := strings.TrimSpace(part)
			if p == "" || strings.HasPrefix(p, cookieName+"=") {
				continue
			}
			keep = append(keep, p)
		}
	}
	if len(keep) > 0 {
		h.Set("Cookie", strings.Join(keep, "; "))
	}
}

// toPihole: Pi-hole's admin page lives under /admin/ and talks to /api/.
// The hub has one API route of its own, /api/status, which stays with it.
func toPihole(path string) bool {
	if path == "/admin" || strings.HasPrefix(path, "/admin/") {
		return true
	}
	return strings.HasPrefix(path, "/api/") && path != "/api/status"
}

func clientAddr(r *http.Request) (netip.Addr, bool) {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	a := ap.Addr().Unmap()
	return a, a.IsPrivate() || a.IsLoopback()
}

func securityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
}

func (g *gate) loginURL(nonce string) string {
	return g.cfg.origin() + "/_gate/login?c=" + nonce
}

// sameOrigin refuses requests another page started. Cookies ignore the
// port, so a page on any other port of this address (NV on :8090, say) is
// "same-site" and its requests carry the gate's SameSite=Strict cookie; only
// Origin and Sec-Fetch-Site tell them apart. A missing Origin is trusted
// (curl, a typed URL, top-level GETs); a browser that sends one must send
// the gate's.
func (g *gate) sameOrigin(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
	default:
		return false
	}
	o := r.Header.Get("Origin")
	return o == "" || strings.EqualFold(o, g.cfg.origin())
}

func (g *gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.EqualFold(r.Host, g.cfg.listen.String()) {
		http.Error(w, "Open this page at "+g.cfg.origin()+"/", http.StatusMisdirectedRequest)
		return
	}
	addr, ok := clientAddr(r)
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.URL.Path {
	case "/_gate/login":
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			securityHeaders(w)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte(loginPage))
		case http.MethodPost:
			g.login(w, r, addr)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
		return
	case "/_gate/login.js":
		securityHeaders(w)
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Write([]byte(loginJS))
		return
	case "/_gate/challenge":
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		securityHeaders(w)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"url":    g.loginURL(g.challenges.issue(addr)),
			"method": "POST",
			"kind":   httpAuthKind,
			"now":    g.now().Unix(),
		})
		return
	case "/_gate/logout":
		if r.Method != http.MethodPost || !g.sameOrigin(r) {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if c, err := r.Cookie(cookieName); err == nil {
			g.sessions.end(c.Value)
		}
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		http.Redirect(w, r, "/_gate/login", http.StatusSeeOther)
		return
	case "/_gate/healthz":
		w.Write([]byte("ok\n"))
		return
	}

	if !g.sameOrigin(r) {
		http.Error(w, "Refused: this request came from another page.", http.StatusForbidden)
		return
	}
	c, err := r.Cookie(cookieName)
	if err != nil || !g.sessions.valid(c.Value, addr) {
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && !strings.HasPrefix(r.URL.Path, "/api/") {
			http.Redirect(w, r, "/_gate/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		http.Error(w, "log in first", http.StatusUnauthorized)
		return
	}
	if toPihole(r.URL.Path) {
		g.pihole.ServeHTTP(w, r)
	} else {
		g.hub.ServeHTTP(w, r)
	}
}

func (g *gate) login(w http.ResponseWriter, r *http.Request, addr netip.Addr) {
	securityHeaders(w)
	if g.failures.locked(addr) {
		http.Error(w, "Too many refused logins from this address. Wait five minutes.", http.StatusTooManyRequests)
		return
	}
	refuse := func(why string, pub string) {
		g.failures.fail(addr)
		if pub == "" {
			pub = "-"
		}
		log.Printf("login refused from %s (key %s): %s", addr, pub, why)
		http.Error(w, "Login refused: "+why, http.StatusForbidden)
	}
	if !g.sameOrigin(r) {
		refuse("wrong origin", "")
		return
	}
	nonce := r.URL.Query().Get("c")
	// Take the nonce before anything else can fail: one try per challenge.
	if !isHex(nonce, 64) || !g.challenges.take(nonce) {
		refuse("this challenge is unknown, used or expired; start again", "")
		return
	}
	ev, err := parseAuthHeader(r.Header.Get("Authorization"))
	if err != nil {
		refuse(err.Error(), "")
		return
	}
	if err := verifyLogin(ev, g.loginURL(nonce), g.cfg.owner, g.now()); err != nil {
		refuse(err.Error(), ev.PubKey)
		return
	}
	g.failures.clear(addr)
	tok := g.sessions.create(g.cfg.session, addr)
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    tok,
		Path:     "/",
		MaxAge:   int(g.cfg.session / time.Second),
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	log.Printf("login ok from %s (key %s), session %s", addr, ev.PubKey, g.cfg.session)
	w.WriteHeader(http.StatusNoContent)
}

func main() {
	log.SetFlags(0)
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		log.Fatal(err)
	}
	if len(os.Args) > 1 && os.Args[1] == "check" {
		fmt.Printf("listen %s, owner %s, hub %s, pihole %s, session %s\n", cfg.listen, cfg.owner, cfg.hub, cfg.pihole, cfg.session)
		return
	}
	ln, err := net.Listen("tcp", cfg.listen.String())
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{
		Handler:           newGate(cfg, time.Now),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}
	log.Printf("gate on %s for key %s: /admin/ -> %s, rest -> %s", cfg.origin(), cfg.owner, cfg.pihole, cfg.hub)
	log.Fatal(srv.Serve(ln))
}
