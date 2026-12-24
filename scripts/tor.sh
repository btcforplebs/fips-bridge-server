#!/usr/bin/env bash
# Turn Tor on or off for the devices on the allow list. Off by default.
#
#   bash scripts/tor.sh on       allowed devices can open .onion sites through
#                                this server (the FIPS Bridge app's Tor node)
#   bash scripts/tor.sh off      stop Tor and close its port; DNS is not touched
#   bash scripts/tor.sh status   the switch, and what Tor is doing
#
# --no-wait: only save the choice (the installer starts the stack itself).
#
# The choice is one word in cfg/tor/switch, the same one the dashboard's
# switch writes; the tor container and the firewall follow it within a few
# seconds. Only .onion sites work through it, on port 9051 of this server's
# mesh address. The port is never published on this computer or the internet.
set -euo pipefail
cd "$(dirname "$0")/.."

die() { printf '%s\n' "$*" >&2; exit 1; }
[[ -f .env ]] || die "No .env here. Run this from the fips-dns folder the installer made."
if grep -q '^FIPS_DNS_MODE=host$' .env; then
  die "This server runs beside its own FIPS node (host mode), which has no Tor switch. Run Tor on the host yourself if you want it."
fi

mode=${1:-}
wait=1
[[ "${2:-}" == "--no-wait" ]] && wait=0

switch() { if [[ "$(head -c 16 cfg/tor/switch 2>/dev/null | tr -d ' \t\r\n')" == on ]]; then echo on; else echo off; fi; }

save() {
  mkdir -p cfg/tor
  printf '%s\n' "$1" > cfg/tor/.switch.tmp
  chmod 0644 cfg/tor/.switch.tmp
  mv -f cfg/tor/.switch.tmp cfg/tor/switch
}

# "state<TAB>detail" as the tor container last wrote it, or "down".
state() {
  if [[ "$(docker inspect -f '{{.State.Running}}' fips-dns-tor 2>/dev/null)" == true && -f cfg/tor/status ]]; then
    cat cfg/tor/status
  else
    printf 'down\tthe tor container is not running (docker compose up -d)\n'
  fi
}

show() {
  local s; s=$(state)
  echo "Tor switch: $(switch)"
  echo "Tor:        $(cut -f1 <<<"$s"), $(cut -f2- <<<"$s")"
}

# Wait for the container to reach a state. Tor's first connection can take a
# minute or two, so not getting there in time is not a failure of the switch.
await() { # state seconds
  local i
  for ((i = 0; i < $2; i += 2)); do
    [[ "$(state | cut -f1)" == "$1" ]] && return 0
    sleep 2
  done
  return 1
}

case "$mode" in
  on)
    save on
    [[ "$wait" == 1 ]] || exit 0
    echo "Turning Tor on (the first connection can take a minute or two)..."
    if await on 120; then
      echo "Tor is on. In the FIPS Bridge app, add this server's npub under Tor node."
      echo "Only .onion sites go through it, and only for the devices you allowed."
    else
      show
      echo "The switch is on, but Tor isn't connected yet. DNS is not affected."
      echo "Look again with: bash scripts/tor.sh status   or: docker compose logs tor"
      exit 1
    fi
    ;;
  off)
    save off
    [[ "$wait" == 1 ]] || exit 0
    if await off 30; then
      echo "Tor is off and its port is closed. DNS is not affected."
    else
      show
      [[ "$(state | cut -f1)" == down ]] || exit 1
    fi
    ;;
  status) show ;;
  *) die "usage: bash scripts/tor.sh on|off|status [--no-wait]" ;;
esac
