// Command hub is the fips-dns dashboard and helper: it shows whether this
// server's DNS answers, who this server is on the FIPS mesh (npub, mesh
// address, QR code) and which devices may use it, and it adds and removes
// those devices. The allow list (/cfg/allow.list) is the only thing it
// changes day to day, and the firewall file the netns container loads follows
// from it (allow.go). The one exception is Reset (reset.go), behind a typed
// confirmation: it rolls the node key and can start the peers over, after
// backing up every file it touches. Everything else has an owner with its own UI: blocklists in
// Pi-hole, the rest in .env.
//
// The same static binary is also the home-network DNS forwarder (dns-lan),
// the terminal setup the installer runs (setup), the allow-list CLI (allow),
// and its own healthcheck (health), because the image is scratch.
//
// The hub holds no credentials and never touches the Docker socket. Status
// comes from asking Pi-hole the way a device would.
//
// Standard library only, on purpose: it should be readable end to end by
// whoever is trusting it.
package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	probeTimeout = 4 * time.Second
	// Pi-hole on the internal bridge (eth0 in the netns container).
	piholeDNSDefault = "10.232.53.10:53"
	onlineGuideURL   = "https://github.com/btcforplebs/fips-dns/blob/main/docs/src/README.md"
)

type config struct {
	listen     string
	cfgDir     string        // HUB_CFG_DIR: allow.list and fips/ live here
	piholeDNS  string        // host:port Pi-hole answers DNS on
	docsAddr   string        // host:port of the docs container on the compose network
	docsURL    string        // the docs as the browser on this computer opens them
	piholeURL  string        // Pi-hole admin as the browser on this computer opens it
	hostAddr   string        // FIPS_DNS_HOST_ADDR: this computer's LAN address, display only
	udpPort    string        // FIPS_UDP_PORT: where devices link to this server
	checkName  string        // a name nobody else looks up, for checking a device
	csrfToken  string        // per process; every form that changes something must echo it
	auth       *auth         // login for home-network access (auth.go)
	resets     *resetTracker // the last reset this process made (reset.go)
	probeNames func() (piholeName, lookupName string)
}

func loadConfig() config {
	docsPort := env("DOCS_PORT", "8081")
	return config{
		listen:    env("HUB_LISTEN", ":8080"),
		cfgDir:    env("HUB_CFG_DIR", "/cfg"),
		piholeDNS: env("PIHOLE_DNS", piholeDNSDefault),
		docsAddr:  env("DOCS_ADDR", "fips-dns-docs:80"),
		docsURL:   "http://localhost:" + docsPort,
		piholeURL: "http://localhost:" + env("PIHOLE_ADMIN_PORT", "8053") + "/admin",
		hostAddr:  env("FIPS_DNS_HOST_ADDR", ""),
		udpPort:   env("FIPS_UDP_PORT", "21210"),
		checkName: newCheckName(),
		csrfToken: newCSRFToken(),
		resets:    &resetTracker{},
	}
}

func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func main() {
	if len(os.Args) > 1 {
		cfgDir := env("HUB_CFG_DIR", "/cfg")
		switch os.Args[1] {
		case "dns-lan":
			runDNSLAN()
			return
		case "dns-lan-health":
			os.Exit(dnsLANHealth())
		case "setup":
			os.Exit(runSetup(os.Args[2:], loadConfig(), os.Stdin, os.Stdout))
		case "allow":
			os.Exit(runAllow(os.Args[2:], cfgDir, os.Stdout, os.Stderr))
		case "node":
			os.Exit(runNode(cfgDir, os.Stdout, os.Stderr))
		case "health":
			os.Exit(runHealth(env("HUB_LISTEN", ":8080")))
		default:
			fmt.Fprintf(os.Stderr, "hub: unknown command %q (dns-lan, dns-lan-health, setup, allow, node, health)\n", os.Args[1])
			os.Exit(2)
		}
	}

	cfg := loadConfig()
	a, err := newAuth(env("HUB_BIND", "127.0.0.1"), os.Getenv("HUB_PASSWORD"))
	if err != nil {
		log.Fatalf("hub: %v", err)
	}
	cfg.auth = a
	if a.enabled() {
		log.Printf("hub: home-network access on (published on %s), pages need the hub password", env("HUB_BIND", "127.0.0.1"))
	}
	log.Printf("hub: listening on %s", cfg.listen)
	server := &http.Server{
		Addr:              cfg.listen,
		Handler:           newMux(cfg),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Fatal(server.ListenAndServe())
}

// runNode is `hub node`: this server's npub and mesh address, tab-separated.
func runNode(cfgDir string, out, errOut io.Writer) int {
	n, err := readNode(cfgDir)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	fmt.Fprintf(out, "%s\t%s\n", n.Npub, n.Addr)
	return 0
}

// runHealth is `hub health`, the compose healthcheck: 0 when the dashboard
// answers.
func runHealth(listen string) int {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return 1
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

// node is this server on the FIPS mesh.
type node struct {
	Npub string
	Addr netip.Addr
}

var errNoNode = errors.New("this server's FIPS key isn't there yet (fips/fips.pub): the FIPS daemon creates it on its first start")

// readNode reads fips/fips.pub, which holds the npub (or, from some builds,
// the key as 64 hex characters).
func readNode(cfgDir string) (node, error) {
	data, err := os.ReadFile(cfgDir + "/fips/fips.pub")
	if errors.Is(err, os.ErrNotExist) {
		return node{}, errNoNode
	}
	if err != nil {
		return node{}, fmt.Errorf("can't read this server's FIPS key: %w", err)
	}
	s := strings.TrimSpace(string(data))
	if len(s) == 64 {
		if raw, err := hex.DecodeString(s); err == nil {
			var k [32]byte
			copy(k[:], raw)
			return node{Npub: encodeNpub(k), Addr: meshAddrOfKey(k)}, nil
		}
	}
	npub, addr, err := meshAddr(s)
	if err != nil {
		return node{}, fmt.Errorf("fips/fips.pub doesn't hold a key the hub can read: %v", err)
	}
	return node{Npub: npub, Addr: addr}, nil
}

// --- the dashboard ---------------------------------------------------------

type tile struct {
	Name   string
	State  string // "up", "down", "warn"
	Detail string
}

type alert struct {
	Level  string // "down" or "warn"
	Title  string
	Detail string
}

type deviceView struct {
	Npub  string
	Short string
	Name  string
	Addr  string
}

type page struct {
	Tiles     []tile
	Alerts    []alert
	Npub      string
	MeshAddr  string
	NodeError string
	LinkAddr  string // where devices link: address:port (UDP)
	LinkKnown bool   // the address is known, not a placeholder
	Devices   []deviceView
	Bad       []badLine
	PiholeUp  bool
	LookupsUp bool
	PiholeURL string
	DocsURL   string
	CheckName string

	// Request-scoped, never part of /api/status.
	CSRF            string      `json:"-"`
	Remote          bool        `json:"-"` // the reader is on another computer
	CanReset        bool        `json:"-"` // the reset form is offered (see resetAllowed)
	ResetOffNetwork bool        `json:"-"` // local reader, but the hub is bound beyond loopback
	Login           bool        `json:"-"`
	Error           string      `json:"-"`
	Notice          string      `json:"-"`
	ConfirmAdd      *deviceView `json:"-"`
	ConfirmRemove   *deviceView `json:"-"`
	AddNpub         string      `json:"-"`
	AddName         string      `json:"-"`
	Reset           *resetView  `json:"-"` // the last reset, while this hub runs
	Refresh         bool        `json:"-"` // reload by itself: waiting on a reset
	GeneratedAt     string      `json:"-"`
}

func newMux(cfg config) http.Handler {
	tmpl := template.Must(template.New("page").Parse(pageHTML))

	mux := http.NewServeMux()
	dashboard := func(w http.ResponseWriter, r *http.Request) {
		p := cfg.buildPage(r.Context())
		cfg.viewer(&p, r)
		switch r.URL.Query().Get("done") {
		case "added":
			p.Notice = "Device allowed. It can use this server for DNS within a few seconds."
		case "removed":
			p.Notice = "Device removed. It can no longer use this server for DNS."
		}
		render(w, tmpl, p, http.StatusOK)
	}
	mux.HandleFunc("GET /dashboard", dashboard)
	mux.HandleFunc("GET /{$}", dashboard)
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(cfg.buildPage(r.Context())); err != nil {
			log.Printf("hub: encoding status: %v", err)
		}
	})
	mux.HandleFunc("/devices/add", cfg.serveAdd(tmpl))
	mux.HandleFunc("/devices/remove", cfg.serveRemove(tmpl))
	mux.HandleFunc("/reset", cfg.serveReset(tmpl))
	mux.HandleFunc("GET /assets/qrcode.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		fmt.Fprint(w, qrcodeGenSource)
	})
	mux.Handle("/docs/", docsProxy(cfg.docsAddr))

	guarded := cfg.hostGuard(cfg.auth.wrap(mux))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The healthcheck says only "ok", so it needs no login.
		if r.URL.Path == "/healthz" {
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprintln(w, "ok")
			return
		}
		guarded.ServeHTTP(w, r)
	})
}

// hostGuard turns away any request under a name this server does not answer
// to. Without a login only a loopback name is legitimate (the hub is
// published on loopback only), so a DNS-rebinding page, which arrives under
// its own name, can neither read the page (which carries the form token) nor
// post to it. With a login, the session cookie is the guard (auth.go).
func (c config) hostGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !c.hostAllowed(r.Host) {
			http.Error(w, "this page is only served at localhost", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (c config) hostAllowed(host string) bool {
	return loopbackHost(host) || c.auth.enabled()
}

// viewer fills in what depends on who is looking.
func (c config) viewer(p *page, r *http.Request) {
	p.CSRF = c.csrfToken
	p.Remote = !loopbackHost(r.Host) || viaGate(r)
	p.CanReset = c.resetAllowed(r)
	p.ResetOffNetwork = !p.Remote && !p.CanReset
	p.Login = c.auth.enabled()
	p.Reset = c.resets.view(p.Npub, time.Now())
	p.Refresh = p.Reset != nil && p.Reset.Pending && !p.Reset.Stuck
	// The docs container is published on this computer's loopback; from
	// elsewhere, read it through the hub (docsProxy).
	if p.Remote && p.DocsURL != onlineGuideURL {
		p.DocsURL = "/docs/"
	}
}

func (c config) buildPage(ctx context.Context) page {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout+time.Second)
	defer cancel()

	piholeName, lookupName := "pi.hole.", randomLookupName()
	if c.probeNames != nil {
		piholeName, lookupName = c.probeNames()
	}
	var (
		wg                          sync.WaitGroup
		piholeUp, lookupsUp, docsUp bool
	)
	wg.Add(3)
	go func() { defer wg.Done(); piholeUp = probeDNSName(ctx, c.piholeDNS, piholeName) }()
	go func() { defer wg.Done(); lookupsUp = probeDNSName(ctx, c.piholeDNS, lookupName) }()
	go func() { defer wg.Done(); docsUp = probeHTTP(ctx, "http://"+c.docsAddr+"/") }()
	wg.Wait()

	p := page{
		PiholeUp:    piholeUp,
		LookupsUp:   lookupsUp,
		PiholeURL:   c.piholeURL,
		DocsURL:     onlineGuideURL,
		CheckName:   c.checkName,
		GeneratedAt: time.Now().Format("15:04:05"),
	}
	if docsUp {
		p.DocsURL = c.docsURL
	}

	p.Tiles = append(p.Tiles,
		boolTile("Pi-hole", piholeUp, "answering", "not answering"),
		boolTile("Internet lookups", lookupsUp, "resolving through Unbound", "failing"),
	)

	n, nodeErr := readNode(c.cfgDir)
	if nodeErr != nil {
		p.NodeError = nodeErr.Error()
		p.Tiles = append(p.Tiles, tile{Name: "FIPS node", State: "down", Detail: "no key yet"})
	} else {
		p.Npub, p.MeshAddr = n.Npub, n.Addr.String()
		p.Tiles = append(p.Tiles, tile{Name: "FIPS node", State: "up", Detail: "key ready"})
	}
	p.LinkAddr = net.JoinHostPort("this computer's address", c.udpPort)
	if c.hostAddr != "" {
		p.LinkAddr, p.LinkKnown = net.JoinHostPort(c.hostAddr, c.udpPort), true
	}

	l, listErr := readAllowList(c.cfgDir)
	for _, e := range l.Entries {
		p.Devices = append(p.Devices, deviceView{Npub: e.Npub, Short: shortNpub(e.Npub), Name: e.Name, Addr: e.Addr.String()})
	}
	p.Bad = l.Bad
	devTile := tile{Name: "Devices allowed", State: "up", Detail: plural(len(p.Devices), "device")}
	if len(p.Devices) == 0 {
		devTile = tile{Name: "Devices allowed", State: "warn", Detail: "none yet"}
	}
	p.Tiles = append(p.Tiles, devTile)

	p.Alerts = buildAlerts(p, listErr, listErr == nil && !nftInSync(c.cfgDir, l))
	return p
}

// buildAlerts: what the reader has to act on, said in plain words at the top.
func buildAlerts(p page, listErr error, nftStale bool) []alert {
	var out []alert
	if !p.PiholeUp {
		out = append(out, alert{Level: "down", Title: "Pi-hole isn't answering.",
			Detail: "Devices can't look anything up through this server. Run scripts/healthcheck.sh on this computer to see why."})
	} else if !p.LookupsUp {
		out = append(out, alert{Level: "down", Title: "Pi-hole answers, but internet names don't resolve.",
			Detail: "Unbound may be down or this computer may be offline. Run scripts/healthcheck.sh to see why."})
	}
	if listErr != nil {
		out = append(out, alert{Level: "down", Title: "Can't read the allow list.", Detail: listErr.Error()})
	}
	if nftStale {
		out = append(out, alert{Level: "warn", Title: "The firewall doesn't match the allow list yet.",
			Detail: "It catches up within a few seconds. If this stays, see: docker compose logs netns"})
	}
	if len(p.Bad) > 0 {
		out = append(out, alert{Level: "warn", Title: "Some lines in allow.list were skipped.",
			Detail: "Those devices can't use DNS until the line is fixed. See the list below."})
	}
	return out
}

func boolTile(name string, ok bool, up, down string) tile {
	if ok {
		return tile{Name: name, State: "up", Detail: up}
	}
	return tile{Name: name, State: "down", Detail: down}
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// --- adding and removing devices --------------------------------------------

// checkForm is the guard on every route that changes something: POST only,
// a name this server answers to, this page's own origin, and this process's
// CSRF token, which a page on another site cannot read.
func (c config) checkForm(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	if !c.hostAllowed(r.Host) || !sameOrigin(r) {
		http.Error(w, "cross-origin request rejected", http.StatusForbidden)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return false
	}
	if subtle.ConstantTimeCompare([]byte(r.PostForm.Get("csrf")), []byte(c.csrfToken)) != 1 {
		http.Error(w, "this form has expired; reload the page and try again", http.StatusForbidden)
		return false
	}
	return true
}

// serveAdd: the first post shows what will be allowed and asks to confirm;
// the second (confirm=yes) writes it.
func (c config) serveAdd(tmpl *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !c.checkForm(w, r) {
			return
		}
		rawNpub := strings.TrimSpace(r.PostForm.Get("npub"))
		name := cleanName(r.PostForm.Get("name"))
		fail := func(status int, msg string) {
			p := c.buildPage(r.Context())
			c.viewer(&p, r)
			p.Error, p.AddNpub, p.AddName = msg, rawNpub, name
			render(w, tmpl, p, status)
		}
		npub, addr, err := meshAddr(rawNpub)
		if err != nil {
			fail(http.StatusBadRequest, "Not added. "+upperFirst(err.Error())+".")
			return
		}
		if r.PostForm.Get("confirm") != "yes" {
			p := c.buildPage(r.Context())
			c.viewer(&p, r)
			p.ConfirmAdd = &deviceView{Npub: npub, Short: shortNpub(npub), Name: name, Addr: addr.String()}
			render(w, tmpl, p, http.StatusOK)
			return
		}
		e, err := addDevice(c.cfgDir, npub, name)
		switch {
		case errors.Is(err, errAlreadyAllowed):
			label := e.Name
			if label == "" {
				label = shortNpub(e.Npub)
			}
			fail(http.StatusConflict, "Nothing changed: that device is already allowed, as "+label+".")
			return
		case err != nil:
			log.Printf("hub: adding %s: %v", npub, err)
			fail(http.StatusInternalServerError, "Couldn't save the allow list: "+err.Error())
			return
		}
		log.Printf("hub: allowed %s (%s) at %s", e.Npub, e.Name, e.Addr)
		http.Redirect(w, r, "/?done=added#devices", http.StatusSeeOther)
	}
}

func (c config) serveRemove(tmpl *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !c.checkForm(w, r) {
			return
		}
		fail := func(status int, msg string) {
			p := c.buildPage(r.Context())
			c.viewer(&p, r)
			p.Error = msg
			render(w, tmpl, p, status)
		}
		npub, _, err := meshAddr(r.PostForm.Get("npub"))
		if err != nil {
			fail(http.StatusBadRequest, "Nothing removed. "+upperFirst(err.Error())+".")
			return
		}
		if r.PostForm.Get("confirm") != "yes" {
			l, err := readAllowList(c.cfgDir)
			e, ok := l.find(npub)
			if err != nil || !ok {
				fail(http.StatusNotFound, "Nothing removed: that device isn't on the allow list.")
				return
			}
			p := c.buildPage(r.Context())
			c.viewer(&p, r)
			p.ConfirmRemove = &deviceView{Npub: e.Npub, Short: shortNpub(e.Npub), Name: e.Name, Addr: e.Addr.String()}
			render(w, tmpl, p, http.StatusOK)
			return
		}
		e, err := removeDevice(c.cfgDir, npub)
		switch {
		case errors.Is(err, errNotAllowed):
			fail(http.StatusNotFound, "Nothing removed: that device isn't on the allow list.")
			return
		case err != nil:
			log.Printf("hub: removing %s: %v", npub, err)
			fail(http.StatusInternalServerError, "Couldn't save the allow list: "+err.Error())
			return
		}
		log.Printf("hub: removed %s (%s) at %s", e.Npub, e.Name, e.Addr)
		http.Redirect(w, r, "/?done=removed#devices", http.StatusSeeOther)
	}
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func render(w http.ResponseWriter, tmpl *template.Template, p page, status int) {
	noFraming(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := tmpl.Execute(w, p); err != nil {
		log.Printf("hub: rendering page: %v", err)
	}
}

// --- small helpers ------------------------------------------------------------

func newCSRFToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		// No randomness means no way to tell our form from someone else's.
		log.Fatalf("hub: generating CSRF token: %v", err)
	}
	return hex.EncodeToString(b[:])
}

// newCheckName is a name nobody else will ever look up, so finding it in
// Pi-hole's query log proves a device asked this server. Fixed for the life
// of the process so the page shows the same one across reloads.
func newCheckName() string {
	var b [3]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "fips-dns-check.test"
	}
	return "fips-dns-check-" + hex.EncodeToString(b[:]) + ".test"
}

// randomLookupName is a fresh name under a real domain on every probe, so no
// cache along the way can answer it: an answer (even "no such name") proves
// Pi-hole asked Unbound and Unbound reached the internet.
func randomLookupName() string {
	var b [8]byte
	rand.Read(b[:])
	return "fips-dns-" + hex.EncodeToString(b[:]) + ".example.com."
}

// loopbackHost: a browser that reached the loopback-published hub
// legitimately addressed it by a loopback name.
func loopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// sameOrigin trusts a missing Origin (curl, scripts on this computer) but
// rejects one that names any other origin, including the opaque "null" a
// sandboxed frame sends.
func sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	return strings.EqualFold(origin, "http://"+r.Host)
}

// noFraming stops another site from framing a page and steering a click onto
// one of its buttons.
func noFraming(w http.ResponseWriter) {
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
}

func probeHTTP(ctx context.Context, url string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	client := &http.Client{
		Timeout:       probeTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode < 500
}

// probeDNSName asks addr for name. Any real answer counts, "no such name"
// included: a wedged resolver times out or says SERVFAIL instead.
func probeDNSName(ctx context.Context, addr, name string) bool {
	resolver := &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			d := net.Dialer{Timeout: probeTimeout}
			return d.DialContext(ctx, "udp", addr)
		},
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	addrs, err := resolver.LookupHost(ctx, name)
	if err != nil {
		var dnsErr *net.DNSError
		return errors.As(err, &dnsErr) && dnsErr.IsNotFound
	}
	return len(addrs) > 0
}

// probeDNS is the forwarder's health check: example.com through addr.
func probeDNS(ctx context.Context, addr string) bool {
	return probeDNSName(ctx, addr, "example.com.")
}
