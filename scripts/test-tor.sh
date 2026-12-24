#!/usr/bin/env bash
# The Tor switch, end to end over a real FIPS link and the real Tor network: a
# throwaway FIPS node (standing in for a phone) opens a .onion site through this
# stack. Run against a stack that is up and healthy. For CI and throwaway stacks
# only: it flips the Tor switch and adds and removes a device on the allow list.
#
#   bash scripts/test-tor.sh
#
# Every "refused" below has a control beside it (the mesh answers a ping, the
# same request works for an allowed device), so silence means refused, not
# broken. TEST_ONION is the site to open (default: the Tor Project's own).
set -uo pipefail
cd "$(dirname "$0")/.."
CLIENT=fips-dns-test-tor-device
CURL=curlimages/curl:8.16.0
ONION=${TEST_ONION:-2gzyxa5ihm7nsggfxnu52rck2vv4rvmdlkiu3zzui5du4xyclen53wid.onion}
fail=0
ok() { printf 'ok    %s\n' "$1"; }
bad() { printf 'FAIL  %s\n' "$1"; fail=1; }
check() { local what=$1; shift; if "$@"; then ok "$what"; else bad "$what"; fi; }
not() { ! "$@"; }

image=$(docker inspect -f '{{.Config.Image}}' fips-dns 2>/dev/null)
[[ -n "$image" ]] || { echo "the fips-dns stack is not running"; exit 2; }
server=$(docker exec fips-dns-hub /hub node 2>/dev/null)
npub=$(cut -f1 <<<"$server") addr=$(cut -f2 <<<"$server")
[[ "$npub" == npub1* && "$addr" == fd* ]] || { echo "the hub could not say this node's npub and address"; exit 2; }
docker pull -q "$CURL" >/dev/null || exit 2

work=$(mktemp -d)
cleanup() {
  docker rm -f "$CLIENT" >/dev/null 2>&1
  [[ -n "${me:-}" ]] && bash scripts/allow.sh remove "$me" >/dev/null 2>&1
  docker start fips-dns-tor >/dev/null 2>&1
  bash scripts/tor.sh off --no-wait
  docker run --rm -v "$work:/w" --entrypoint sh "$image" -c 'rm -rf /w/*' >/dev/null 2>&1
  rm -rf "$work"
}
trap cleanup EXIT
cat > "$work/fips.yaml" <<YAML
node:
  identity:
    persistent: true
tun:
  enabled: true
  name: fips0
  mtu: 1280
transports:
  udp:
    bind_addr: "0.0.0.0:2121"
peers:
  - npub: "$npub"
    alias: "fips-dns"
    addresses:
      - transport: udp
        addr: "10.232.53.10:2121"
    connect_policy: auto_connect
YAML
docker run -d --name "$CLIENT" --network fips-dns-net --cap-add NET_ADMIN --cap-add NET_RAW \
  --device /dev/net/tun --sysctl net.ipv6.conf.all.disable_ipv6=0 \
  -v "$work:/etc/fips" "$image" fips --config /etc/fips/fips.yaml >/dev/null || exit 2

pings() { docker exec "$CLIENT" ping -6 -c1 -W2 "$addr" >/dev/null 2>&1; }
for _ in $(seq 1 60); do pings && break; sleep 1; done
me=$(docker exec "$CLIENT" cat /etc/fips/fips.pub 2>/dev/null | tr -d ' \n')
check "test device reaches the server over FIPS" pings || exit 1
[[ "$me" == npub1* ]] || { bad "the test device has no key"; exit 1; }

# From the device: fetch a URL through the server's Tor port, print the code.
fetch() { # url seconds
  docker run --rm --network "container:$CLIENT" "$CURL" -s -o /dev/null -w '%{http_code}' \
    --max-time "$2" --socks5-hostname "[$addr]:9051" "$1" 2>/dev/null
}
opens() { local i; for i in 1 2 3; do [[ "$(fetch "$1" 40)" == [23]* ]] && return 0; done; return 1; }
connects() { docker exec "$CLIENT" timeout 4 bash -c "exec 3<>/dev/tcp/$1/9051" 2>/dev/null; }
listening() { docker exec fips-dns-netns ss -lnt | awk '{ print $4 }' | grep -qE ':9051$'; }
dns() { docker exec "$CLIENT" dig +short +time=3 +tries=3 "@$addr" example.com A | grep -qE '^[0-9.]+$'; }
allow() { bash scripts/allow.sh add "$me" tor-test >/dev/null; sleep 4; }
remove() { bash scripts/allow.sh remove "$me" >/dev/null; sleep 4; }
# Opens a .onion stream, waits (while the caller changes something), then asks
# for the page on that same open connection. Prints "open", then the answer.
hold() { # seconds to wait
  docker exec "$CLIENT" timeout 120 bash -c '
    exec 3<>"/dev/tcp/$1/9051" || exit 1
    printf "\005\001\000" >&3; head -c 2 <&3 >/dev/null
    { printf "\005\001\000\003\076"; printf %s "$2"; printf "\000\120"; } >&3
    r=$(head -c 10 <&3 | od -An -tx1 | tr -d " \n"); [ "${r#0500}" != "$r" ] || { echo "socks $r"; exit 1; }
    echo open; sleep "$3"
    printf "GET / HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n" "$2" >&3 || exit 1
    timeout 20 head -n 1 <&3' _ "$addr" "$ONION" "$1" 2>/dev/null
}

echo "== off (the default)"
bash scripts/tor.sh off >/dev/null; allow
check "off: nothing listens on 9051" not listening
check "off: an allowed device can't connect to it" not connects "$addr"
check "off: DNS answers the allowed device" dns
remove

echo "== on"
check "tor.sh on: Tor connects" bash scripts/tor.sh on
check "on: listens on the mesh address only" test "$(docker exec fips-dns-netns ss -lnt | awk '$4 ~ /:9051$/ { print $4 }')" = "[$addr]:9051"
check "on: port 9051 is not published on this computer" not grep -q 9051 <<<"$(docker port fips-dns-netns)"
check "on: closed on the server's own network address" not connects 10.232.53.10
check "on: the unlisted device still pings the server (control)" pings
check "on: the unlisted device can't connect" not connects "$addr"
allow
check "on: the allowed device connects" connects "$addr"
check "on: the allowed device opens $ONION" opens "http://$ONION/"
check "on: a normal site by name is refused" test "$(fetch http://example.com/ 20)" = 000
check "on: a normal site over https is refused" test "$(fetch https://check.torproject.org/ 20)" = 000
check "on: a normal site by address is refused" test "$(fetch http://1.1.1.1/ 20)" = 000
check "on: and the onion still opens after that (control)" opens "http://$ONION/"

echo "== removing a device"
got=""
for _ in 1 2 3; do got=$(hold 8); [[ "$got" == *HTTP/1* ]] && break; done
check "an open connection answers after 8 idle seconds (control)" grep -q '^HTTP/1' <<<"$got"
held=""
for _ in 1 2 3; do
  hold 12 > "$work/held" & h=$!
  for _ in $(seq 1 40); do grep -q open "$work/held" && break; sleep 1; done
  grep -q open "$work/held" && { remove; wait $h; held=$(cat "$work/held"); break; }
  wait $h
done
check "removed: its open connection is cut" test "$held" = open
check "removed: it can't connect again" not connects "$addr"
check "removed: no DNS either" not dns

echo "== DNS without Tor"
allow
docker stop -t 3 fips-dns-tor >/dev/null
check "tor container stopped: DNS still answers" dns
docker start fips-dns-tor >/dev/null
check "started again: Tor comes back by itself" bash scripts/tor.sh on
docker exec fips-dns-tor sh -c 'kill -9 $(pidof tor)'; sleep 3
check "Tor killed: DNS still answers" dns
for _ in $(seq 1 45); do [[ "$(cut -f1 cfg/tor/status)" == on ]] && listening && break; sleep 1; done
check "Tor killed: it is started again" opens "http://$ONION/"

echo "== off again"
check "tor.sh off" bash scripts/tor.sh off
sleep 3
check "off: nothing listens on 9051" not listening
check "off: no Tor process" not docker exec fips-dns-tor pidof tor
check "off: the firewall has no rule for it" not grep -q 'dport 9051' <<<"$(docker exec fips-dns-netns nft list table inet fips)"
check "off: the allowed device can't connect" not connects "$addr"
check "off: DNS still answers" dns
exit "$fail"
