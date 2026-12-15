#!/usr/bin/env bash
# Put a Nostr login in front of the hub and Pi-hole's admin page (gate/).
#
#   sudo bash scripts/install-gate.sh <fips-dns-gate binary> <lan-ip:port> <owner npub|hex> [iface]
#   sudo bash scripts/install-gate.sh --uninstall
#
# Build the binary anywhere with Go, e.g. for a Raspberry Pi:
#   (cd gate && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags='-s -w' -o fips-dns-gate .)
#
# It installs /usr/local/bin/fips-dns-gate, /etc/fips-dns-gate/{gate.env,gate.nft}
# and fips-dns-gate.service, then checks the gate answers on the LAN address
# and nowhere else. It never changes the hub, Pi-hole (its password stays on),
# Docker, SSH or any other firewall table. Uninstall removes all of the above,
# including the nft table.
set -euo pipefail
cd "$(dirname "$0")/.."

die() { printf 'install-gate: %s\n' "$*" >&2; exit 1; }
[[ $EUID -eq 0 ]] || die "run with sudo"

UNIT=/etc/systemd/system/fips-dns-gate.service
CONF=/etc/fips-dns-gate
BIN=/usr/local/bin/fips-dns-gate

if [[ ${1:-} == --uninstall ]]; then
  systemctl disable --now fips-dns-gate.service 2>/dev/null || true
  rm -f "$UNIT" "$BIN"
  rm -rf "$CONF"
  nft delete table inet fips_dns_gate 2>/dev/null || true
  systemctl daemon-reload
  echo "gate removed"
  exit 0
fi

[[ $# -ge 3 ]] || die "usage: $0 <binary> <lan-ip:port> <owner npub|hex> [iface]"
bin=$1 listen=$2 owner=$3
iface=${4:-$(ip -o -4 addr show | awk -v a="${listen%:*}" '$4 ~ "^"a"/" {print $2; exit}')}
port=${listen##*:}
[[ -x $bin ]] || die "$bin is not an executable"
[[ -n $iface ]] || die "no interface carries ${listen%:*}; name it as the 4th argument"
[[ $iface != fips0 ]] || die "the gate never listens on the mesh"
[[ $port =~ ^[0-9]+$ ]] || die "bad port in $listen"

GATE_LISTEN=$listen GATE_OWNER=$owner "$bin" check || die "config refused"

install -m 0755 "$bin" "$BIN"
install -d -m 0755 "$CONF"
umask 022
printf 'GATE_LISTEN=%s\nGATE_OWNER=%s\n' "$listen" "$owner" > "$CONF/gate.env"
sed -e "s/@PORT@/$port/g" -e "s/@IFACE@/$iface/g" host/fips-dns-gate.nft.in > "$CONF/gate.nft"
nft -c -f "$CONF/gate.nft" || die "nft rejected the firewall file"
install -m 0644 host/fips-dns-gate.service "$UNIT"
systemctl daemon-reload
systemctl enable fips-dns-gate.service >/dev/null
systemctl restart fips-dns-gate.service

for _ in $(seq 1 20); do
  curl -fsS -o /dev/null "http://$listen/_gate/healthz" && break
  sleep 0.5
done
curl -fsS -o /dev/null "http://$listen/_gate/healthz" || die "gate not answering on $listen (journalctl -u fips-dns-gate)"
grep -vxq "$listen" < <(ss -Htln "sport = :$port" | awk '{print $4}') && die "something listens on :$port besides $listen"
nft list table inet fips_dns_gate >/dev/null || die "firewall table missing"
echo "gate live: http://$listen/ (owner $owner, iface $iface)"
