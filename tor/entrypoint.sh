#!/bin/sh
# Runs Tor while the Tor switch is on, for the devices on the allow list to
# open `.onion` sites. This container is always up and does nothing while the
# switch is off: no Tor process and no open port.
#
# The switch is one word, on or off, in cfg/tor/switch. The dashboard,
# `fips-dns tor on|off` and the installer write it. No file means off, and so
# does anything that isn't "on".
#
# What a device gets: a SOCKS port, 9051, on this server's mesh address only.
#   - OnionTrafficOnly: Tor refuses every site that isn't a .onion, so this
#     server is never a way out to the normal internet.
#   - Who may reach it is the firewall's job, like DNS (fips/allow-apply.sh):
#     only the devices on the allow list, and only while the switch is on.
#
# What it says about itself goes in cfg/tor/status, one line, "state<TAB>
# detail", for the dashboard and the CLI:
#   off | waiting (no mesh address yet) | starting | on | error | down
# It is rewritten when it changes and once a minute, so an old file means this
# container isn't running.
#
# Nothing here is in DNS's path: Pi-hole and Unbound don't know it exists.
set -u

DIR=${FIPS_DNS_TOR_DIR:-/etc/fips-dns-tor}
RUN=/run/fips-dns-tor
IFACE=fips0
PORT=9051
pid="" addr="" last="" written=0 retry_at=0

now() { date +%s; }
log() { echo "$(date -u +%FT%TZ) tor-switch: $*"; }

status() { # state detail
  line=$(printf '%s\t%s' "$1" "$2")
  t=$(now)
  [ "$line" = "$last" ] && [ $((t - written)) -lt 60 ] && return 0
  [ "$line" = "$last" ] || log "$1: $2"
  if printf '%s\n' "$line" > "$DIR/.status.tmp" && chmod 0644 "$DIR/.status.tmp" &&
     mv -f "$DIR/.status.tmp" "$DIR/status"; then
    last=$line written=$t
  fi
}

wanted() { [ "$(head -c 16 "$DIR/switch" 2>/dev/null | tr -d ' \t\r\n')" = on ]; }
alive() { [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; }
mesh_addr() {
  ip -6 -o addr show dev "$IFACE" scope global 2>/dev/null |
    sed -n 's|.* inet6 \(fd[0-9a-f:]*\)/.*|\1|p' | head -n 1
}
listening() { netstat -ltn 2>/dev/null | grep -qF "$addr:$PORT "; }
boot() { sed -n 's/.*Bootstrapped \([0-9]*\)%.*/\1/p' "$RUN/notice.log" 2>/dev/null | tail -n 1; }

stop_tor() {
  if alive; then
    kill -TERM "$pid" 2>/dev/null
    i=0
    while alive && [ $i -lt 10 ]; do sleep 1; i=$((i + 1)); done
    alive && kill -KILL "$pid" 2>/dev/null
  fi
  [ -n "$pid" ] && wait "$pid" 2>/dev/null
  pid="" addr=""
}

start_tor() { # address
  addr=$1
  : > "$RUN/notice.log"
  chown tor "$RUN/notice.log"
  cat > "$RUN/torrc" <<TORRC
User tor
DataDirectory /var/lib/tor
ClientOnly 1
AvoidDiskWrites 1
SocksPort [$addr]:$PORT OnionTrafficOnly IsolateClientAddr IsolateDestAddr
SocksPolicy accept6 fd00::/8
SocksPolicy reject *
SafeSocks 1
Log notice stdout
Log notice file $RUN/notice.log
TORRC
  # Nothing but this file: no defaults file, no /etc/tor/torrc.
  tor --defaults-torrc /dev/null -f "$RUN/torrc" &
  pid=$!
}

trap 'stop_tor; status down "the tor container was stopped"; exit 0' TERM INT
mkdir -p "$RUN"
chown tor /var/lib/tor && chmod 0700 /var/lib/tor

while :; do
  if ! wanted; then
    stop_tor
    retry_at=0
    status off "no Tor process, port $PORT closed"
  else
    a=$(mesh_addr)
    # A new address (a new node key) needs a new listener. No address at all
    # is the FIPS daemon restarting: the listener outlives that.
    [ -n "$pid" ] && [ -n "$a" ] && [ "$a" != "$addr" ] && stop_tor
    if [ -n "$pid" ] && ! alive; then
      stop_tor
      retry_at=$(($(now) + 15))
      status error "Tor stopped; trying again. See: docker compose logs tor"
    elif [ -z "$pid" ] && [ "$(now)" -ge "$retry_at" ]; then
      if [ -n "$a" ]; then
        start_tor "$a"
        status starting "connecting to the Tor network"
      else
        status waiting "for the FIPS node's mesh address"
      fi
    elif [ -n "$pid" ]; then
      if [ "$(boot)" = 100 ] && listening; then
        status on "[$addr]:$PORT"
      else
        status starting "connecting to the Tor network ($(boot)%)"
      fi
    else
      status error "Tor stopped; trying again. See: docker compose logs tor"
    fi
  fi
  sleep 2 &
  wait $!
done
