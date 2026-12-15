#!/usr/bin/env bash
# Remove this fips-dns server, in the order that keeps your devices online.
#
#   rm -f uninstall.sh && curl -fsSLO https://raw.githubusercontent.com/btcforplebs/fips-dns/main/scripts/uninstall.sh && bash uninstall.sh
#
# Run it where you ran install.sh (it looks for ./fips-dns), or as
# `bash scripts/uninstall.sh` inside the fips-dns folder. In order:
#
#   1. Whole-house DNS off (scripts/dns-lan.sh), with a reminder to change
#      the router back.
#   2. This node's ID and mesh address, printed so you can turn the DNS
#      setting off in the FIPS app on each device that uses this server.
#      Each device owns its own DNS setting; nothing here can change it, and
#      a device still pointed at a server that is gone fails closed.
#   3. `docker compose down -v --rmi all`: containers, Pi-hole data, images.
#   4. The fips-dns folder, including this node's key and the allow list.
#
# It says what it will do and asks once before changing anything.
#   --yes  don't ask (for scripted runs)
#   FIPS_DNS_DIR  the folder to remove, when it isn't found by itself
set -euo pipefail

die() { printf '%s\n' "$*" >&2; exit 1; }

yes=0
for arg in "$@"; do
  case "$arg" in
    --yes|-y) yes=1 ;;
    *) die "Unknown option: $arg (the only option is --yes)" ;;
  esac
done

here=$(cd "$(dirname "$0")" && pwd)
if [[ -n "${FIPS_DNS_DIR:-}" ]]; then dir=$FIPS_DNS_DIR
elif [[ -f "$here/../docker-compose.yml" && "$(basename "$here")" == scripts ]]; then dir="$here/.."
elif [[ -f fips-dns/docker-compose.yml ]]; then dir=fips-dns
else die "No fips-dns folder here. Run this where you ran install.sh, or set FIPS_DNS_DIR=/path/to/fips-dns."
fi
dir=$(cd "$dir" && pwd)
grep -q '^name: fips-dns$' "$dir/docker-compose.yml" 2>/dev/null \
  || die "$dir isn't a fips-dns folder (no fips-dns docker-compose.yml), so nothing was changed."
cd "$dir"

command -v docker >/dev/null 2>&1 || die "Docker isn't installed or isn't on PATH, so the server can't be stopped from here."

env_value() { [[ -f .env ]] && grep "^$1=" .env | tail -n1 | cut -d= -f2- || true; }

# This node's identity, read from the key file the daemon wrote (fips.pub
# holds only the public npub), and the devices that use it.
node_npub=$(tr -d ' \n' < cfg/fips/fips.pub 2>/dev/null || true)
devices=$(grep -cE '^[[:space:]]*npub1' cfg/allow.list 2>/dev/null || true)
dns_lan=0
env_value COMPOSE_PROFILES | tr ',' '\n' | grep -qx dns-lan && dns_lan=1

echo
echo "This removes the fips-dns server in $dir."
echo
if [[ "${devices:-0}" -gt 0 ]]; then
  echo "- ${devices} device(s) are allowed to use it. Before you go ahead, turn the DNS"
  echo "  setting off in the FIPS app on each of them (or point it at another server),"
  echo "  or they can't open websites once this server is gone."
fi
if [[ "$dns_lan" == 1 ]]; then
  echo "- Turn whole-house DNS off. Change your router's DNS setting back first, or every"
  echo "  device on your Wi-Fi loses DNS when the server goes."
fi
echo "- Stop the server and delete its data and images (docker compose down -v --rmi all):"
echo "  the Pi-hole settings and block lists. This can't be undone."
echo "- Delete the folder $dir, with this node's key${node_npub:+ ($node_npub)} and the allow"
echo "  list. A new install makes a new key, so devices would need the new one."
echo

if [[ "$yes" != 1 ]]; then
  [[ -t 0 ]] || die "No terminal to ask on. Run it again with --yes to go ahead."
  printf 'Go ahead? [y/N] '
  read -r answer || answer=n
  case "$answer" in [Yy]*) ;; *) echo "Nothing was changed."; exit 0 ;; esac
fi

if [[ "$dns_lan" == 1 ]]; then
  bash scripts/dns-lan.sh off --no-restart >/dev/null
  echo "Whole-house DNS is off. Remember: your router's DNS setting must not point at this server."
fi

# On Linux the daemon and the hub write cfg/ as root (the node key, the allow
# list and its firewall drop-in), so a plain rm -rf as this user would stop
# halfway. Clear those from inside a container first, while the image exists.
echo "Removing this node's key, allow list and reset backups..."
docker compose run --rm --no-deps -T -v "$dir/cfg:/fips-dns-cfg" --entrypoint sh fips \
  -c 'rm -rf /fips-dns-cfg/allow.list /fips-dns-cfg/fips/fips.key /fips-dns-cfg/fips/fips.pub /fips-dns-cfg/fips/fips.d /fips-dns-cfg/fips/restart.request /fips-dns-cfg/backups' >/dev/null 2>&1 || true

echo "Stopping the server and deleting its data and images..."
docker compose --profile dns-lan --profile docs down -v --rmi all --remove-orphans

cd /
rm -rf "$dir" 2>/dev/null || die "Couldn't delete every file in $dir (some belong to another user).
Delete the rest with:  sudo rm -rf \"$dir\""
echo "Deleted $dir."

echo
if [[ -n "$node_npub" ]]; then
  echo "This server's FIPS ID was $node_npub."
  echo "In the FIPS app on each device that used it, remove it as a peer and turn its DNS setting off."
  echo
fi
echo "Done. Docker itself is still installed; remove it too if nothing else uses it."
echo "install.sh and uninstall.sh, if you downloaded them, can be deleted too."
