package main

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The shipped fips.yaml's shape: rendezvous commented out, peers: [], with a
// key before and after peers so a rewrite that eats neighbours shows up.
const yamlNoNostr = `# top comment
node:
  identity:
    persistent: true
  # rendezvous:
  #   nostr:
  #     enabled: false
tun:
  enabled: true
peers: []
# trailing comment
dns:
  enabled: true
`

// The live laptop's shape: rendezvous on, a peers list, then nothing.
const yamlNostr = `node:
  identity:
    persistent: true
  rendezvous:
    nostr:
      enabled: true   # adverts only
      advertise: false
transports:
  udp:
    bind_addr: "0.0.0.0:2121"
peers:
  - npub: "npub1emh5ltshpq4fc304pm8gl7pxtfmpqqgz2xcm8kqm4mxwlde7zupqgrma73"
    alias: "droplet"
    addresses:
      - transport: udp
        addr: "162.243.8.222:2121"
    connect_policy: auto_connect

`

func TestYAMLScalar(t *testing.T) {
	if v := yamlScalar([]byte(yamlNoNostr), "node", "rendezvous", "nostr", "enabled"); v != "" {
		t.Fatalf("commented-out rendezvous read as %q", v)
	}
	if v := yamlScalar([]byte(yamlNostr), "node", "rendezvous", "nostr", "enabled"); v != "true" {
		t.Fatalf("rendezvous enabled read as %q", v)
	}
	if v := yamlScalar([]byte(yamlNostr), "tun", "enabled"); v != "" {
		t.Fatalf("missing key read as %q", v)
	}
	// A same-named key under another parent must not match.
	if v := yamlScalar([]byte("other:\n  rendezvous:\n    nostr:\n      enabled: true\n"), "node", "rendezvous", "nostr", "enabled"); v != "" {
		t.Fatalf("wrong parent read as %q", v)
	}
}

func TestReplacePeers(t *testing.T) {
	block := "peers:\n  - npub: \"x\"\n"
	got := string(replacePeers([]byte(yamlNoNostr), block))
	if strings.Contains(got, "peers: []") || !strings.Contains(got, "tun:\n  enabled: true\npeers:\n  - npub: \"x\"\n# trailing comment\ndns:\n  enabled: true\n") {
		t.Fatalf("inline peers not swapped cleanly:\n%s", got)
	}
	got = string(replacePeers([]byte(yamlNostr), block))
	if strings.Contains(got, "droplet") || !strings.HasPrefix(got, yamlNostr[:strings.Index(yamlNostr, "peers:")]) || !strings.HasSuffix(got, "peers:\n  - npub: \"x\"\n\n") {
		t.Fatalf("peers list not swapped cleanly:\n%q", got)
	}
	got = string(replacePeers([]byte("tun:\n  enabled: true\n"), block))
	if got != "tun:\n  enabled: true\n"+block {
		t.Fatalf("no peers key, not appended: %q", got)
	}
	// "peersx:" is another key.
	if got := string(replacePeers([]byte("peersx: 1\n"), block)); !strings.HasPrefix(got, "peersx: 1\n") {
		t.Fatalf("peersx eaten: %q", got)
	}
}

func TestStarterPeers(t *testing.T) {
	off := starterPeers(false, "S")
	if strings.Contains(off, "via_nostr") || strings.Count(off, "- npub:") != 3 || strings.Contains(off, "test-uk01") {
		t.Fatalf("rendezvous off: want the 3 nodes with addresses, no via_nostr:\n%s", off)
	}
	on := starterPeers(true, "S")
	if strings.Count(on, "- npub:") != 7 || strings.Count(on, "via_nostr: true") != 7 || strings.Count(on, "addr:") != 3 {
		t.Fatalf("rendezvous on: want all 7 via_nostr:\n%s", on)
	}
	for _, n := range publicNodes {
		if _, _, err := meshAddr(n.Npub); err != nil {
			t.Fatalf("%s: %v", n.Alias, err)
		}
	}
}

// resetDir is a config folder with a key, a one-device allow list and yaml.
func resetDir(t *testing.T, yaml string) (string, map[string]string) {
	t.Helper()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "fips"), 0o755)
	files := map[string]string{
		"fips/fips.key":  "old-secret-key\n",
		"fips/fips.pub":  testNpub(t, 1) + "\n",
		"allow.list":     allowListHeader + testNpub(t, 2) + " Phone\n",
		"fips/fips.yaml": yaml,
	}
	for name, data := range files {
		mode := os.FileMode(0o644)
		if strings.HasSuffix(name, ".key") {
			mode = 0o600
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), mode); err != nil {
			t.Fatal(err)
		}
	}
	return dir, files
}

func readTarGz(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(tr)
		out[hdr.Name] = string(b)
	}
}

func exists(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

func checkBackup(t *testing.T, dir, rel string, want map[string]string) {
	t.Helper()
	fi, err := os.Stat(filepath.Join(dir, rel))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("backup mode %v, want 0600", fi.Mode().Perm())
	}
	got := readTarGz(t, filepath.Join(dir, rel))
	if len(got) != len(want) {
		t.Fatalf("backup holds %d files, want %d", len(got), len(want))
	}
	for name, data := range want {
		if got[name] != data {
			t.Fatalf("backup %s = %q, want %q", name, got[name], data)
		}
	}
}

func TestResetKeys(t *testing.T) {
	dir, files := resetDir(t, yamlNostr)
	at := time.Date(2026, 12, 12, 18, 30, 0, 0, time.UTC)
	rel, err := doReset(dir, resetKeys, at)
	if err != nil {
		t.Fatal(err)
	}
	if rel != "backups/reset-20261212T183000Z.tar.gz" {
		t.Fatalf("backup at %s", rel)
	}
	checkBackup(t, dir, rel, files)
	if exists(dir, "fips/fips.key") || exists(dir, "fips/fips.pub") || !exists(dir, restartRequest) {
		t.Fatal("want key files gone and a restart request")
	}
	for _, name := range []string{"allow.list", "fips/fips.yaml"} {
		if b, _ := os.ReadFile(filepath.Join(dir, name)); string(b) != files[name] {
			t.Fatalf("roll keys changed %s", name)
		}
	}
	// A second reset in the same second must not write over the first backup.
	if _, err := doReset(dir, resetKeys, at); err == nil || !errors.Is(err, os.ErrExist) {
		t.Fatalf("same-second backup: %v", err)
	}
}

func TestResetKeysPeers(t *testing.T) {
	dir, files := resetDir(t, yamlNostr)
	rel, err := doReset(dir, resetKeysPeers, time.Date(2026, 12, 12, 18, 31, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	checkBackup(t, dir, rel, files)
	l, err := readAllowList(dir)
	if err != nil || len(l.Entries) != 0 || len(l.AddrOnly) != 0 {
		t.Fatalf("allow list not emptied: %+v %v", l, err)
	}
	y, _ := os.ReadFile(filepath.Join(dir, "fips/fips.yaml"))
	ys := string(y)
	if strings.Contains(ys, "droplet") || strings.Count(ys, "via_nostr: true") != 7 ||
		!strings.Contains(ys, "      enabled: true   # adverts only\n") || !strings.Contains(ys, "cfg/backups/reset-20261212T183100Z.tar.gz") {
		t.Fatalf("fips.yaml not reset to the starter set:\n%s", ys)
	}
	if exists(dir, "fips/fips.key") || !exists(dir, restartRequest) {
		t.Fatal("key not rolled")
	}
}

func TestResetPeersOverrideAndRefusal(t *testing.T) {
	// The owner's own starter list wins.
	dir, _ := resetDir(t, yamlNoNostr)
	own := "peers:\n  - npub: \"npub1emh5ltshpq4fc304pm8gl7pxtfmpqqgz2xcm8kqm4mxwlde7zupqgrma73\"\n    alias: \"droplet\"\n"
	os.WriteFile(filepath.Join(dir, peersStarterRel), []byte(own), 0o644)
	if _, err := doReset(dir, resetKeysPeers, time.Now()); err != nil {
		t.Fatal(err)
	}
	if y, _ := os.ReadFile(filepath.Join(dir, "fips/fips.yaml")); !strings.Contains(string(y), own) || strings.Contains(string(y), "test-us01") {
		t.Fatalf("override not used:\n%s", y)
	}

	// An override FIPS would refuse (via_nostr, rendezvous off) changes nothing.
	dir, files := resetDir(t, yamlNoNostr)
	os.WriteFile(filepath.Join(dir, peersStarterRel), []byte(own+"    via_nostr: true\n"), 0o644)
	if _, err := doReset(dir, resetKeysPeers, time.Now()); err == nil || !strings.Contains(err.Error(), "refuse") {
		t.Fatalf("want a refusal, got %v", err)
	}
	for name, data := range files {
		if b, _ := os.ReadFile(filepath.Join(dir, name)); string(b) != data {
			t.Fatalf("refused reset changed %s", name)
		}
	}
	if exists(dir, restartRequest) {
		t.Fatal("refused reset asked for a restart")
	}

	// A starter file with a second top-level key would duplicate it in
	// fips.yaml (Tron L3): refused, nothing changed.
	dir, files = resetDir(t, yamlNoNostr)
	os.WriteFile(filepath.Join(dir, peersStarterRel), []byte("# mine\n---\nnode:\n  persistent: true\n"+own), 0o644)
	if _, err := doReset(dir, resetKeysPeers, time.Now()); err == nil || !strings.Contains(err.Error(), "one top-level key") {
		t.Fatalf("want a refusal for an extra key, got %v", err)
	}
	for name, data := range files {
		if b, _ := os.ReadFile(filepath.Join(dir, name)); string(b) != data {
			t.Fatalf("refused reset changed %s", name)
		}
	}

	// Rendezvous off, built-in set: only nodes with addresses, so FIPS starts.
	dir, _ = resetDir(t, yamlNoNostr)
	if _, err := doReset(dir, resetKeysPeers, time.Now()); err != nil {
		t.Fatal(err)
	}
	if y, _ := os.ReadFile(filepath.Join(dir, "fips/fips.yaml")); strings.Contains(string(y), "via_nostr") || strings.Count(string(y), "- npub:") != 3 {
		t.Fatalf("rendezvous-off starter:\n%s", y)
	}
}

func TestResetHTTP(t *testing.T) {
	cfg := deadConfig(t)
	dir, files := resetDir(t, yamlNoNostr)
	cfg.cfgDir = dir
	h := newMux(cfg)
	oldNpub := strings.TrimSpace(files["fips/fips.pub"])

	if body := get(t, h, "/").Body.String(); !strings.Contains(body, `action="/reset"`) || !strings.Contains(body, "Type RESET") {
		t.Fatal("dashboard has no reset form")
	}
	// Wrong word, no word, bad mode, wrong token: nothing changes.
	for _, v := range []url.Values{
		{"csrf": {cfg.csrfToken}, "mode": {"keys"}, "confirm": {"reset"}},
		{"csrf": {cfg.csrfToken}, "mode": {"keys"}},
		{"csrf": {cfg.csrfToken}, "mode": {"all"}, "confirm": {"RESET"}},
		{"csrf": {"nope"}, "mode": {"keys"}, "confirm": {"RESET"}},
	} {
		if rec := post(t, h, "/reset", v); rec.Code < 400 {
			t.Fatalf("%v: status %d", v, rec.Code)
		}
	}
	if !exists(dir, "fips/fips.key") || exists(dir, resetBackupDir) {
		t.Fatal("a refused reset touched files")
	}

	rec := post(t, h, "/reset", url.Values{"csrf": {cfg.csrfToken}, "mode": {"keys+peers"}, "confirm": {"RESET"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body.String())
	}
	body := get(t, h, "/").Body.String()
	if !strings.Contains(body, "Restarting the FIPS node") || !strings.Contains(body, `http-equiv="refresh"`) || !strings.Contains(body, "cfg/backups/reset-") {
		t.Fatalf("no pending banner:\n%s", body)
	}
	// While waiting, a second reset is refused.
	if rec := post(t, h, "/reset", url.Values{"csrf": {cfg.csrfToken}, "mode": {"keys"}, "confirm": {"RESET"}}); rec.Code != http.StatusConflict {
		t.Fatalf("second reset while pending: %d", rec.Code)
	}

	// The daemon comes back with a new key.
	newNpub := testNpub(t, 3)
	writeNode(t, cfg, newNpub+"\n")
	_, addr, _ := meshAddr(newNpub)
	body = get(t, h, "/").Body.String()
	if !strings.Contains(body, "New key in.") || !strings.Contains(body, newNpub) || !strings.Contains(body, addr.String()) ||
		!strings.Contains(body, "DNS override") || !strings.Contains(body, "allow list is empty") || strings.Contains(body, `http-equiv="refresh"`) {
		t.Fatalf("no done banner:\n%s", body)
	}
	if strings.Contains(body, oldNpub) {
		t.Fatal("old npub still shown")
	}
}

func TestResetStuck(t *testing.T) {
	tr := &resetTracker{}
	at := time.Now()
	tr.record(resetKeys, "npub1old", "backups/x", at)
	if v := tr.view("", at.Add(10*time.Second)); !v.Pending || v.Stuck {
		t.Fatalf("%+v", v)
	}
	if v := tr.view("npub1old", at.Add(2*time.Minute)); !v.Stuck {
		t.Fatalf("old key after 2 min not stuck: %+v", v)
	}
	if v := tr.view("npub1new", at.Add(2*time.Minute)); !v.Done {
		t.Fatalf("%+v", v)
	}
}

func TestResetOnlyFromThisComputer(t *testing.T) {
	cfg := deadConfig(t)
	dir, _ := resetDir(t, yamlNoNostr)
	cfg.cfgDir = dir
	a, err := newAuth("0.0.0.0", "a-long-enough-password-123")
	if err != nil {
		t.Fatal(err)
	}
	cfg.auth = a
	tmpl := template.Must(template.New("page").Parse(pageHTML))
	v := url.Values{"csrf": {cfg.csrfToken}, "mode": {"keys"}, "confirm": {"RESET"}}
	r := httptest.NewRequest(http.MethodPost, "/reset", strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Host = "192.168.1.5:8080"
	rec := httptest.NewRecorder()
	cfg.serveReset(tmpl)(rec, r)
	if rec.Code != http.StatusForbidden || !exists(dir, "fips/fips.key") || exists(dir, resetBackupDir) {
		t.Fatalf("reset from the home network: %d", rec.Code)
	}
	// And the page there has no reset form.
	p := cfg.buildPage(r.Context())
	cfg.viewer(&p, r)
	var b strings.Builder
	tmpl.Execute(&b, p)
	if strings.Contains(b.String(), `action="/reset"`) {
		t.Fatal("reset form shown to the home network")
	}

	// Tron M1: the Host header is the client's choice. With the hub bound
	// beyond loopback, a signed-in LAN client sending Host: localhost (and a
	// matching Origin) is still refused, and the form is not offered.
	r = httptest.NewRequest(http.MethodPost, "/reset", strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Host = "localhost:8080"
	r.Header.Set("Origin", "http://localhost:8080")
	r.RemoteAddr = "192.168.1.77:51000"
	rec = httptest.NewRecorder()
	cfg.serveReset(tmpl)(rec, r)
	if rec.Code != http.StatusForbidden || !exists(dir, "fips/fips.key") || exists(dir, resetBackupDir) {
		t.Fatalf("reset with a spoofed Host on a network bind: %d", rec.Code)
	}
	p = cfg.buildPage(r.Context())
	cfg.viewer(&p, r)
	b.Reset()
	tmpl.Execute(&b, p)
	if strings.Contains(b.String(), `action="/reset"`) || !strings.Contains(b.String(), "Reset is off while the hub is open") {
		t.Fatal("reset form offered on a network bind")
	}
}

// Through the Nostr gate the hub sees Host 127.0.0.1:8080, but the browser is
// on the home network: no form, and a post is refused with nothing touched.
func TestResetRefusedThroughGate(t *testing.T) {
	cfg := deadConfig(t)
	dir, _ := resetDir(t, yamlNoNostr)
	cfg.cfgDir = dir
	h := newMux(cfg)
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Host = "127.0.0.1:8080"
	r.Header.Set("X-Fips-Dns-Gate", "1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if strings.Contains(rec.Body.String(), `action="/reset"`) {
		t.Fatal("reset form shown through the gate")
	}
	v := url.Values{"csrf": {cfg.csrfToken}, "mode": {"keys"}, "confirm": {"RESET"}}
	r = httptest.NewRequest(http.MethodPost, "/reset", strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Host = "127.0.0.1:8080"
	r.Header.Set("X-Fips-Dns-Gate", "1")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusForbidden || !exists(dir, "fips/fips.key") || exists(dir, resetBackupDir) {
		t.Fatalf("reset through the gate: %d", rec.Code)
	}
}
