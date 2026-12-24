package main

// The allow list: which devices may ask this server for DNS.
//
// /cfg/allow.list is the source of truth, one device per line:
//
//	<npub> <name...>
//
// with # comments and blank lines ignored. A line may also start with a mesh
// address (fd...) instead of an npub, for a device whose key isn't known;
// the hub counts those as allowed but can only show and change npub lines.
// Every change made through the hub (dashboard, `hub allow`, `hub setup`)
// rewrites the list and nothing else. The netns container
// (fips/allow-apply.sh) turns it into /cfg/fips/fips.d/dns-allow.nft within
// a couple of seconds, the same file `fips-dns allow` feeds. That file lets
// each listed device's mesh address (one /128 each) reach port 53; FIPS's own
// default-deny drops every other DNS packet on the mesh.
//
// Edits keep the rest of the file as it was: comments, order and lines the
// hub can't read are left alone, so a hand-edited list survives. Lines the
// hub can't read are not allowed, and the dashboard says which ones they are.
//
// Writes are atomic (a temp file in the same folder, then rename), so the
// netns container never loads half a file.

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unicode"
)

const (
	allowListName = "allow.list"
	nftRelPath    = "fips/fips.d/dns-allow.nft"
	maxNameLen    = 64
)

// allowMu serialises edits inside this process. Another process (`hub allow`
// in a one-off container) is kept out by a lock on the folder (lockDir).
var allowMu sync.Mutex

type allowEntry struct {
	Npub string
	Name string
	Addr netip.Addr
	line int
}

type badLine struct {
	Line int
	Text string
	Why  string
}

type allowList struct {
	Entries  []allowEntry
	AddrOnly []netip.Addr // lines that name a mesh address, not an npub
	Bad      []badLine
	lines    []string // the file as read, for edits that keep the rest
}

func allowPath(cfgDir string) string { return filepath.Join(cfgDir, allowListName) }
func nftPath(cfgDir string) string   { return filepath.Join(cfgDir, nftRelPath) }

// cleanName makes a device name one tidy line.
func cleanName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	if r := []rune(name); len(r) > maxNameLen {
		name = string(r[:maxNameLen])
	}
	return name
}

func parseAllowList(data []byte) allowList {
	var l allowList
	seen := map[string]bool{}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")
	if text != "" {
		l.lines = strings.Split(text, "\n")
	}
	for i, raw := range l.lines {
		s := strings.TrimSpace(raw)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		fields := strings.Fields(s)
		if a, err := netip.ParseAddr(strings.ToLower(fields[0])); err == nil && strings.HasPrefix(strings.ToLower(fields[0]), "fd") && a.Is6() {
			l.AddrOnly = append(l.AddrOnly, a)
			continue
		}
		npub, addr, err := meshAddr(fields[0])
		if err != nil {
			l.Bad = append(l.Bad, badLine{Line: i + 1, Text: s, Why: err.Error()})
			continue
		}
		if seen[npub] {
			l.Bad = append(l.Bad, badLine{Line: i + 1, Text: s, Why: "this device is already listed above"})
			continue
		}
		seen[npub] = true
		l.Entries = append(l.Entries, allowEntry{
			Npub: npub,
			Name: cleanName(strings.Join(fields[1:], " ")),
			Addr: addr,
			line: i,
		})
	}
	return l
}

func readAllowList(cfgDir string) (allowList, error) {
	data, err := os.ReadFile(allowPath(cfgDir))
	if errors.Is(err, os.ErrNotExist) {
		return allowList{}, nil
	}
	if err != nil {
		return allowList{}, err
	}
	return parseAllowList(data), nil
}

func (l allowList) find(npub string) (allowEntry, bool) {
	for _, e := range l.Entries {
		if e.Npub == npub {
			return e, true
		}
	}
	return allowEntry{}, false
}

func (l allowList) bytes() []byte {
	if len(l.lines) == 0 {
		return nil
	}
	return []byte(strings.Join(l.lines, "\n") + "\n")
}

var (
	errAlreadyAllowed = errors.New("that device is already allowed")
	errNotAllowed     = errors.New("that device is not on the allow list")
)

const allowListHeader = "# fips-dns allow list: devices that may use this server.\n" +
	"# One per line: <npub> <name>. Lines starting with # are ignored.\n" +
	"# Change it with the dashboard or fips-dns allow/remove; the firewall follows.\n"

// addDevice puts a device on the list. It
// returns the entry as stored. Adding a device that is already there changes
// nothing and returns errAlreadyAllowed with the existing entry.
func addDevice(cfgDir, npub, name string) (allowEntry, error) {
	npub, addr, err := meshAddr(npub)
	if err != nil {
		return allowEntry{}, err
	}
	name = cleanName(name)
	var added allowEntry
	err = editAllowList(cfgDir, func(l *allowList) error {
		if e, ok := l.find(npub); ok {
			added = e
			return errAlreadyAllowed
		}
		if len(l.lines) == 0 {
			l.lines = strings.Split(strings.TrimSuffix(allowListHeader, "\n"), "\n")
		}
		line := npub
		if name != "" {
			line += " " + name
		}
		l.lines = append(l.lines, line)
		added = allowEntry{Npub: npub, Name: name, Addr: addr}
		return nil
	})
	return added, err
}

// removeDevice takes a device off the list.
func removeDevice(cfgDir, npub string) (allowEntry, error) {
	npub, _, err := meshAddr(npub)
	if err != nil {
		return allowEntry{}, err
	}
	var removed allowEntry
	err = editAllowList(cfgDir, func(l *allowList) error {
		e, ok := l.find(npub)
		if !ok {
			return errNotAllowed
		}
		removed = e
		l.lines = append(l.lines[:e.line:e.line], l.lines[e.line+1:]...)
		return nil
	})
	return removed, err
}

// editAllowList reads the list, applies change, and writes the list, under
// the locks. When change returns an error nothing is written.
func editAllowList(cfgDir string, change func(*allowList) error) error {
	allowMu.Lock()
	defer allowMu.Unlock()
	unlock := lockDir(cfgDir)
	defer unlock()

	l, err := readAllowList(cfgDir)
	if err != nil {
		return err
	}
	if err := change(&l); err != nil {
		return err
	}
	return writeAtomic(allowPath(cfgDir), l.bytes())
}

// nftInSync reports whether the firewall file the netns container wrote
// lets in exactly the addresses on the list. No file and an empty list agree:
// nobody gets DNS either way.
func nftInSync(cfgDir string, l allowList) bool {
	want := map[netip.Addr]bool{}
	for _, e := range l.Entries {
		want[e.Addr] = true
	}
	for _, a := range l.AddrOnly {
		want[a] = true
	}
	have, err := os.ReadFile(nftPath(cfgDir))
	if errors.Is(err, os.ErrNotExist) {
		return len(want) == 0
	}
	if err != nil {
		return false
	}
	got := map[netip.Addr]bool{}
	for _, line := range strings.Split(string(have), "\n") {
		rest, ok := strings.CutPrefix(line, "define fips_dns_clients = {")
		if !ok {
			continue
		}
		for _, f := range strings.Split(strings.TrimSuffix(strings.TrimSpace(rest), "}"), ",") {
			a, err := netip.ParseAddr(strings.TrimSpace(f))
			if err != nil {
				return false
			}
			got[a] = true
		}
	}
	return maps.Equal(got, want)
}

// writeAtomic replaces path with data: a temp file in the same folder,
// flushed, mode 0644, then renamed over the old one.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // a no-op once renamed
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0o644); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// lockDir holds an exclusive lock on the config folder until the returned
// function is called, so two processes never edit the list at once. Where
// the folder can't be locked (some shared mounts), it carries on without.
func lockDir(dir string) func() {
	f, err := os.Open(dir)
	if err != nil {
		return func() {}
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return func() {}
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}
}

// runAllow is `hub allow add|remove|list`.
func runAllow(args []string, cfgDir string, out, errOut io.Writer) int {
	usage := func() int {
		fmt.Fprintln(errOut, "usage: hub allow add <npub> [name]  |  hub allow remove <npub>  |  hub allow list  |  hub allow example-npub")
		return 2
	}
	if len(args) == 0 {
		return usage()
	}
	switch args[0] {
	case "add":
		if len(args) < 2 {
			return usage()
		}
		e, err := addDevice(cfgDir, args[1], strings.Join(args[2:], " "))
		switch {
		case errors.Is(err, errAlreadyAllowed):
			fmt.Fprintf(out, "Already allowed: %s  %s  %s\n", e.Npub, e.Addr, e.Name)
			return 0
		case err != nil:
			fmt.Fprintf(errOut, "Not added: %v\n", err)
			return 1
		}
		fmt.Fprintf(out, "Allowed: %s  %s  %s\n", e.Npub, e.Addr, e.Name)
		fmt.Fprintln(out, "It can use this server within a few seconds.")
		return 0
	case "remove":
		if len(args) != 2 {
			return usage()
		}
		e, err := removeDevice(cfgDir, args[1])
		if err != nil {
			fmt.Fprintf(errOut, "Not removed: %v\n", err)
			return 1
		}
		fmt.Fprintf(out, "Removed: %s  %s  %s\n", e.Npub, e.Addr, e.Name)
		return 0
	case "example-npub":
		// A throwaway, valid device ID (fresh random key), for tests.
		if len(args) != 1 {
			return usage()
		}
		// Half of all 32-byte strings are not the x of a secp256k1 point,
		// and FIPS (fipsctl address, the daemon) refuses those, so draw
		// again until it is one.
		var k [32]byte
		for {
			if _, err := rand.Read(k[:]); err != nil {
				fmt.Fprintln(errOut, err)
				return 1
			}
			if onCurve(k) {
				break
			}
		}
		fmt.Fprintln(out, encodeNpub(k))
		return 0
	case "list":
		if len(args) != 1 {
			return usage()
		}
		l, err := readAllowList(cfgDir)
		if err != nil {
			fmt.Fprintf(errOut, "Can't read the allow list: %v\n", err)
			return 1
		}
		printAllowList(out, l)
		if len(l.Entries) == 0 {
			fmt.Fprintln(errOut, "No devices are allowed yet.")
		}
		for _, b := range l.Bad {
			fmt.Fprintf(errOut, "allow.list line %d ignored: %s\n", b.Line, b.Why)
		}
		return 0
	}
	return usage()
}

// secp256k1's field prime, p = 2^256 - 2^32 - 977.
var curveP, _ = new(big.Int).SetString("fffffffffffffffffffffffffffffffffffffffffffffffffffffffefffffc2f", 16)

// onCurve reports whether x is the x coordinate of a secp256k1 point, the
// check FIPS makes on every key: x < p and x^3 + 7 is a square mod p
// (Euler's criterion).
func onCurve(x [32]byte) bool {
	xi := new(big.Int).SetBytes(x[:])
	if xi.Cmp(curveP) >= 0 {
		return false
	}
	y2 := new(big.Int).Exp(xi, big.NewInt(3), curveP)
	y2.Add(y2, big.NewInt(7)).Mod(y2, curveP)
	if y2.Sign() == 0 {
		return true
	}
	e := new(big.Int).Rsh(new(big.Int).Sub(curveP, big.NewInt(1)), 1)
	return new(big.Int).Exp(y2, e, curveP).Cmp(big.NewInt(1)) == 0
}

// printAllowList writes one device per line, npub<TAB>mesh address<TAB>name,
// and nothing else: scripts read it.
func printAllowList(out io.Writer, l allowList) {
	for _, e := range l.Entries {
		fmt.Fprintf(out, "%s\t%s\t%s\n", e.Npub, e.Addr, e.Name)
	}
}
