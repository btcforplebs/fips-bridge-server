package main

// Reset: give this server a new FIPS identity, and optionally start its
// friends and uplinks over.
//
// Two choices, both behind the dashboard's typed RESET confirmation:
//
//   - roll keys: a new node key (new npub, new mesh address), then a restart
//     of the FIPS daemon so it runs under it.
//   - roll keys + reset peers: the same, plus an empty allow list (nobody may
//     use DNS until added again) and fips.yaml's peers: put back to the
//     starter public set.
//
// Nothing is thrown away. Before anything changes, the old fips.key, fips.pub,
// allow.list and fips.yaml go into one archive,
// backups/reset-<UTC time>.tar.gz (mode 0600), which is read back and checked
// before the first file is touched. To return to the old identity: stop the
// stack and unpack that archive over cfg/.
//
// The hub never touches the Docker socket, so it cannot restart the daemon
// itself. It leaves fips/restart.request instead; the fips service's
// healthcheck (docker-compose.yml) sees it within one interval, removes it
// and exits, and the restart policy starts the daemon again. Started with no
// fips.key, the daemon makes a new one (node.identity.persistent) and writes
// the new fips.pub, which is what the dashboard then shows.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	resetBackupDir  = "backups"
	restartRequest  = "fips/restart.request"
	peersStarterRel = "fips/peers.starter.yaml"
	// How long the dashboard waits for the new key before saying the daemon
	// has not restarted. The healthcheck runs every 15 s; a start takes a few.
	resetStuckAfter = 90 * time.Second
)

type resetMode string

const (
	resetKeys      resetMode = "keys"
	resetKeysPeers resetMode = "keys+peers"
)

// The files a reset saves, relative to the config folder, in archive order.
var resetSaved = []string{"fips/fips.key", "fips/fips.pub", "allow.list", "fips/fips.yaml"}

// publicNode is one of join.fips.network's recommended nodes (the FIPS
// project's test nodes), the same seven the FIPS Node app and fips-android
// start from (fips-apple PublicBootstrap.swift, from Origami74/fips-android
// bootstrap.rs). Addr is the last UDP address it was seen at, where known.
type publicNode struct {
	Alias, Npub, Addr string
}

var publicNodes = []publicNode{
	{"test-us01", "npub1qmc3cvfz0yu2hx96nq3gp55zdan2qclealn7xshgr448d3nh6lks7zel98", "217.77.8.91:2121"},
	{"test-us02", "npub10yffd020a4ag8zcy75f9pruq3rnghvvhd5hphl9s62zgp35s560qrksp9u", "23.182.128.74:2121"},
	{"test-us03", "npub136yqae6na688fs75g95ppps3lxe07fvxefj77938zf47uhm6074sxw8ctm", "54.183.70.180:2121"},
	{"test-us04", "npub1gd7ye2qp2lphhzx75fynnjzaxx4dqanddecet0wtt5ss5ek8h9ps62wdkf", ""},
	{"test-de01", "npub1260n42s06vzc7796w0fh3ny7zcpw6tlk4gq3940gmfrzl5c9pv2s3657q8", ""},
	{"test-es01", "npub17lpmzulpc98d8ff727k6e98atxn3phzupzsqqwe54ytduym747ws4tw5zm", ""},
	{"test-uk01", "npub1u0z26dc4qeneu5rvwvmpfhtwh3522ed6rlgxr9jarrfnjrc6ew4qxjysrs", ""},
}

// starterPeers is the peers: block a reset writes. A server whose fips.yaml
// turns Nostr rendezvous on gets all seven, found through their Nostr adverts
// (via_nostr), with the last known address beside it where there is one. One
// without it gets only the nodes with a known address: FIPS refuses to start
// with a via_nostr peer while rendezvous is off.
func starterPeers(nostr bool, stamp string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# The starter public set (join.fips.network's recommended nodes), put back\n"+
		"# by the dashboard's Reset at %s. The list before it is in\n# cfg/%s/reset-%s.tar.gz.\n", stamp, resetBackupDir, stamp)
	b.WriteString("peers:\n")
	for _, n := range publicNodes {
		if !nostr && n.Addr == "" {
			continue
		}
		fmt.Fprintf(&b, "  - npub: %q\n    alias: %q\n", n.Npub, n.Alias)
		if n.Addr != "" {
			fmt.Fprintf(&b, "    addresses:\n      - transport: udp\n        addr: %q\n", n.Addr)
		}
		b.WriteString("    connect_policy: auto_connect\n")
		if nostr {
			b.WriteString("    via_nostr: true\n")
		}
	}
	return b.String()
}

// yamlScalar finds the value at path (top-level key first) in a block-style
// YAML file, by indentation. Enough for fips.yaml's own layout; flow maps
// and anchors are not followed. Missing reads as "".
func yamlScalar(data []byte, path ...string) string {
	type level struct {
		indent int
		key    string
	}
	var stack []level
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimRight(raw, " \t\r")
		trimmed := strings.TrimLeft(line, " ")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "-") {
			continue
		}
		indent := len(line) - len(trimmed)
		key, value, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}
		stack = append(stack, level{indent, strings.TrimSpace(key)})
		if len(stack) != len(path) {
			continue
		}
		match := true
		for i := range path {
			if stack[i].key != path[i] {
				match = false
				break
			}
		}
		if match {
			v := strings.TrimSpace(value)
			if i := strings.Index(v, " #"); i >= 0 {
				v = strings.TrimSpace(v[:i])
			}
			return strings.Trim(v, `"'`)
		}
	}
	return ""
}

// replacePeers swaps fips.yaml's top-level peers: block (the key line and
// every indented or list line under it) for block, keeping the rest of the
// file byte for byte. With no peers: key, block is appended.
func replacePeers(data []byte, block string) []byte {
	lines := strings.Split(string(data), "\n")
	start := -1
	for i, l := range lines {
		if l == "peers:" || strings.HasPrefix(l, "peers:") && (len(l) == 6 || l[6] == ' ' || l[6] == '\t') {
			start = i
			break
		}
	}
	if start < 0 {
		out := strings.TrimRight(string(data), "\n")
		if out != "" {
			out += "\n"
		}
		return []byte(out + block)
	}
	end := start + 1
	for end < len(lines) {
		l := lines[end]
		if l == "" || l[0] == ' ' || l[0] == '\t' || l[0] == '-' {
			end++
			continue
		}
		break
	}
	// Leave trailing blank lines and the comments that open the next key.
	for end > start+1 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	var out []string
	out = append(out, lines[:start]...)
	out = append(out, strings.Split(strings.TrimSuffix(block, "\n"), "\n")...)
	out = append(out, lines[end:]...)
	return []byte(strings.Join(out, "\n"))
}

// peersBlock is what a peers reset writes: cfg/fips/peers.starter.yaml when
// the owner keeps one (it must hold a top-level peers: key), else the
// built-in starter public set.
func peersBlock(cfgDir string, fipsYAML []byte, stamp string) (string, error) {
	nostr := yamlScalar(fipsYAML, "node", "rendezvous", "nostr", "enabled") == "true"
	data, err := os.ReadFile(filepath.Join(cfgDir, peersStarterRel))
	if errors.Is(err, os.ErrNotExist) {
		return starterPeers(nostr, stamp), nil
	}
	if err != nil {
		return "", err
	}
	s := string(data)
	if keys := topLevelKeys(s); len(keys) != 1 || keys[0] != "peers" {
		return "", fmt.Errorf("%s must hold one top-level key, peers: (found %v)", peersStarterRel, keys)
	}
	if !nostr && strings.Contains(s, "via_nostr: true") {
		return "", fmt.Errorf("%s uses via_nostr, but fips.yaml has Nostr rendezvous off: FIPS would refuse to start", peersStarterRel)
	}
	if !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	return s, nil
}

// topLevelKeys lists the keys at column 0 of a YAML file, skipping comments,
// blank lines and document markers. A starter file with anything besides
// peers: would put a duplicate key into fips.yaml, and FIPS would refuse to
// start after the key is already gone.
func topLevelKeys(s string) []string {
	var keys []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '#' || strings.HasPrefix(line, "---") || strings.HasPrefix(line, "...") {
			continue
		}
		k, _, _ := strings.Cut(line, ":")
		keys = append(keys, strings.TrimSpace(k))
	}
	return keys
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// writeResetBackup puts every file in resetSaved that exists into
// backups/reset-<stamp>.tar.gz, flushed, then reads the archive back and
// checks each file in it against the original. It returns the archive's path
// relative to the config folder.
func writeResetBackup(cfgDir, stamp string) (string, error) {
	dir := filepath.Join(cfgDir, resetBackupDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	rel := filepath.Join(resetBackupDir, "reset-"+stamp+".tar.gz")
	path := filepath.Join(cfgDir, rel)
	want := map[string][]byte{}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range resetSaved {
		src := filepath.Join(cfgDir, name)
		fi, err := os.Stat(src)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return "", err
		}
		hdr := &tar.Header{Name: name, Mode: int64(fi.Mode().Perm()), Size: int64(len(data)), ModTime: fi.ModTime(), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			return "", err
		}
		if _, err := tw.Write(data); err != nil {
			return "", err
		}
		want[name] = data
	}
	if err := tw.Close(); err != nil {
		return "", err
	}
	if err := gz.Close(); err != nil {
		return "", err
	}
	// O_EXCL: two resets in the same second never write over each other.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if err := checkResetBackup(path, want); err != nil {
		return "", fmt.Errorf("the backup %s did not read back: %w", rel, err)
	}
	// Flush the new directory entry too, so a power cut right after the key is
	// removed can't lose the archive's name.
	if err := syncDir(dir); err != nil {
		return "", fmt.Errorf("the backup %s could not be flushed: %w", rel, err)
	}
	return rel, nil
}

func checkResetBackup(path string, want map[string][]byte) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	seen := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		got, err := io.ReadAll(tr)
		if err != nil {
			return err
		}
		if w, ok := want[hdr.Name]; !ok || !bytes.Equal(w, got) {
			return fmt.Errorf("%s differs from the original", hdr.Name)
		}
		seen++
	}
	if seen != len(want) {
		return fmt.Errorf("holds %d of %d files", seen, len(want))
	}
	return nil
}

// doReset backs up, then changes what mode asks for, then asks for the
// daemon restart. The key files go last, so a daemon that restarts early for
// any other reason already finds the new allow list and peers. Any error
// before the key is removed leaves the node on its old identity.
func doReset(cfgDir string, mode resetMode, now time.Time) (string, error) {
	if mode != resetKeys && mode != resetKeysPeers {
		return "", fmt.Errorf("unknown reset %q", mode)
	}
	allowMu.Lock()
	defer allowMu.Unlock()
	unlock := lockDir(cfgDir)
	defer unlock()

	stamp := now.UTC().Format("20060102T150405Z")
	backup, err := writeResetBackup(cfgDir, stamp)
	if err != nil {
		return "", fmt.Errorf("backup failed, nothing was changed: %w", err)
	}
	if mode == resetKeysPeers {
		yamlPath := filepath.Join(cfgDir, "fips", "fips.yaml")
		y, err := os.ReadFile(yamlPath)
		if err != nil {
			return backup, fmt.Errorf("can't read fips.yaml, nothing was changed: %w", err)
		}
		block, err := peersBlock(cfgDir, y, stamp)
		if err != nil {
			return backup, fmt.Errorf("nothing was changed: %w", err)
		}
		if err := writeAtomic(yamlPath, replacePeers(y, block)); err != nil {
			return backup, fmt.Errorf("can't write fips.yaml, nothing was changed: %w", err)
		}
		if err := writeAtomic(allowPath(cfgDir), []byte(allowListHeader)); err != nil {
			return backup, fmt.Errorf("fips.yaml was reset but the allow list could not be emptied (%w); the key was not changed", err)
		}
	}
	for _, name := range []string{"fips/fips.key", "fips/fips.pub"} {
		if err := os.Remove(filepath.Join(cfgDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return backup, fmt.Errorf("can't remove %s: %w", name, err)
		}
	}
	if err := os.WriteFile(filepath.Join(cfgDir, restartRequest), []byte(stamp+"\n"), 0o644); err != nil {
		return backup, fmt.Errorf("the key was removed but the restart could not be asked for (%w): run docker compose restart fips", err)
	}
	return backup, nil
}

// resetTracker remembers the last reset this hub made, so the dashboard can
// say when the new key is in and what to do with it.
type resetTracker struct {
	mu      sync.Mutex
	at      time.Time
	mode    resetMode
	oldNpub string
	backup  string
}

func (t *resetTracker) record(mode resetMode, oldNpub, backup string, at time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.at, t.mode, t.oldNpub, t.backup = at, mode, oldNpub, backup
}

// resetView is the reset's state for the page.
type resetView struct {
	Pending bool // the daemon has not written the new key yet
	Stuck   bool // and it has been too long
	Done    bool
	Peers   bool
	Backup  string
	OldNpub string
}

func (t *resetTracker) view(currentNpub string, now time.Time) *resetView {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.at.IsZero() {
		return nil
	}
	v := &resetView{Peers: t.mode == resetKeysPeers, Backup: t.backup, OldNpub: t.oldNpub}
	if currentNpub == "" || currentNpub == t.oldNpub {
		v.Pending = true
		v.Stuck = now.Sub(t.at) > resetStuckAfter
	} else {
		v.Done = true
	}
	return v
}

// resetAllowed: a reset needs a loopback Host AND a hub bound to loopback.
// The Host header is chosen by the client, so on its own it proves nothing
// once HUB_BIND opens the hub to the network: a signed-in LAN client can send
// Host: localhost. RemoteAddr doesn't help either, since Docker NAT puts the
// gateway address there. So with a network bind, reset is off for everyone.
//
// The Nostr gate (gate/) proxies home-network browsers with Host set to the
// hub's loopback address, so it marks them with X-Fips-Dns-Gate; those never
// reset either. A local browser can't be tricked into sending that header to
// another site, and sending it itself only hides its own Reset.
func (c config) resetAllowed(r *http.Request) bool {
	if c.auth != nil && c.auth.remote {
		return false
	}
	return loopbackHost(r.Host) && !viaGate(r)
}

func viaGate(r *http.Request) bool { return r.Header.Get("X-Fips-Dns-Gate") != "" }

// serveReset: POST /reset with mode and the word RESET typed in confirm.
// Only from this computer, never from the home network, even with a login:
// a reset cuts every device off until it is set up again.
func (c config) serveReset(tmpl *template.Template) http.HandlerFunc {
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
		if !c.resetAllowed(r) {
			fail(http.StatusForbidden, "Reset only works on this server itself, at http://localhost:8080, while the hub is not open to the home network (HUB_BIND).")
			return
		}
		mode := resetMode(r.PostForm.Get("mode"))
		if mode != resetKeys && mode != resetKeysPeers {
			fail(http.StatusBadRequest, "Nothing was reset: choose one of the two resets.")
			return
		}
		if r.PostForm.Get("confirm") != "RESET" {
			fail(http.StatusBadRequest, "Nothing was reset: type RESET, in capitals, to confirm.")
			return
		}
		old, _ := readNode(c.cfgDir)
		if v := c.resets.view(old.Npub, time.Now()); v != nil && v.Pending {
			fail(http.StatusConflict, "Nothing was reset: the last reset is still waiting for the FIPS node to restart.")
			return
		}
		if old.Npub == "" {
			fail(http.StatusConflict, "Nothing was reset: this server has no FIPS key yet, so there is nothing to roll.")
			return
		}
		now := time.Now()
		backup, err := doReset(c.cfgDir, mode, now)
		if err != nil {
			log.Printf("hub: reset (%s): %v", mode, err)
			fail(http.StatusInternalServerError, "Reset failed: "+err.Error())
			return
		}
		c.resets.record(mode, old.Npub, backup, now)
		log.Printf("hub: reset (%s): old key %s saved in %s; waiting for the FIPS node to restart", mode, old.Npub, backup)
		http.Redirect(w, r, "/#reset", http.StatusSeeOther)
	}
}
