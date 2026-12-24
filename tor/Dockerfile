# Tor for `.onion` sites, off until someone turns it on (entrypoint.sh).
# Alpine's own tor package, for arm64 and amd64, on the same base as unbound/.
FROM alpine:3.22.6@sha256:5291449c3df73caf6ed85e649dec1b9e818b39a5d8c871e97afc13e9cd5e8fa8

RUN apk add --no-cache tor=0.4.9.18-r0 \
 && mkdir -p /etc/fips-dns-tor /run/fips-dns-tor

COPY --chmod=0755 entrypoint.sh healthcheck.sh /usr/local/bin/

ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
