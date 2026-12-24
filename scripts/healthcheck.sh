#!/usr/bin/env bash
# Acceptance checks for a *running* FIPS Bridge Server (the fips-dns stack).
#
# Answers the question "is this thing actually doing what it claims?" rather
# than "are the containers up?". Every check here corresponds to a promise the
# stack makes: recursion instead of forwarding, real DNSSEC validation, real
# filtering, a resolver reachable only over the mesh and only by allowed devices,
# admin pages reachable only from this computer.
#
#   bash scripts/healthcheck.sh              # read-only, safe any time
#   bash scripts/healthcheck.sh --disruptive # also runs the leak test, which
#                                            # briefly stops Unbound
#
# Exits non-zero if any check fails, so it can gate a release or run in CI.
set -uo pipefail

DISRUPTIVE=0
[[ "${1:-}" == "--disruptive" ]] && DISRUPTIVE=1

cd "$(dirname "$0")/.."
NETNS=fips-dns-netns
FIPS=fips-dns
PIHOLE=fips-dns-pihole
UNBOUND=fips-dns-unbound
HUB=fips-dns-hub
# Unbound listens on loopback port 5335 inside the shared namespace.
UNBOUND_IP=127.0.0.1

PASS=0
FAIL=0
SKIP=0

ok()   { printf '  \033[32mPASS\033[0m  %s\n' "$1"; PASS=$((PASS + 1)); }
bad()  { printf '  \033[31mFAIL\033[0m  %s\n' "$1"; [[ -n "${2:-}" ]] && printf '        %s\n' "$2"; FAIL=$((FAIL + 1)); }
skip() { printf '  \033[33mSKIP\033[0m  %s\n' "$1"; SKIP=$((SKIP + 1)); }
head_() { printf '\n\033[1m%s\033[0m\n' "$1"; }

# Query helper: runs dig inside the namespace owner, whose network namespace
# Pi-hole, Unbound and the FIPS daemon share, so "the mesh address" means the
# same thing here as it does to a device. Asking 127.0.0.1 means Unbound
# (port 5335); any other address means Pi-hole on port 53.
dig_() {
  local a port=53
  for a in "$@"; do [[ "$a" == "@$UNBOUND_IP" ]] && port=5335; done
  docker exec "$NETNS" dig -p "$port" "$@" 2>/dev/null
}

# Runs a command with a deadline, so a stuck `docker exec` fails the check
# instead of hanging it. macOS has no coreutils `timeout`; perl's alarm does
# the same job there. Neither present means the command cannot run, which the
# caller reports as a failure.
with_timeout() {
  local secs=$1; shift
  if command -v timeout >/dev/null 2>&1; then
    timeout "$secs" "$@"
  else
    perl -e 'alarm shift; exec @ARGV' "$secs" "$@"
  fi
}

# Recursing from the root on a cold cache can take longer than dig's default
# timeout, so a freshly restarted Unbound will fail a single-shot query even
# though it is perfectly healthy. Retry before calling it a failure.
resolves_() {
  local server=$1 name=$2
  for _ in 1 2 3 4 5; do
    dig_ +short +time=5 +tries=1 "@$server" "$name" A | grep -qE '^[0-9]+\.' && return 0
    sleep 2
  done
  return 1
}

# A fixed name proves nothing about recursion: with serve-expired on, Unbound
# keeps handing out expired answers for up to an hour after it loses the root
# servers, so example.com stays green while every new lookup fails. A random
# label under .com has never been cached, so it needs a real round trip to the
# .com servers (NSEC3-signed, so no answer can be synthesized locally either).
# NXDOMAIN or NOERROR passes; SERVFAIL or a timeout fails. Same idea as
# unbound/healthcheck.sh, with a fresh label on each retry.
fresh_() {
  local server=$1 label
  for _ in 1 2 3; do
    label=$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')
    dig_ +time=5 +tries=1 "@$server" "hc-$label.com" A | grep -qE 'status: (NXDOMAIN|NOERROR)' && return 0
    sleep 2
  done
  return 1
}

head_ "Containers"
# Running is not enough: a container whose own health check has gone red is
# still "running". A container that is down skips the behavioural checks
# below; one that is up but not healthy fails here and the checks below still
# run, to say why.
# A container that has not run its first health check yet ("starting", as
# right after an install or a restart) gets up to HEALTH_WAIT seconds
# (default 120) before it counts.
DOWN=0
HEALTH_WAIT=${HEALTH_WAIT:-120}
[[ "$HEALTH_WAIT" =~ ^[0-9]+$ ]] || HEALTH_WAIT=120
wait_until=$((SECONDS + HEALTH_WAIT))
for c in "$NETNS" "$FIPS" "$UNBOUND" "$PIHOLE" "$HUB"; do
  while :; do
    read -r state health < <(docker inspect -f \
      '{{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$c" 2>/dev/null)
    [[ "${state:-}" == running && "$health" == starting && $SECONDS -lt $wait_until ]] || break
    sleep 3
  done
  if [[ "${state:-}" != "running" ]]; then
    bad "$c is not running" "state: ${state:-not found}. Try: docker compose up -d"
    DOWN=$((DOWN + 1))
  elif [[ "$health" == "healthy" ]]; then
    ok "$c is running and healthy"
  elif [[ "$health" == "none" ]]; then
    ok "$c is running (it has no health check)"
  else
    hint=""
    [[ "$health" == "starting" ]] && hint="it has not passed its first check yet; wait and run this again"
    bad "$c is running but its health check says: ${health:-unknown}" "$hint"
  fi
done

if [[ $DOWN -gt 0 ]]; then
  printf '\nStack is not up; skipping the behavioural checks.\n'
  exit 1
fi

head_ "Layer 1 — Unbound: recursion, not forwarding"

# The whole privacy claim. A `forward-zone` or `stub-zone` anywhere in
# Unbound's config (a base image change, a stray mount, an edit) sends every
# query to a third party while everything else still looks perfectly healthy.
# So does a `root-hints:` file: our config uses Unbound's built-in hints, and
# any other file means recursing down from someone else's roots. Recursion can
# stay genuine and still leak: `dnstap-enable`/`dnstap-ip` stream every query
# name in cleartext to a collector, and `redis-server-host` points the cache at
# another machine. Neither belongs in this config, so both are red. Unbound's
# keywords are case-insensitive, so the match is too. Read the whole config
# directory, not one name, and refuse an include: that points outside it, since
# that file would forward just the same without being read here. The include
# path itself stays case-sensitive: /ETC/UNBOUND is a different place.
# Any symlink under /etc/unbound fails outright: a symlinked directory makes an
# include look inside while the file lives anywhere. The symlink check runs
# first so the dereferencing grep -R below can never meet a loop, and -R stays
# so a loosened symlink check still cannot hide a file from the grep.
# Fails closed: stderr is kept, the inner script must exit 0, and a timeout
# bounds the exec, so a container that cannot exec, a grep that cannot read or
# an exec that hangs reports as a failure rather than as "no forwarder found".
forwarders=$(with_timeout 20 docker exec "$UNBOUND" sh -c '
  test -r /etc/unbound/unbound.conf || { echo "cannot read /etc/unbound/unbound.conf"; exit 0; }
  links=$(find /etc/unbound -type l 2>&1) || { echo "find could not read /etc/unbound: $links"; exit 0; }
  [ -z "$links" ] || { echo "symlink in /etc/unbound:" $links; exit 0; }
  grep -RhiE "^[[:space:]]*((forward|stub)-(zone|addr|host)|root-hints|dnstap-(enable|ip)|redis-server-host):" /etc/unbound/; [ $? -le 1 ] || echo "grep could not read /etc/unbound"
  grep -RhiE "^[[:space:]]*include(-toplevel)?:" /etc/unbound/ | grep -vE "[Ii][Nn][Cc][Ll][Uu][Dd][Ee](-[Tt][Oo][Pp][Ll][Ee][Vv][Ee][Ll])?:[[:space:]]*\"?/etc/unbound/"
  exit 0
  ' 2>&1)
rc=$?
if [[ $rc -ne 0 ]]; then
  bad "could not inspect Unbound's config (exit $rc — timed out or exec failed)" \
      "$(echo "$forwarders" | tr '\n' ' ')"
elif [[ -z "$forwarders" ]]; then
  ok "no forward-zone, stub-zone, root-hints, dnstap or redis cache configured (Unbound recurses from the root)"
else
  bad "Unbound config sends lookups to someone else (forwarder, foreign roots, dnstap or remote cache)" \
      "$(echo "$forwarders" | tr '\n' ' ')"
fi

# Independent confirmation: ask an authoritative nameserver which resolver is
# talking to it. Recursing means it sees this machine's own address; forwarding
# means it sees the forwarder's. Informational — the answer varies by ISP, so
# it prints rather than asserts.
egress=$(docker exec "$UNBOUND" sh -lc \
  'drill -p 5335 @127.0.0.1 o-o.myaddr.l.google.com TXT 2>/dev/null | awk "/^o-o.myaddr/ {print \$5}"' 2>/dev/null | tr -d '"')
if [[ -n "$egress" ]]; then
  printf '  \033[36mINFO\033[0m  resolver egress seen by an authoritative NS: %s\n' "$egress"
  printf '        (should be your own public IP — a Cloudflare/Google IP means forwarding)\n'
fi

if resolves_ "$UNBOUND_IP" example.com; then
  ok "Unbound resolves from the root servers"
else
  bad "Unbound did not resolve example.com"
fi

if fresh_ "$UNBOUND_IP"; then
  ok "Unbound resolves a never-seen name (a live lookup, not the cache)"
else
  # Unbound's own health check says whether the network or Unbound is at
  # fault (unbound/healthcheck.sh asks the root servers directly) and heals
  # a stuck Unbound by itself; show its latest verdict.
  verdict=$(docker inspect -f '{{range .State.Health.Log}}{{.Output}}{{"\n"}}{{end}}' "$UNBOUND" 2>/dev/null | grep -v '^$' | tail -n1)
  bad "Unbound cannot resolve a never-seen name — recursion is broken" \
      "cached names can still answer for up to an hour (serve-expired)${verdict:+; its health check: $verdict}"
fi

head_ "Layer 1 — DNSSEC validation"

if dig_ +dnssec "@$UNBOUND_IP" cloudflare.com A | grep -q 'flags:.* ad'; then
  ok "signed domain validates (ad flag set)"
else
  bad "no ad flag on a signed domain — DNSSEC validation is not working"
fi

# The negative case matters more than the positive one: a resolver that returns
# answers for deliberately-broken signatures is not validating at all.
if dig_ "@$UNBOUND_IP" dnssec-failed.org A | grep -q 'status: SERVFAIL'; then
  ok "deliberately-broken signature is rejected (SERVFAIL)"
else
  bad "dnssec-failed.org was answered — bad signatures are NOT being rejected"
fi

head_ "Layer 2 — Pi-hole: filtering and upstream chain"

# Pi-hole, Unbound and the daemon all live in the namespace owner's network
# namespace. If one of them were left in an old one (the trap the namespace
# owner exists to prevent), it would still look healthy and answer on
# loopback while DNS is dead for every device. Compare the namespaces
# directly rather than inferring it from symptoms.
owner_ns=$(docker exec "$NETNS" readlink /proc/self/ns/net 2>/dev/null)
for c in "$FIPS" "$UNBOUND" "$PIHOLE"; do
  ns=$(docker exec "$c" readlink /proc/self/ns/net 2>/dev/null)
  if [[ -n "$owner_ns" && "$ns" == "$owner_ns" ]]; then
    ok "$c shares the namespace owner's network namespace"
  else
    bad "$c is NOT in the namespace owner's network namespace — DNS is down for every device" \
        "fix: docker compose up -d --force-recreate fips unbound pihole"
  fi
done

MESH_IP=$(docker exec "$NETNS" ip -6 -o addr show dev fips0 scope global 2>/dev/null | awk '{ print $4 }' | cut -d/ -f1 | head -n1)
if [[ -z "$MESH_IP" ]]; then
  bad "no mesh address on fips0 — the FIPS daemon has not brought its tunnel up" "see: docker compose logs fips"
else
  ok "mesh address on fips0: $MESH_IP"
  if resolves_ "$MESH_IP" example.com; then
    ok "Pi-hole answers on the mesh address"
  else
    bad "Pi-hole did not answer on $MESH_IP — devices cannot resolve"
  fi
  if fresh_ "$MESH_IP"; then
    ok "a never-seen name resolves through the mesh address"
  else
    bad "a never-seen name does not resolve through $MESH_IP" \
        "Pi-hole answers, but the chain to Unbound is broken"
  fi
  blocked=$(dig_ +short "@$MESH_IP" doubleclick.net A | head -1)
  if [[ -z "$blocked" || "$blocked" == "0.0.0.0" ]]; then
    ok "known ad domain is blocked (doubleclick.net -> ${blocked:-NXDOMAIN})"
  else
    bad "doubleclick.net resolved to $blocked — filtering is not active"
  fi
  if dig_ +dnssec "@$MESH_IP" cloudflare.com A | grep -q 'flags:.* ad'; then
    ok "DNSSEC survives the full chain (device -> Pi-hole -> Unbound)"
  else
    bad "ad flag lost through Pi-hole — validation is not reaching devices"
  fi
fi

upstreams=$(docker exec "$PIHOLE" pihole-FTL --config dns.upstreams 2>/dev/null)
if [[ "$(echo "$upstreams" | tr -d '[] \n')" == "127.0.0.1#5335" ]]; then
  ok "Pi-hole's only upstream is Unbound"
else
  bad "Pi-hole has an upstream other than Unbound" "$(echo "$upstreams" | tr -d '\n ')"
fi

# With listeningMode NONE and bind-dynamic, dnsmasq binds each address of
# fips0 and eth0 one at a time. A wildcard 0.0.0.0:53 or [::]:53 would answer
# on every interface the namespace ever gets.
listeners=$(docker exec "$NETNS" sh -c "ss -lnu 2>/dev/null | awk '{ print \$4 }' | grep -E ':53\$'" 2>/dev/null)
if grep -qE '^(0\.0\.0\.0|\*|\[::\]|::):53$' <<<"$listeners"; then
  bad "Pi-hole is listening on a wildcard address — it would answer on any interface" "$(echo "$listeners" | tr '\n' ' ')"
elif [[ -n "$MESH_IP" ]] && grep -qF "$MESH_IP" <<<"$listeners"; then
  ok "port 53 is bound to fips0 and the stack's own bridge only"
else
  bad "port 53 is not bound to the mesh address" "$(echo "$listeners" | tr '\n' ' ')"
fi

head_ "Layer 3 — FIPS: the node, the firewall and the allow list"

if docker exec "$FIPS" pgrep -x fips >/dev/null 2>&1; then
  ok "the FIPS daemon is running"
else
  bad "the FIPS daemon is not running" "see: docker compose logs fips"
fi
node=$(docker exec "$HUB" /hub node 2>/dev/null | head -n1)
if [[ -n "$node" ]]; then
  ok "this node: $(cut -f1 <<<"$node")"
else
  bad "this node has no key yet (cfg/fips/fips.pub is missing)" "the daemon makes it on first start; see: docker compose logs fips"
fi

# Default-deny is the only thing between the mesh and port 53. The table must
# be loaded, scoped to fips0, and end in a drop.
table=$(docker exec "$NETNS" nft list table inet fips 2>/dev/null)
if [[ -z "$table" ]]; then
  bad "the fips firewall table is not loaded — fips0 is unfiltered" "fix: docker compose restart netns"
elif grep -q 'iifname != "fips0" return' <<<"$table" && grep -qE 'counter packets [0-9]+ bytes [0-9]+ drop' <<<"$table"; then
  ok "fips0 is default-deny (upstream fips.nft loaded)"
else
  bad "the fips firewall table is loaded but is not default-deny on fips0" "$(grep -E 'iifname|drop' <<<"$table" | tr -s ' ' | tr '\n' ' ')"
fi

allowed=$(docker exec "$HUB" /hub allow list 2>/dev/null | grep -c . || true)
in_table=$(grep -oE 'fd[0-9a-f]{2}:[0-9a-f:]+' <<<"$table" | sort -u | grep -c . || true)
if [[ "${allowed:-0}" -eq 0 ]]; then
  skip "no devices allowed yet (add one: bash scripts/allow.sh add <npub> <name>)"
elif [[ "$allowed" -eq "$in_table" ]]; then
  ok "all $allowed allowed device(s) are in the loaded firewall table"
else
  bad "the allow list has $allowed device(s) but the loaded table has $in_table" \
      "the namespace owner reloads within 2 s; if this stays, see: docker compose logs netns"
fi

head_ "Tor (.onion sites, optional)"
# Never counted among the containers above: DNS does not depend on it.
tor_listen=$(docker exec "$NETNS" sh -c "ss -lnt 2>/dev/null | awk '{ print \$4 }' | grep -E ':9051\$'" 2>/dev/null)
if [[ "$(head -c 16 cfg/tor/switch 2>/dev/null | tr -d ' \t\r\n')" != on ]]; then
  if [[ -z "$tor_listen" ]] && ! grep -q 'dport 9051' <<<"$table"; then
    ok "Tor is off: port 9051 is closed"
  else
    bad "Tor is switched off but port 9051 is still open" "it closes within a few seconds; if this stays, see: docker compose logs tor netns"
  fi
else
  # The first connection takes a while, so give it up to a minute.
  for _ in $(seq 1 20); do
    tor_state=$(cut -f1 cfg/tor/status 2>/dev/null)
    [[ "$tor_state" == on ]] && break
    sleep 3
  done
  tor_listen=$(docker exec "$NETNS" sh -c "ss -lnt 2>/dev/null | awk '{ print \$4 }' | grep -E ':9051\$'" 2>/dev/null)
  if [[ "$tor_state" != on ]]; then
    bad "Tor is switched on but not connected (${tor_state:-no status}); DNS is not affected" "see: docker compose logs tor"
  elif [[ -n "$MESH_IP" && "$tor_listen" == "[$MESH_IP]:9051" ]]; then
    ok "Tor is on, listening on the mesh address only"
  else
    bad "Tor's port is not on the mesh address alone" "$(echo "$tor_listen" | tr '\n' ' ')"
  fi
fi
if docker port "$NETNS" 2>/dev/null | grep -qE '^9051/'; then
  bad "Tor's port 9051 is published from the shared namespace"
fi

head_ "Exposure"
admin=$(docker port "$NETNS" 80/tcp 2>/dev/null)
if [[ -z "$admin" ]]; then
  bad "Pi-hole's admin page has no published port"
elif grep -qvE '^127\.0\.0\.1:' <<<"$admin"; then
  bad "Pi-hole's admin page is published beyond this computer" "$(echo "$admin" | tr '\n' ' ')"
else
  ok "Pi-hole's admin page is published to this computer only ($admin)"
fi
if docker port "$NETNS" 2>/dev/null | grep -qE '^53/'; then
  bad "port 53 is published from the shared namespace — Pi-hole would answer the home network unfiltered"
else
  ok "port 53 is not published from the shared namespace (devices reach it over FIPS)"
fi

if [[ $DISRUPTIVE -eq 1 && -n "$MESH_IP" ]]; then
  head_ "Leak test (disruptive)"

  # With the resolver dead, Pi-hole must fail rather than answer from anywhere
  # else. An answer here means queries are escaping to some other upstream --
  # the failure mode this design exists to prevent, and one that is invisible
  # in normal operation because everything still "works".
  docker stop "$UNBOUND" >/dev/null 2>&1
  sleep 2
  probe="leak-probe-$$.example.com"
  # `dig +short` prints its "communications error ... timed out" notice on
  # stdout, so emptiness is not the test — an actual A record is.
  leak=$(dig_ +short +time=3 +tries=1 "@$MESH_IP" "$probe" A | grep -E '^[0-9]+\.[0-9.]+$' | head -1)
  fresh=$(dig_ +short +time=3 +tries=1 "@$MESH_IP" wikipedia.org A | grep -E '^[0-9]+\.[0-9.]+$' | head -1)
  docker start "$UNBOUND" >/dev/null 2>&1

  if [[ -z "$leak" && -z "$fresh" ]]; then
    ok "resolver down -> no answers (fails closed, no leak to another upstream)"
  else
    bad "got answers with Unbound stopped — queries are leaking to another upstream" \
        "probe=${leak:-none} wikipedia.org=${fresh:-none}"
  fi

  printf '  waiting for Unbound to come back...\n'
  for _ in $(seq 1 20); do
    dig_ +short "@$UNBOUND_IP" example.com A | grep -qE '^[0-9]+\.' && break
    sleep 2
  done
  if resolves_ "$MESH_IP" example.com; then
    ok "resolution recovered after Unbound restarted"
  else
    bad "resolution did NOT recover — run: docker compose up -d"
  fi
else
  skip "leak test (re-run with --disruptive to include it)"
fi

head_ "Result"
printf '  %d passed, %d failed, %d skipped\n\n' "$PASS" "$FAIL" "$SKIP"
[[ $FAIL -eq 0 ]]
