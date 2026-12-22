#!/usr/bin/env bash
# Unbound heals itself, checked on a running stack (CI and throwaway stacks
# only: it breaks Unbound and the network on purpose). Run from the repo root
# against a stack that is up (docker compose up -d).
#
#   bash scripts/test-unbound-selfheal.sh
#   UNBOUND=<container> NETNS=<container> bash scripts/test-unbound-selfheal.sh
#
# 1. Unbound stuck while the root servers answer: a zone refusing every .com
#    name, added at runtime, which only a restart clears. Its health check
#    must restart it by itself, nobody typing a command, and say why in its log.
# 2. The same through `healthcheck.sh --now` (what scripts/dns-check.sh runs):
#    restarts on the spot.
# 3. The network cannot reach the roots (port 53 out rejected in the shared
#    namespace): the check says it is the network and never restarts Unbound,
#    which answers again by itself once port 53 is back.
# 4. The health check leaves no zombie processes. They used to pile up under
#    Unbound until the container hit its process limit and the check could
#    not start at all.
set -uo pipefail
cd "$(dirname "$0")/.."
UNBOUND=${UNBOUND:-fips-dns-unbound}
NETNS=${NETNS:-fips-dns-netns}
fail=0
ok() { printf 'ok    %s\n' "$1"; }
bad() { printf 'FAIL  %s\n' "$1"; fail=1; }

restarts() { docker inspect -f '{{.RestartCount}}' "$UNBOUND"; }
health() { docker inspect -f '{{.State.Health.Status}}' "$UNBOUND"; }
# rcode for a name nobody has asked for, from Unbound itself.
fresh() {
  docker exec "$UNBOUND" sh -c 'drill -p 5335 @127.0.0.1 "hc-$(od -An -N8 -tx1 /dev/urandom | tr -d " \n").com" A' 2>/dev/null |
    grep -m1 -o 'rcode: [A-Z]*' | cut -d' ' -f2
}
# wait_for <seconds> <command...>: until the command succeeds.
wait_for() {
  local end=$((SECONDS + $1)); shift
  until "$@"; do (( SECONDS < end )) || return 1; sleep 3; done
}
answers() { local r; r=$(fresh); [[ "$r" == NXDOMAIN || "$r" == NOERROR ]]; }
healthy() { [[ "$(health)" == healthy ]]; }
restarted_since() { [[ "$(restarts)" -gt "$1" ]] && answers; }
# The health check only heals once Unbound has run a minute.
settle() {
  wait_for 240 healthy || { bad "Unbound is not healthy to begin with ($(health))"; docker logs --tail 40 "$UNBOUND"; exit 1; }
  local started; started=$(docker inspect -f '{{.State.StartedAt}}' "$UNBOUND")
  local ts; ts=$(date -d "$started" +%s 2>/dev/null) || ts=$(date +%s) # BSD date: just wait
  local age=$(( $(date +%s) - ts ))
  (( age >= 65 )) || sleep $((65 - age))
}
cut_port53() {
  docker exec -i "$NETNS" nft -f - <<'EOF'
table inet selfheal_test {
  chain out {
    type filter hook output priority 0; policy accept;
    udp dport 53 ip daddr != 127.0.0.0/8 reject
    tcp dport 53 ip daddr != 127.0.0.0/8 reject
  }
}
EOF
}
restore_port53() { docker exec "$NETNS" nft delete table inet selfheal_test 2>/dev/null || true; }
trap restore_port53 EXIT

settle
before=$(restarts)
docker exec "$UNBOUND" unbound-control local_zone com refuse >/dev/null
if [[ "$(fresh)" == REFUSED ]]; then ok "1: Unbound made stuck (every .com name REFUSED)"; else bad "1: could not make Unbound stuck"; fi
t0=$SECONDS
if wait_for 120 restarted_since "$before"; then
  ok "1: restarted itself and answers again, $((SECONDS - t0)) s after it got stuck, no command typed"
else
  bad "1: still stuck after 120 s (restarts $(restarts), health $(health), $(fresh))"
  docker inspect -f '{{range .State.Health.Log}}{{.Output}}{{end}}' "$UNBOUND" | tail -n 4
fi
# (Not `docker logs | grep -q`: under pipefail, grep quitting early fails it.)
log=$(docker logs "$UNBOUND" 2>&1)
if grep -q 'self-heal: Unbound still fails.*restarting it' <<<"$log"; then
  ok "1: its log says why it restarted"
else
  bad "1: no self-heal line in its log"
fi

settle
before=$(restarts)
docker exec "$UNBOUND" unbound-control local_zone com refuse >/dev/null
out=$(docker exec "$UNBOUND" /usr/local/bin/healthcheck.sh --now 2>&1)
if [[ "$out" == *"restarting it"* ]] && wait_for 60 restarted_since "$before"; then
  ok "2: healthcheck.sh --now restarted a stuck Unbound on the spot"
else
  bad "2: --now did not restart it: $out"
fi

settle
before=$(restarts)
cut_port53 || bad "3: could not cut port 53 in $NETNS"
if docker exec "$NETNS" nft list table inet selfheal_test >/dev/null 2>&1 && ! answers; then
  ok "3: port 53 to the internet cut, Unbound fails"
else
  bad "3: the cut did not take (Unbound still answers, or no table)"
fi
sleep 75
out=$(docker inspect -f '{{range .State.Health.Log}}{{.Output}}{{end}}' "$UNBOUND")
if [[ "$out" == *"do not answer from this network"* ]]; then
  ok "3: with port 53 cut, the check blames the network"
else
  bad "3: the check did not blame the network: $(echo "$out" | tail -n 2)"
fi
if [[ "$(restarts)" == "$before" ]]; then
  ok "3: and never restarted Unbound (cached answers kept)"
else
  bad "3: Unbound restarted although the network was at fault"
fi
restore_port53
t0=$SECONDS
if wait_for 60 answers && [[ "$(restarts)" == "$before" ]]; then
  ok "3: answers again $((SECONDS - t0)) s after port 53 came back, no restart"
else
  bad "3: not answering 60 s after port 53 came back ($(fresh), restarts $(restarts))"
fi

for _ in 1 2 3; do docker exec "$UNBOUND" /usr/local/bin/healthcheck.sh >/dev/null 2>&1; done
sleep 8 # past the check's own 6 s timeout, whose watcher is what lingers
if z=$(docker exec "$UNBOUND" sh -c 'cat /proc/[0-9]*/stat 2>/dev/null | grep -c ") Z "; :') && [[ "$z" == 0 ]]; then
  ok "4: no zombie processes after its health checks"
else
  bad "4: ${z:-?} zombie processes in the container"
fi

exit "$fail"
