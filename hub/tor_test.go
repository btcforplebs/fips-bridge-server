package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTorSwitchAndStatus(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	if v := readTor(dir, now); v.On || v.Label() != "off" || v.Dot() != "off" {
		t.Fatalf("no files must read as off, got %+v", v)
	}
	if err := writeTorSwitch(dir, true); err != nil {
		t.Fatal(err)
	}
	status := func(s string) {
		if err := os.WriteFile(filepath.Join(dir, torStatusPath), []byte(s+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ status, label, dot string }{
		{"on\t[fd00::1]:9051", "on, .onion sites only", "up"},
		{"starting\t10%", "connecting…", "warn"},
		{"waiting\tx", "connecting…", "warn"},
		{"error\tx", "stopped, trying again", "warn"},
	} {
		status(c.status)
		if v := readTor(dir, now); !v.On || v.Label() != c.label || v.Dot() != c.dot {
			t.Errorf("%q: got %+v %q %q", c.status, v, v.Label(), v.Dot())
		}
	}
	// A status nobody refreshes any more must not keep saying "on".
	status("on\tx")
	if v := readTor(dir, now.Add(torStatusMaxAge+time.Minute)); v.State != "down" || v.Dot() != "warn" {
		t.Errorf("stale status read as %+v", v)
	}
	for _, junk := range []string{"", "ON", "on off", "yes"} {
		if err := os.WriteFile(filepath.Join(dir, torSwitchPath), []byte(junk), 0o644); err != nil {
			t.Fatal(err)
		}
		if readTorSwitch(dir) {
			t.Errorf("switch %q must read as off", junk)
		}
	}
}

func TestTorForm(t *testing.T) {
	dir := t.TempDir()
	cfg := config{cfgDir: dir, piholeDNS: "127.0.0.1:1", docsAddr: "127.0.0.1:1", csrfToken: "token", auth: &auth{}}
	mux := newMux(cfg)
	post := func(csrf, word, origin string) int {
		r := httptest.NewRequest("POST", "http://localhost:8080/tor", strings.NewReader(url.Values{"csrf": {csrf}, "tor": {word}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	if c := post("wrong", "on", ""); c != http.StatusForbidden || readTorSwitch(dir) {
		t.Fatalf("a bad form token gave %d", c)
	}
	if c := post("token", "on", "http://evil.example"); c != http.StatusForbidden || readTorSwitch(dir) {
		t.Fatalf("another site's form gave %d", c)
	}
	if c := post("token", "maybe", ""); c != http.StatusBadRequest || readTorSwitch(dir) {
		t.Fatalf("a junk value gave %d", c)
	}
	if c := post("token", "on", ""); c != http.StatusSeeOther || !readTorSwitch(dir) {
		t.Fatalf("on gave %d", c)
	}
	if c := post("token", "off", ""); c != http.StatusSeeOther || readTorSwitch(dir) {
		t.Fatalf("off gave %d", c)
	}
	r := httptest.NewRequest("GET", "http://localhost:8080/tor", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /tor gave %d", w.Code)
	}
}
