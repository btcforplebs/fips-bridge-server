#!/usr/bin/env bash
# Tests the fips-dns CLI's own commands (help, addr, status) against stubbed
# fipsctl, docker, dig and qrencode, in both modes. No root, no network, runs
# on a Mac too:
#
#   bash scripts/test-cli.sh
#
# allow/remove/list against real firewalls are in test-allow.sh.
set -euo pipefail
cd "$(dirname "$0")/.."
ROOT=$PWD
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fails=0
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; fails=$((fails + 1)); }

NPUB=npub1emh5ltshpq4fc304pm8gl7pxtfmpqqgz2xcm8kqm4mxwlde7zupqgrma73
ADDR=fd21:265:bcb:e270:c23a:5561:b3a9:b021

# A stack folder: the CLI finds .env and cfg/ next to itself.
mkdir -p "$tmp/stack/cfg/fips" "$tmp/stack/fips" "$tmp/bin"
cp "$ROOT/fips-dns" "$tmp/stack/fips-dns"
printf '%s\n' "$NPUB" > "$tmp/stack/cfg/fips/fips.pub"
printf '# list\nnpub1aaa one\nnpub1bbb two\n' > "$tmp/stack/cfg/allow.list"
# allow-apply stand-in: two listed, one in the firewall.
cat > "$tmp/stack/fips/allow-apply.sh" <<'STUB'
#!/bin/sh
case $1 in
  --resolve) printf 'fd00::1\tone\tnpub1aaa\nfd00::2\ttwo\tnpub1bbb\n' ;;
  --applied) echo fd00::1 ;;
esac
STUB

# fipsctl: FIPS_UP=1 answers status (real pretty JSON shape, incl. a nested
# object whose keys must not be read), else fails like a stopped daemon.
cat > "$tmp/bin/fipsctl" <<STUB
#!/bin/sh
if [ "\$1 \$2" = "show status" ]; then
  [ "\${FIPS_UP:-1}" = 1 ] || { echo "connect: No such file" >&2; exit 1; }
  cat <<JSON
{
  "connection_count": 0,
  "forwarding": {
    "state": "nested-not-me",
    "peer_count": 999
  },
  "ipv6_addr": "$ADDR",
  "npub": "$NPUB",
  "peer_count": 12,
  "state": "running",
  "tun_name": "fips0",
  "tun_state": "active"
}
JSON
elif [ "\$1" = address ] && [ "\${2:-}" = "$NPUB" ]; then
  echo "$ADDR"
else
  exit 1
fi
STUB
# dig: answers when DNS_UP=1.
cat > "$tmp/bin/dig" <<'STUB'
#!/bin/sh
[ "${DNS_UP:-1}" = 1 ] && echo ';; ->>HEADER<<- opcode: QUERY, status: NOERROR, id: 1' || echo ';; connection timed out'
STUB
# docker: `ps` lists $RUNNING; `exec <c> cmd...` runs cmd here.
cat > "$tmp/bin/docker" <<'STUB'
#!/bin/sh
case $1 in
  ps) for c in ${RUNNING:-}; do echo "$c"; done ;;
  exec) shift; [ "$1" = -i ] && shift; shift; exec "$@" ;;
esac
STUB
cat > "$tmp/bin/qrencode" <<'STUB'
#!/bin/sh
echo "QR:$*"
STUB
chmod +x "$tmp"/bin/* "$tmp/stack/fips-dns" "$tmp/stack/fips/allow-apply.sh"
# The docker-mode netns helper name maps to the stub too.
ln -s "$tmp/stack/fips/allow-apply.sh" "$tmp/bin/fips-dns-allow-apply"

# A PATH with the stubs plus only the basic tools (so "no qrencode" is real).
base=$tmp/base
mkdir -p "$base"
for t in sh cat sed awk grep tr head tail cut printf mkdir rmdir mv chmod rm dirname readlink sleep basename env; do
  p=$(command -v $t 2>/dev/null) || continue
  case $p in /*) ln -sf "$p" "$base/$t" ;; esac
done

cli() { # mode, then args; env from the caller
  env -i PATH="$tmp/bin:$base" HOME="$tmp" FIPS_DNS_MODE="$1" \
    FIPS_UP="${FIPS_UP:-1}" DNS_UP="${DNS_UP:-1}" RUNNING="${RUNNING:-}" \
    "$tmp/stack/fips-dns" "${@:2}"
}

# ---- help ----------------------------------------------------------------
out=$(cli host help); rc=$?
for c in addr status allow remove list tor help; do
  grep -q "^  fips-dns $c" <<<"$out" || bad "help lists $c"
done
[[ $rc == 0 ]] && ok "help lists every command, exit 0" || bad "help exit $rc"
[[ $(grep -c '^  fips-dns ' <<<"$out") == 7 ]] && ok "help: one line per command" || bad "help line count"
set +e
out=$(cli host 2>&1); rc=$?
set -e
[[ $rc == 2 ]] && grep -q 'fips-dns status' <<<"$out" && ok "no args prints help, exit 2" || bad "no args ($rc)"
set +e
out=$(cli host frob 2>&1); rc=$?
set -e
[[ $rc == 2 ]] && grep -q "unknown command 'frob'" <<<"$out" && grep -q 'fips-dns addr' <<<"$out" &&
  ok "unknown command says so and prints help, exit 2" || bad "unknown command ($rc)"

# ---- addr ----------------------------------------------------------------
for mode in host docker; do
  out=$(cli $mode addr)
  grep -qx "npub:    $NPUB" <<<"$out" && grep -qx "address: $ADDR" <<<"$out" &&
    ok "$mode: addr prints the full npub and mesh address" || { bad "$mode addr"; echo "$out"; }
done
rm "$tmp/bin/qrencode"
out=$(cli host addr)
! grep -q 'QR:' <<<"$out" && ! grep -qi qrencode <<<"$out" && ok "addr without qrencode: no QR, no complaint" || bad "addr no qrencode"
cat > "$tmp/bin/qrencode" <<'STUB'
#!/bin/sh
echo "QR:$*"
STUB
chmod +x "$tmp/bin/qrencode"
out=$(cli host addr)
grep -q "QR:.*$NPUB" <<<"$out" && ok "addr with qrencode: QR of the npub" || bad "addr qr"
# Daemon down: npub from the key file, address from fipsctl address.
out=$(env -i PATH="$tmp/bin:$base" FIPS_DNS_MODE=host FIPS_UP=0 FIPS_DNS_NODE_PUB="$tmp/stack/cfg/fips/fips.pub" "$tmp/stack/fips-dns" addr)
grep -qx "npub:    $NPUB" <<<"$out" && grep -qx "address: $ADDR" <<<"$out" &&
  ok "addr with the daemon down: from fips.pub" || { bad "addr daemon down"; echo "$out"; }
set +e
out=$(env -i PATH="$tmp/bin:$base" FIPS_DNS_MODE=host FIPS_UP=0 FIPS_DNS_NODE_PUB="$tmp/none" "$tmp/stack/fips-dns" addr 2>&1); rc=$?
set -e
[[ $rc == 1 ]] && grep -q "can't find this server's FIPS key" <<<"$out" && ok "addr with no key: clear error, exit 1" || bad "addr no key ($rc)"

# ---- status --------------------------------------------------------------
set +e
out=$(RUNNING="fips-dns-unbound fips-dns-pihole" cli host status); rc=$?
set -e
[[ $rc == 0 ]] && grep -q '^FIPS node: *up, 12 peers, fips0 active' <<<"$out" &&
  grep -q "^DNS on fips0: answering on \[$ADDR\]:53" <<<"$out" &&
  grep -q '^Profile: *Full' <<<"$out" && grep -q '^Allowed: *2 device(s), 1 in the firewall now' <<<"$out" &&
  ok "host: status healthy, Full, 2 allowed / 1 live" || { bad "host status"; echo "$out"; }
out=$(RUNNING="fips-dns-unbound-lite" cli docker status)
grep -q '^Profile: *Lite' <<<"$out" && ok "docker: status Lite" || { bad "status lite"; echo "$out"; }
grep -q '^Tor: *off' <<<"$out" && ok "docker: no switch file reads as Tor off" || { bad "status tor off"; echo "$out"; }
mkdir -p "$tmp/stack/cfg/tor"; echo on > "$tmp/stack/cfg/tor/switch"
out=$(RUNNING="fips-dns-pihole" cli docker status)
grep -q '^Tor: *switched on' <<<"$out" && ok "docker: status shows the Tor switch on" || { bad "status tor on"; echo "$out"; }
rm -r "$tmp/stack/cfg/tor"
set +e
out=$(DNS_UP=0 RUNNING="fips-dns-pihole" cli host status); rc=$?
set -e
[[ $rc == 1 ]] && grep -q "NOT answering" <<<"$out" && ok "status: DNS down -> NOT answering, exit 1" || { bad "status dns down"; echo "$out"; }
set +e
out=$(env -i PATH="$tmp/bin:$base" FIPS_DNS_MODE=host FIPS_UP=0 FIPS_DNS_NODE_PUB="$tmp/stack/cfg/fips/fips.pub" RUNNING=fips-dns-pihole "$tmp/stack/fips-dns" status); rc=$?
set -e
[[ $rc == 1 ]] && grep -q '^FIPS node: *DOWN' <<<"$out" && ok "status: daemon down -> DOWN, exit 1" || { bad "status daemon down"; echo "$out"; }
mv "$tmp/stack/cfg/allow.list" "$tmp/allow.list.off"
out=$(RUNNING=fips-dns-pihole cli host status)
grep -q '^Allowed: *nobody yet' <<<"$out" && ok "status: no list -> nobody yet" || { bad "status no list"; echo "$out"; }

if [[ $fails -gt 0 ]]; then echo "test-cli: $fails failed"; exit 1; fi
echo "test-cli: all passed"
