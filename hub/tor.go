package main

// The Tor switch: may the devices on the allow list open .onion sites through
// this server?
//
// It is one word, on or off, in /cfg/tor/switch, off when there is no file.
// The hub only writes that word (as `fips-dns tor` and the installer do) and
// never touches Docker: the tor container starts or stops Tor to match
// (tor/entrypoint.sh), and the netns container opens or closes port 9051 for
// the allowed devices (fips/allow-apply.sh). What Tor is really doing comes
// back in /cfg/tor/status, which the tor container rewrites at least once a
// minute.

import (
	"errors"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	torSwitchPath = "tor/switch"
	torStatusPath = "tor/status"
	// Older than this and the tor container isn't running: it rewrites its
	// status every minute.
	torStatusMaxAge = 3 * time.Minute
)

// torView is the switch and what Tor is doing about it.
type torView struct {
	On     bool   // the switch
	State  string // "off", "waiting", "starting", "on", "error", "down"
	Detail string
}

func readTorSwitch(cfgDir string) bool {
	data, err := os.ReadFile(filepath.Join(cfgDir, torSwitchPath))
	return err == nil && strings.TrimSpace(string(data)) == "on"
}

func writeTorSwitch(cfgDir string, on bool) error {
	path := filepath.Join(cfgDir, torSwitchPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	word := "off\n"
	if on {
		word = "on\n"
	}
	return writeAtomic(path, []byte(word))
}

func readTor(cfgDir string, now time.Time) torView {
	v := torView{On: readTorSwitch(cfgDir), State: "down", Detail: "the tor container isn't running"}
	path := filepath.Join(cfgDir, torStatusPath)
	info, err := os.Stat(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			v.Detail = err.Error()
		}
		return v
	}
	if now.Sub(info.ModTime()) > torStatusMaxAge {
		return v
	}
	data, err := os.ReadFile(path)
	if err != nil {
		v.Detail = err.Error()
		return v
	}
	v.State, v.Detail, _ = strings.Cut(strings.TrimSpace(string(data)), "\t")
	return v
}

// Label is the one line the page shows for what Tor is doing.
func (v torView) Label() string {
	switch {
	case v.On && v.State == "on":
		return "on, .onion sites only"
	case v.On && v.State == "error":
		return "stopped, trying again"
	case v.On && v.State == "down":
		return "on, but not running"
	case v.On:
		return "connecting…"
	case v.State == "off" || v.State == "down":
		return "off"
	}
	return "turning off…"
}

// Dot is the colour that goes with Label, as a tile state. Off is a choice,
// not a problem, so it is grey.
func (v torView) Dot() string {
	switch {
	case !v.On:
		return "off"
	case v.State == "on":
		return "up"
	}
	return "warn"
}

func (v torView) tile() tile { return tile{Name: "Tor", State: v.Dot(), Detail: v.Label()} }

// serveTor flips the switch. No second question: nothing is lost either way.
func (c config) serveTor(tmpl *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !c.checkForm(w, r) {
			return
		}
		want := r.PostForm.Get("tor")
		if want != "on" && want != "off" {
			http.Error(w, "tor must be on or off", http.StatusBadRequest)
			return
		}
		if err := writeTorSwitch(c.cfgDir, want == "on"); err != nil {
			log.Printf("hub: tor %s: %v", want, err)
			p := c.buildPage(r.Context())
			c.viewer(&p, r)
			p.Error = "Couldn't save the Tor switch: " + err.Error()
			render(w, tmpl, p, http.StatusInternalServerError)
			return
		}
		log.Printf("hub: tor switched %s", want)
		http.Redirect(w, r, "/?done=tor-"+want+"#tor", http.StatusSeeOther)
	}
}
