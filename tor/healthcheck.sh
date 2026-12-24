#!/bin/sh
# Exit if this namespace is no longer the owner's (eth0 gone), so the restart
# policy rejoins the current one, like every other joiner. Otherwise healthy
# when Tor is where the switch wants it: off, or on and connected. Nothing
# depends on this being healthy, DNS least of all.
grep -q eth0 /proc/net/dev || { kill 1; exit 1; }
read -r state detail < "${FIPS_DNS_TOR_DIR:-/etc/fips-dns-tor}/status" || exit 1
echo "$state $detail"
case $state in off | on) exit 0 ;; *) exit 1 ;; esac
