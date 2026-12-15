package main

// Every key in these tests is a throwaway made for them. Nothing here signs
// as the real owner.

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// --- a BIP-340 signer, for tests only -------------------------------------

type testKey struct {
	d   *big.Int
	pub string // x-only, hex
}

func newTestKey(seed string) testKey {
	h := sha256.Sum256([]byte("fips-dns gate test key " + seed))
	d := new(big.Int).SetBytes(h[:])
	d.Mod(d, curveN)
	P := pointMul(generator, d)
	return testKey{d: d, pub: hex.EncodeToString(pad32(P.x))}
}

func pad32(v *big.Int) []byte {
	b := make([]byte, 32)
	v.FillBytes(b)
	return b
}

func (k testKey) sign(msg []byte) []byte {
	d := new(big.Int).Set(k.d)
	P := pointMul(generator, d)
	if P.y.Bit(0) == 1 {
		d.Sub(curveN, d)
	}
	aux := make([]byte, 32)
	ah := taggedHash("BIP0340/aux", aux)
	t := pad32(d)
	for i := range t {
		t[i] ^= ah[i]
	}
	px := pad32(P.x)
	kh := taggedHash("BIP0340/nonce", t, px, msg)
	k0 := new(big.Int).SetBytes(kh[:])
	k0.Mod(k0, curveN)
	R := pointMul(generator, k0)
	if R.y.Bit(0) == 1 {
		k0.Sub(curveN, k0)
	}
	rx := pad32(R.x)
	eh := taggedHash("BIP0340/challenge", rx, px, msg)
	e := new(big.Int).SetBytes(eh[:])
	e.Mod(e, curveN)
	s := new(big.Int).Mul(e, d)
	s.Add(s, k0).Mod(s, curveN)
	return append(rx, pad32(s)...)
}

func (k testKey) signEvent(e *nostrEvent) {
	e.PubKey = k.pub
	sum := sha256.Sum256(e.serialize())
	e.ID = hex.EncodeToString(sum[:])
	e.Sig = hex.EncodeToString(k.sign(sum[:]))
}

// --- signatures -----------------------------------------------------------

// Signed by `nak event` (a real Nostr signer) with a throwaway key, so the
// id serialization and the BIP-340 check are proven against outside code,
// not only against the test signer above.
const nakFixture = `{"kind":27235,"id":"56ab3b86a53b58231b286ad7333d8c204c3a8feba0a6bf47967047f06b160593","pubkey":"a55702e0b6771e151762d56dce969e91d2598540f84c5ee58f8882651e0ac835","created_at":1797350000,"tags":[["u","http://192.168.4.82:8088/_gate/login?c=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"],["method","POST"]],"content":"","sig":"bf3cf0e19bdeb09d338a760e8dcbe2fa7e4a8aa003ff96250fc7ef0983961376ec827c9dd53ae1f9fb21786fa0d93315c8ae8ff0ced2dcacda207a51b3da1bab"}`

const nakFixtureURL = "http://192.168.4.82:8088/_gate/login?c=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func fixture(t *testing.T) *nostrEvent {
	t.Helper()
	var e nostrEvent
	if err := json.Unmarshal([]byte(nakFixture), &e); err != nil {
		t.Fatal(err)
	}
	return &e
}

func TestNakSignedEventVerifies(t *testing.T) {
	e := fixture(t)
	if err := e.checkSignature(); err != nil {
		t.Fatalf("nak-signed event: %v", err)
	}
	if err := verifyLogin(e, nakFixtureURL, e.PubKey, time.Unix(e.CreatedAt+5, 0)); err != nil {
		t.Fatalf("verifyLogin: %v", err)
	}
}

func TestTamperedEventsFail(t *testing.T) {
	for name, mut := range map[string]func(e *nostrEvent){
		"sig bit":    func(e *nostrEvent) { e.Sig = flipHex(e.Sig) },
		"id":         func(e *nostrEvent) { e.ID = flipHex(e.ID) },
		"content":    func(e *nostrEvent) { e.Content = "x" },
		"created_at": func(e *nostrEvent) { e.CreatedAt++ },
		"u tag":      func(e *nostrEvent) { e.Tags[0][1] += "b" },
		"pubkey":     func(e *nostrEvent) { e.PubKey = newTestKey("other").pub },
	} {
		e := fixture(t)
		mut(e)
		if err := e.checkSignature(); err == nil {
			t.Errorf("%s: tampered event still verifies", name)
		}
	}
}

func flipHex(s string) string {
	b, _ := hex.DecodeString(s)
	b[len(b)-1] ^= 1
	return hex.EncodeToString(b)
}

func TestTestSignerAgreesWithVerify(t *testing.T) {
	k := newTestKey("a")
	msg := sha256.Sum256([]byte("hello"))
	pub, _ := hex.DecodeString(k.pub)
	if !schnorrVerify(pub, msg[:], k.sign(msg[:])) {
		t.Fatal("own signature does not verify")
	}
	other, _ := hex.DecodeString(newTestKey("b").pub)
	if schnorrVerify(other, msg[:], k.sign(msg[:])) {
		t.Fatal("signature verifies under the wrong key")
	}
}

func TestSerializeEscapesLikeNIP01(t *testing.T) {
	e := &nostrEvent{PubKey: "ab", CreatedAt: 1, Kind: 1, Tags: [][]string{{"t", "<&>"}}, Content: "a\"\\\n "}
	want := "[0,\"ab\",1,1,[[\"t\",\"<&>\"]],\"a\\\"\\\\\\n \"]"
	if got := string(e.serialize()); got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}

// --- config ---------------------------------------------------------------

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestConfigRefusesWildcardAndRemoteUpstreams(t *testing.T) {
	owner := newTestKey("owner").pub
	for _, bad := range []map[string]string{
		{"GATE_LISTEN": "0.0.0.0:8088", "GATE_OWNER": owner},
		{"GATE_LISTEN": "[::]:8088", "GATE_OWNER": owner},
		{"GATE_LISTEN": ":8088", "GATE_OWNER": owner},
		{"GATE_LISTEN": "fips-dns.local:8088", "GATE_OWNER": owner},
		{"GATE_LISTEN": "192.168.4.82:8088"},
		{"GATE_LISTEN": "192.168.4.82:8088", "GATE_OWNER": "abc"},
		{"GATE_LISTEN": "192.168.4.82:8088", "GATE_OWNER": owner, "GATE_HUB": "192.168.4.82:8080"},
		{"GATE_LISTEN": "192.168.4.82:8088", "GATE_OWNER": owner, "GATE_PIHOLE": "10.0.0.1:80"},
		{"GATE_LISTEN": "192.168.4.82:8088", "GATE_OWNER": owner, "GATE_SESSION": "48h"},
	} {
		if _, err := loadConfig(env(bad)); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	c, err := loadConfig(env(map[string]string{"GATE_LISTEN": "192.168.4.82:8088", "GATE_OWNER": owner}))
	if err != nil {
		t.Fatal(err)
	}
	if c.session != 30*time.Minute || c.hub.String() != "127.0.0.1:8080" || c.pihole.String() != "127.0.0.1:8053" {
		t.Fatalf("defaults: %+v", c)
	}
}

func TestOwnerAsNpub(t *testing.T) {
	// npub of the nak fixture's throwaway key, made by `nak encode npub`.
	got, err := parseOwner("npub154ts9c9kwu0p29mz64kua957j8f9np2qlpx9aev03zpx28s2eq6s2gts60")
	if err != nil {
		t.Fatal(err)
	}
	if got != "a55702e0b6771e151762d56dce969e91d2598540f84c5ee58f8882651e0ac835" {
		t.Fatalf("got %s", got)
	}
}

// --- the gate, end to end -------------------------------------------------

type upstream struct {
	srv  *httptest.Server
	mu   sync.Mutex
	last *http.Request
}

func newUpstream(t *testing.T, name string) *upstream {
	u := &upstream{}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		u.last = r.Clone(r.Context())
		u.mu.Unlock()
		if r.URL.Path == "/admin/redirect" {
			http.Redirect(w, r, "http://"+r.Host+"/admin/login", http.StatusFound)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "evil"})
		http.SetCookie(w, &http.Cookie{Name: "sid", Value: "upstream"})
		w.Write([]byte(name))
	}))
	t.Cleanup(u.srv.Close)
	return u
}

type rig struct {
	t           *testing.T
	g           *gate
	clock       time.Time
	owner       testKey
	hub, pihole *upstream
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, clock: time.Unix(1797350000, 0), owner: newTestKey("owner")}
	r.hub, r.pihole = newUpstream(t, "hub"), newUpstream(t, "pihole")
	cfg, err := loadConfig(env(map[string]string{
		"GATE_LISTEN": "192.168.4.82:8088",
		"GATE_OWNER":  r.owner.pub,
		"GATE_HUB":    strings.TrimPrefix(r.hub.srv.URL, "http://"),
		"GATE_PIHOLE": strings.TrimPrefix(r.pihole.srv.URL, "http://"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	r.g = newGate(cfg, func() time.Time { return r.clock })
	return r
}

func (r *rig) do(method, target string, mod func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Host = "192.168.4.82:8088"
	req.RemoteAddr = "192.168.4.20:50000"
	if mod != nil {
		mod(req)
	}
	w := httptest.NewRecorder()
	r.g.ServeHTTP(w, req)
	return w
}

func (r *rig) challenge() string {
	w := r.do("GET", "/_gate/challenge", nil)
	var c struct{ URL string }
	if err := json.Unmarshal(w.Body.Bytes(), &c); err != nil {
		r.t.Fatal(err)
	}
	return c.URL
}

func (r *rig) event(k testKey, u, method string, at time.Time) *nostrEvent {
	e := &nostrEvent{CreatedAt: at.Unix(), Kind: httpAuthKind, Tags: [][]string{{"u", u}, {"method", method}}}
	k.signEvent(e)
	return e
}

func (r *rig) post(u string, e *nostrEvent) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(e)
	pu, _ := url.Parse(u)
	return r.do("POST", pu.RequestURI(), func(req *http.Request) {
		req.Header.Set("Authorization", "Nostr "+base64.StdEncoding.EncodeToString(raw))
		req.Header.Set("Origin", "http://192.168.4.82:8088")
	})
}

func sessionCookie(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieName {
			return c
		}
	}
	return nil
}

func (r *rig) login() *http.Cookie {
	u := r.challenge()
	w := r.post(u, r.event(r.owner, u, "POST", r.clock))
	if w.Code != http.StatusNoContent {
		r.t.Fatalf("owner login: %d %s", w.Code, w.Body)
	}
	return sessionCookie(r.t, w)
}

func withCookie(c *http.Cookie) func(*http.Request) {
	return func(req *http.Request) {
		req.AddCookie(c)
		req.AddCookie(&http.Cookie{Name: "sid", Value: "pihole-session"})
	}
}

func TestNoSessionNoProxy(t *testing.T) {
	r := newRig(t)
	w := r.do("GET", "/admin/", nil)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/_gate/login?next=") {
		t.Fatalf("GET /admin/ without a session: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := r.do("POST", "/devices/add", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("POST without a session: %d", w.Code)
	}
	if w := r.do("GET", "/api/status", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("API without a session: %d", w.Code)
	}
	if r.hub.last != nil || r.pihole.last != nil {
		t.Fatal("an upstream was reached without a session")
	}
}

func TestOwnerLoginAndProxy(t *testing.T) {
	r := newRig(t)
	c := r.login()
	if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.MaxAge != 1800 {
		t.Fatalf("session cookie: %+v", c)
	}
	for path, want := range map[string]string{"/": "hub", "/api/status": "hub", "/docs/x": "hub", "/admin/": "pihole", "/admin": "pihole", "/api/auth": "pihole"} {
		w := r.do("GET", path, withCookie(c))
		if w.Code != 200 || w.Body.String() != want {
			t.Errorf("%s: %d %q, want %s", path, w.Code, w.Body, want)
		}
		for _, sc := range w.Result().Cookies() {
			if sc.Name == cookieName {
				t.Errorf("%s: upstream set the gate cookie", path)
			}
		}
	}
	// Upstreams see a loopback browser, without the gate's cookie.
	w := r.do("POST", "/devices/add", func(req *http.Request) {
		withCookie(c)(req)
		req.Header.Set("Origin", "http://192.168.4.82:8088")
		req.Header.Set("Referer", "http://192.168.4.82:8088/dashboard")
	})
	if w.Code != 200 {
		t.Fatalf("proxied POST: %d", w.Code)
	}
	got := r.hub.last
	hubHost := strings.TrimPrefix(r.hub.srv.URL, "http://")
	if got.Host != hubHost || got.Header.Get("Origin") != r.hub.srv.URL || got.Header.Get("Referer") != r.hub.srv.URL+"/dashboard" {
		t.Fatalf("hub saw Host %q Origin %q Referer %q", got.Host, got.Header.Get("Origin"), got.Header.Get("Referer"))
	}
	if ck := got.Header.Get("Cookie"); strings.Contains(ck, cookieName) || !strings.Contains(ck, "sid=pihole-session") {
		t.Fatalf("hub saw Cookie %q", ck)
	}
	// Upstream redirects to its own loopback come back as the gate's address.
	w = r.do("GET", "/admin/redirect", withCookie(c))
	if loc := w.Header().Get("Location"); loc != "http://192.168.4.82:8088/admin/login" {
		t.Fatalf("Location %q", loc)
	}
	// Logout ends the session.
	r.do("POST", "/_gate/logout", withCookie(c))
	if w := r.do("GET", "/", withCookie(c)); w.Code != http.StatusSeeOther {
		t.Fatalf("after logout: %d", w.Code)
	}
}

func TestWrongKeyIsRefused(t *testing.T) {
	r := newRig(t)
	u := r.challenge()
	w := r.post(u, r.event(newTestKey("intruder"), u, "POST", r.clock))
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), errNotOwner.Error()) {
		t.Fatalf("wrong key: %d %s", w.Code, w.Body)
	}
	if sessionCookie(t, w) != nil {
		t.Fatal("wrong key got a cookie")
	}
}

func TestReplayIsRefused(t *testing.T) {
	r := newRig(t)
	u := r.challenge()
	e := r.event(r.owner, u, "POST", r.clock)
	if w := r.post(u, e); w.Code != http.StatusNoContent {
		t.Fatalf("first use: %d %s", w.Code, w.Body)
	}
	if w := r.post(u, e); w.Code != http.StatusForbidden {
		t.Fatalf("replay: %d", w.Code)
	}
}

func TestFailedTryBurnsTheChallenge(t *testing.T) {
	r := newRig(t)
	u := r.challenge()
	r.post(u, r.event(newTestKey("intruder"), u, "POST", r.clock))
	if w := r.post(u, r.event(r.owner, u, "POST", r.clock)); w.Code != http.StatusForbidden {
		t.Fatalf("challenge reused after a failed try: %d", w.Code)
	}
}

func TestStaleOrMisboundEventsAreRefused(t *testing.T) {
	r := newRig(t)
	other := r.challenge()
	cases := map[string]func(u string) (*nostrEvent, func()){
		"challenge expired": func(u string) (*nostrEvent, func()) {
			return r.event(r.owner, u, "POST", r.clock.Add(3*time.Minute)), func() { r.clock = r.clock.Add(3 * time.Minute) }
		},
		"event too old": func(u string) (*nostrEvent, func()) {
			return r.event(r.owner, u, "POST", r.clock.Add(-90*time.Second)), nil
		},
		"event in future": func(u string) (*nostrEvent, func()) {
			return r.event(r.owner, u, "POST", r.clock.Add(90*time.Second)), nil
		},
		"other challenge": func(u string) (*nostrEvent, func()) { return r.event(r.owner, other, "POST", r.clock), nil },
		"method GET":      func(u string) (*nostrEvent, func()) { return r.event(r.owner, u, "GET", r.clock), nil },
		"other host in u": func(u string) (*nostrEvent, func()) {
			return r.event(r.owner, strings.Replace(u, "192.168.4.82", "evil.example", 1), "POST", r.clock), nil
		},
		"wrong kind": func(u string) (*nostrEvent, func()) {
			e := &nostrEvent{CreatedAt: r.clock.Unix(), Kind: 1, Tags: [][]string{{"u", u}, {"method", "POST"}}}
			r.owner.signEvent(e)
			return e, nil
		},
		"two u tags": func(u string) (*nostrEvent, func()) {
			e := &nostrEvent{CreatedAt: r.clock.Unix(), Kind: httpAuthKind, Tags: [][]string{{"u", u}, {"u", other}, {"method", "POST"}}}
			r.owner.signEvent(e)
			return e, nil
		},
	}
	for name, mk := range cases {
		u := r.challenge()
		e, before := mk(u)
		if before != nil {
			before()
		}
		if w := r.post(u, e); w.Code != http.StatusForbidden {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
		r.g.failures.clear(netip.MustParseAddr("192.168.4.20"))
	}
}

func TestCrossOriginLoginIsRefused(t *testing.T) {
	r := newRig(t)
	u := r.challenge()
	raw, _ := json.Marshal(r.event(r.owner, u, "POST", r.clock))
	pu, _ := url.Parse(u)
	w := r.do("POST", pu.RequestURI(), func(req *http.Request) {
		req.Header.Set("Authorization", "Nostr "+base64.StdEncoding.EncodeToString(raw))
		req.Header.Set("Origin", "http://evil.example")
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin login: %d", w.Code)
	}
}

func TestHostAndClientChecks(t *testing.T) {
	r := newRig(t)
	c := r.login()
	if w := r.do("GET", "/", func(req *http.Request) { withCookie(c)(req); req.Host = "rebind.example:8088" }); w.Code != http.StatusMisdirectedRequest {
		t.Fatalf("foreign Host: %d", w.Code)
	}
	if w := r.do("GET", "/", func(req *http.Request) { withCookie(c)(req); req.RemoteAddr = "8.8.8.8:1234" }); w.Code != http.StatusForbidden {
		t.Fatalf("public client: %d", w.Code)
	}
}

func TestSessionExpires(t *testing.T) {
	r := newRig(t)
	c := r.login()
	r.clock = r.clock.Add(29 * time.Minute)
	if w := r.do("GET", "/", withCookie(c)); w.Code != 200 {
		t.Fatalf("at 29 min: %d", w.Code)
	}
	r.clock = r.clock.Add(2 * time.Minute)
	if w := r.do("GET", "/", withCookie(c)); w.Code != http.StatusSeeOther {
		t.Fatalf("at 31 min: %d", w.Code)
	}
}

func TestLockoutAfterRepeatedFailures(t *testing.T) {
	r := newRig(t)
	for i := 0; i < maxFailures; i++ {
		u := r.challenge()
		r.post(u, r.event(newTestKey("intruder"), u, "POST", r.clock))
	}
	u := r.challenge()
	if w := r.post(u, r.event(r.owner, u, "POST", r.clock)); w.Code != http.StatusTooManyRequests {
		t.Fatalf("after %d failures: %d", maxFailures, w.Code)
	}
	r.clock = r.clock.Add(lockout + time.Second)
	r.login()
}

func TestForgedCookieIsRefused(t *testing.T) {
	r := newRig(t)
	r.login()
	forged := &http.Cookie{Name: cookieName, Value: strings.Repeat("ab", 32)}
	if w := r.do("GET", "/", withCookie(forged)); w.Code != http.StatusSeeOther {
		t.Fatalf("forged cookie: %d", w.Code)
	}
}

// --- review fixes (Tron, #67) ---------------------------------------------

// Cookies ignore the port, so a page on another port of this address is
// same-site and its requests carry the gate cookie. The gate itself must
// refuse them, not rely on the upstreams.
func TestCrossPortRequestsAreRefused(t *testing.T) {
	r := newRig(t)
	c := r.login()
	r.hub.last = nil
	for name, mod := range map[string]func(*http.Request){
		"Sec-Fetch-Site same-site":  func(req *http.Request) { req.Header.Set("Sec-Fetch-Site", "same-site") },
		"Sec-Fetch-Site cross-site": func(req *http.Request) { req.Header.Set("Sec-Fetch-Site", "cross-site") },
		"Origin other port":         func(req *http.Request) { req.Header.Set("Origin", "http://192.168.4.82:8090") },
	} {
		w := r.do("POST", "/devices/add", func(req *http.Request) { withCookie(c)(req); mod(req) })
		if w.Code != http.StatusForbidden {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	if r.hub.last != nil {
		t.Fatal("a cross-port request reached the hub")
	}
	for _, site := range []string{"same-origin", "none"} {
		w := r.do("GET", "/", func(req *http.Request) { withCookie(c)(req); req.Header.Set("Sec-Fetch-Site", site) })
		if w.Code != 200 {
			t.Errorf("Sec-Fetch-Site %s: %d", site, w.Code)
		}
	}
}

func TestSessionIsBoundToClientAddress(t *testing.T) {
	r := newRig(t)
	c := r.login()
	w := r.do("GET", "/", func(req *http.Request) { withCookie(c)(req); req.RemoteAddr = "192.168.4.99:4000" })
	if w.Code != http.StatusSeeOther {
		t.Fatalf("cookie from another address: %d", w.Code)
	}
}

func TestClientAddressHeadersAreDropped(t *testing.T) {
	r := newRig(t)
	c := r.login()
	r.do("GET", "/", func(req *http.Request) {
		withCookie(c)(req)
		req.Header.Set("X-Real-IP", "127.0.0.1")
		req.Header.Set("X-Forwarded-For", "127.0.0.1")
		req.Header.Set("Forwarded", "for=127.0.0.1")
	})
	for _, h := range []string{"X-Real-IP", "X-Forwarded-For", "Forwarded"} {
		if v := r.hub.last.Header.Get(h); v != "" {
			t.Errorf("hub saw %s: %q", h, v)
		}
	}
}

// The hub sees Host 127.0.0.1, so the gate must say the browser is elsewhere,
// whatever the client sent, or the hub's local-only Reset opens to the LAN.
func TestHubToldRequestCameThroughGate(t *testing.T) {
	r := newRig(t)
	c := r.login()
	r.do("GET", "/", func(req *http.Request) { withCookie(c)(req); req.Header.Set(viaGateHeader, "0") })
	if v := r.hub.last.Header.Values(viaGateHeader); len(v) != 1 || v[0] != "1" {
		t.Fatalf("hub saw %s = %q, want exactly 1", viaGateHeader, v)
	}
}

func TestOneAddressCannotEvictAnothersChallenge(t *testing.T) {
	r := newRig(t)
	u := r.challenge() // the owner, from 192.168.4.20
	for i := 0; i < 2*maxChallenges; i++ {
		r.do("GET", "/_gate/challenge", func(req *http.Request) { req.RemoteAddr = "192.168.4.66:1" })
	}
	if w := r.post(u, r.event(r.owner, u, "POST", r.clock)); w.Code != http.StatusNoContent {
		t.Fatalf("owner's challenge after a flood from another address: %d %s", w.Code, w.Body)
	}
}
