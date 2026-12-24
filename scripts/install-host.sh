#!/usr/bin/env bash
# Host mode: DNS beside a FIPS node that already runs on this machine
# (systemd fips.service with fips0), such as a cloud droplet.
#
#   bash install.sh --host-node [--full|--lite]     (the one-line installer)
#   sudo bash scripts/install-host.sh [--full|--lite]   (from the stack folder)
#
#   --full (default)  Pi-hole + Unbound: blocking and a query log.
#   --lite            Unbound alone, on the node's mesh address. No blocking.
#
# What it does, in order, and what it never does:
#   - Checks: root, docker compose, fipsctl, fips0 carrying this node's mesh
#     address, and ufw active with a deny default for incoming. Anything
#     missing stops it before a change. It refuses if a ufw rule already lets
#     anyone on the mesh reach port 53 (that would make the list pointless).
#   - Backs up /etc/ufw to /root/ufw-backup-<time>-fips-dns-host.
#   - cfg/allow.list: on a first run it adopts the ufw rules commented
#     "fips-dns allow" (a hand-made setup) as address lines, so nobody who
#     had DNS loses it. An existing list is kept as it is.
#   - Applies the list to ufw once, installs fips-dns-allow.service (which
#     keeps it applied), and links the fips-dns command into /usr/local/bin.
#   - Starts the containers (docker-compose.host.yml) and waits until they
#     are healthy, then checks nothing answers DNS outside fips0 and loopback.
#   - Never reads or changes /etc/fips/fips.yaml, never restarts fips.service,
#     never touches a ufw rule it didn't make.
set -euo pipefail
cd "$(dirname "$0")/.."
STACK=$PWD
IFACE=${FIPS_DNS_IFACE:-fips0}
UNIT_DIR=${FIPS_DNS_HOST_UNIT_DIR:-/etc/systemd/system}
BIN_DIR=${FIPS_DNS_HOST_BIN_DIR:-/usr/local/bin}
BACKUP_DIR=${FIPS_DNS_HOST_BACKUP_DIR:-/root}

die() { printf '\ninstall-host: %s\n' "$*" >&2; exit 1; }
say() { printf '%s\n' "$*"; }

profile=full
for a in "$@"; do
  case $a in
    --full) profile=full ;;
    --lite) profile=lite ;;
    --host-node) ;;
    *) die "unknown option '$a' (use --full or --lite)" ;;
  esac
done

# ---- checks: nothing changes until all pass --------------------------------
[[ $(id -u) == 0 ]] || die "run it as root (sudo): it changes ufw and installs a systemd service."
command -v docker >/dev/null && docker compose version >/dev/null 2>&1 || die "needs Docker with the compose plugin."
command -v fipsctl >/dev/null || die "no fipsctl on the PATH. Host mode is for a machine that already runs FIPS (fips.service); without one, use the normal install."
node_addr=$(fipsctl address 2>/dev/null | tr -d ' \r\n') || true
[[ $node_addr =~ ^fd[0-9a-f:]+$ ]] || die "'fipsctl address' did not print this node's mesh address."
[[ -d /sys/class/net/$IFACE ]] || die "there is no $IFACE interface. Is fips.service running?"
ip -6 addr show dev "$IFACE" | grep -Fq "inet6 $node_addr/" || die "$IFACE does not carry this node's address $node_addr."
command -v ufw >/dev/null || die "host mode needs ufw (it is the gate for who may ask). Install and enable it with a deny default for incoming first."
ufw_v=$(ufw status verbose)
grep -q '^Status: active' <<<"$ufw_v" || die "ufw is not active. Enable it (ufw default deny incoming; ufw allow 22/tcp; ufw enable) and run this again."
grep -q '^Default: deny (incoming)' <<<"$ufw_v" || die "ufw does not drop incoming by default (ufw default deny incoming)."
# A blanket rule (53 from Anywhere, on fips0 or on every interface) would let
# the whole mesh in whatever the list says.
blanket=$(ufw status | awk '$1 ~ /^53(\/(udp|tcp))?$/ && $0 ~ /ALLOW/ && $0 ~ /Anywhere/')
[[ -z "$blanket" ]] || die "a ufw rule already lets anyone reach port 53:
$blanket
Delete it (ufw status numbered; ufw delete <n>) and run this again."
if [[ $profile == full ]] && ! grep -q '^PIHOLE_PWHASH=' .env 2>/dev/null && [[ -z "${PIHOLE_PASSWORD:-}" ]] && [[ ! -t 0 ]]; then
  die "no Pi-hole password: set PIHOLE_PASSWORD in the environment, or run this at a terminal."
fi

# ---- backup ----------------------------------------------------------------
backup="$BACKUP_DIR/ufw-backup-$(date -u +%Y%m%dT%H%M%SZ)-fips-dns-host"
cp -a /etc/ufw "$backup"
say "Backed up /etc/ufw to $backup"

# ---- .env ------------------------------------------------------------------
touch .env && chmod 600 .env
set_env() { # KEY VALUE (value written as is; quote it yourself if needed)
  local tmp; tmp=$(mktemp "$STACK/.env.XXXXXX")
  grep -v "^$1=" .env > "$tmp" || true
  printf '%s=%s\n' "$1" "$2" >> "$tmp"
  chmod 600 "$tmp" && mv -f "$tmp" .env
}
set_env FIPS_DNS_MODE host
set_env COMPOSE_FILE docker-compose.host.yml
set_env COMPOSE_PROFILES "$profile"
set_env FIPS_DNS_NODE_ADDR "$node_addr"
pihole_image=$(sed -nE 's/^[[:space:]]*image:[[:space:]]*(pihole\/pihole:[^[:space:]]+).*/\1/p' docker-compose.host.yml | head -n 1)
if [[ $profile == full ]] && ! grep -q '^PIHOLE_PWHASH=' .env; then
  pw=${PIHOLE_PASSWORD:-}
  if [[ -z $pw ]]; then
    while :; do
      say "Pick a password for the Pi-hole admin page (typing is hidden):"
      read -rs pw || die "no password entered."
      say "Type it again:"; read -rs pw2 || die "no password entered."
      [[ $pw == "$pw2" && -n $pw ]] && break
      say "Those didn't match (or were empty). Try again."
    done
  fi
  # Pi-hole's own hash, made by the pinned image itself.
  hash=$(docker run --rm -e P="$pw" --entrypoint sh "$pihole_image" -c \
    'pihole-FTL --config webserver.api.password "$P" >/dev/null 2>&1; pihole-FTL --config webserver.api.pwhash' | tr -d '\r' | tail -n 1)
  [[ $hash == '$BALLOON-SHA256$'* && $hash != *"'"* ]] || die "couldn't make the Pi-hole password hash."
  set_env PIHOLE_PWHASH "'$hash'"
  unset pw pw2 hash
fi

# ---- the allow list ------------------------------------------------------------
mkdir -p cfg
if [[ ! -f cfg/allow.list ]]; then
  {
    echo "# fips-dns allow list: devices that may use this server for DNS."
    echo "# One per line: <npub> <name>, or <mesh address> <name> for a device"
    echo "# whose npub isn't known. Change it with: fips-dns allow / fips-dns remove."
    ufw status | awk -v ifc="$IFACE" '
      ($1 == "53/udp" || $1 == "53/tcp") && $2 == "on" && $3 == ifc && $4 == "ALLOW" &&
      $5 ~ /^fd[0-9a-f:]+$/ && $6 == "#" && $7 == "fips-dns" && $8 == "allow" && !seen[$5]++ {
        name = ""; for (i = 9; i <= NF; i++) name = name (name == "" ? "" : " ") $i
        print $5, (name == "" ? "(adopted from ufw)" : name) }'
  } > cfg/allow.list.new
  chmod 644 cfg/allow.list.new && mv cfg/allow.list.new cfg/allow.list
  n=$(grep -c '^fd' cfg/allow.list || true)
  say "Wrote cfg/allow.list ($n device(s) adopted from existing ufw rules)."
else
  say "Kept cfg/allow.list."
fi
chmod 644 cfg/allow.list

if [[ $profile == lite ]]; then
  sed "s/@NODE_ADDR@/$node_addr/" host/unbound-lite.conf.in > cfg/unbound-lite.conf
  grep -Eq '^[[:space:]]*interface:[[:space:]]*(::|0\.0\.0\.0|::0)[[:space:]]*$' cfg/unbound-lite.conf && die "unbound-lite.conf would listen everywhere"
fi

# ---- firewall, service, command ----------------------------------------------
export FIPS_DNS_ALLOW_LIST=$STACK/cfg/allow.list FIPS_DNS_BACKEND=ufw FIPS_DNS_IFACE=$IFACE
fips/allow-apply.sh --once --force || die "applying the allow list to ufw failed (see above). Restore with: rm -rf /etc/ufw && cp -a $backup /etc/ufw && ufw reload"
sed "s|@STACK@|$STACK|g" host/fips-dns-allow.service > "$UNIT_DIR/fips-dns-allow.service"
systemctl daemon-reload
systemctl enable --now fips-dns-allow.service >/dev/null 2>&1 || die "fips-dns-allow.service did not start (journalctl -u fips-dns-allow)."
systemctl restart fips-dns-allow.service
ln -sfn "$STACK/fips-dns" "$BIN_DIR/fips-dns"
say "Installed fips-dns-allow.service and $BIN_DIR/fips-dns."

# ---- containers --------------------------------------------------------------
if [[ $profile == full ]]; then
  docker compose --profile lite rm -sf unbound-lite >/dev/null 2>&1 || true
else
  docker compose --profile full rm -sf pihole unbound >/dev/null 2>&1 || true
fi
docker compose up -d --build
say "Waiting for the containers to report healthy..."
want=$([[ $profile == full ]] && echo "fips-dns-unbound fips-dns-pihole" || echo "fips-dns-unbound-lite")
for _ in $(seq 1 60); do
  ok=1
  for c in $want; do
    [[ $(docker inspect -f '{{.State.Health.Status}}' "$c" 2>/dev/null) == healthy ]] || ok=0
  done
  [[ $ok == 1 ]] && break
  sleep 3
done
[[ $ok == 1 ]] || die "not healthy after 3 minutes: docker compose ps; docker compose logs"

# Nothing may answer DNS outside fips0 and loopback (host network).
stray=$(ss -Hlnu 'sport = :53' | awk '{ print $4 }' | grep -v -e '^127\.' -e '^\[::1\]' -e "%$IFACE" |
  grep -vxF -f <(ip -6 -o addr show dev "$IFACE" | awk '{ sub(/\/.*/, "", $4); print "[" $4 "]:53" }') || true)
[[ -z $stray ]] || die "DNS is listening outside $IFACE: $stray"

say ""
say "FIPS Bridge Server ($profile) is up on $node_addr port 53, for the devices on the list:"
"$BIN_DIR/fips-dns" list || true
say ""
say "  fips-dns allow npub1... \"Sam's phone\"    let a device in"
say "  fips-dns remove \"Sam's phone\"            take it off"
say "  fips-dns list"
[[ $profile == full ]] && say "  Pi-hole admin: ssh -L 8053:127.0.0.1:8053 root@<this server>, then http://localhost:8053/admin"
say "  ufw backup: $backup"
