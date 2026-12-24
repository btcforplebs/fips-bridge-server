package main

// Device setup in the terminal, right after install.sh starts the stack
// (`docker compose exec hub /hub setup --if-new`), so a server with no screen
// is set up without opening anything.
//
// It prints who this server is on the mesh and where devices link to it,
// then reads device IDs one at a time: paste an npub, give it a name, confirm
// with y, and it is on the allow list. Enter on an empty line (or no
// terminal at all) ends it. FIPS_DNS_SKIP_SETUP=1 skips it without a word.
// With --if-new it says one line and asks nothing once a device is allowed,
// so running the installer again to update asks nothing.

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

const setupLater = "You can add devices any time on the dashboard, or with scripts/allow.sh add <npub> \"<name>\"."

// setupNodeWait is how long setup waits for the FIPS daemon to create its
// key on a first start.
var setupNodeWait = 60 * time.Second

type setupIO struct {
	in  *bufio.Reader
	out io.Writer
}

// line reads one trimmed line. ok is false at the end of input (Ctrl-D, or no
// terminal), which every prompt treats as "stop".
func (t setupIO) line(prompt string) (string, bool) {
	fmt.Fprint(t.out, prompt)
	s, err := t.in.ReadString('\n')
	if err != nil && s == "" {
		fmt.Fprintln(t.out)
		return "", false
	}
	return strings.TrimSpace(s), true
}

func runSetup(args []string, cfg config, in io.Reader, out io.Writer) int {
	ifNew := false
	for _, a := range args {
		switch a {
		case "--if-new":
			ifNew = true
		default:
			fmt.Fprintln(os.Stderr, "usage: hub setup [--if-new]")
			return 2
		}
	}
	if os.Getenv("FIPS_DNS_SKIP_SETUP") == "1" {
		return 0
	}
	if ifNew {
		if l, err := readAllowList(cfg.cfgDir); err == nil && len(l.Entries) > 0 {
			fmt.Fprintf(out, "%s already allowed; add more on the dashboard or with scripts/allow.sh.\n", plural(len(l.Entries), "device"))
			return 0
		}
	}
	t := setupIO{in: bufio.NewReader(in), out: out}

	n, err := waitNode(cfg.cfgDir, setupNodeWait)
	fmt.Fprintln(out)
	fmt.Fprintln(out, "FIPS Bridge Server: device setup")
	if err != nil {
		fmt.Fprintln(out, "  "+err.Error())
		fmt.Fprintln(out, "  Its ID will be on the dashboard once it is there. You can still allow devices now.")
	} else {
		fmt.Fprintln(out, "  This server's ID (npub):  "+n.Npub)
		fmt.Fprintln(out, "  Its mesh address:         "+n.Addr.String())
	}
	link := "this computer's address on your network"
	if cfg.hostAddr != "" {
		link = cfg.hostAddr
	}
	fmt.Fprintf(out, "  Devices link to:          %s port %s (UDP)\n", link, cfg.udpPort)
	fmt.Fprintln(out)
	fmt.Fprintln(out, "On each device, in the FIPS Bridge app: add this server as a peer (the ID and")
	fmt.Fprintln(out, "address above), then add its ID under DNS provider, and under Tor node if you")
	fmt.Fprintln(out, "switched Tor on. Then allow the device here with its own ID, shown in the app.")
	fmt.Fprintln(out)

	added := 0
	for {
		raw, ok := t.line("Paste a device's npub (Enter to finish): ")
		if !ok || raw == "" {
			break
		}
		npub, addr, err := meshAddr(raw)
		if err != nil {
			fmt.Fprintln(out, "  "+upperFirst(err.Error())+".")
			continue
		}
		if l, err := readAllowList(cfg.cfgDir); err == nil {
			if e, ok := l.find(npub); ok {
				fmt.Fprintf(out, "  Already allowed%s.\n", nameSuffix(e.Name))
				continue
			}
		}
		name, ok := t.line("Name for this device (for example: Phone): ")
		if !ok {
			break
		}
		name = cleanName(name)
		label := name
		if label == "" {
			label = "this device"
		}
		answer, ok := t.line(fmt.Sprintf("Allow %s (%s, mesh address %s)? [y/N] ", label, shortNpub(npub), addr))
		if !ok {
			break
		}
		if a := strings.ToLower(answer); a != "y" && a != "yes" {
			fmt.Fprintln(out, "  Not added.")
			continue
		}
		if _, err := addDevice(cfg.cfgDir, npub, name); err != nil && !errors.Is(err, errAlreadyAllowed) {
			fmt.Fprintln(out, "  Not added: "+err.Error())
			continue
		}
		added++
		fmt.Fprintf(out, "  Allowed. %s can use this server within a few seconds.\n", upperFirst(label))
	}
	if added > 0 {
		fmt.Fprintf(out, "%s added.\n", plural(added, "device"))
	}
	fmt.Fprintln(out, setupLater)
	return 0
}

func nameSuffix(name string) string {
	if name == "" {
		return ""
	}
	return ", as " + name
}

// waitNode waits for the FIPS daemon's key, which it writes on first start.
func waitNode(cfgDir string, wait time.Duration) (node, error) {
	deadline := time.Now().Add(wait)
	for {
		n, err := readNode(cfgDir)
		if err == nil || !errors.Is(err, errNoNode) || time.Now().After(deadline) {
			return n, err
		}
		time.Sleep(time.Second)
	}
}
