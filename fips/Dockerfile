# Stock FIPS (github.com/jmcorgan/fips), built from one pinned commit with no
# source changes. The same image runs two services: `netns`, which owns the
# network namespace and the firewall table (netns.sh), and `fips`, the daemon.
ARG BUILDER_IMAGE=rust:1.94-slim-trixie@sha256:cf09adf8c3ebaba10779e5c23ff7fe4df4cccdab8a91f199b0c142c53fef3e1a
ARG RUNTIME_IMAGE=debian:trixie-20261104-slim@sha256:a72b4433de1cf7d6bae0c4cee74d0547f58601a643b3375f070c51600d63b6b2
# Declared before the first FROM so every stage that reads it shares one
# default. Each stage re-declares it bare to read it.
ARG FIPS_COMMIT=adff28a104951e4aa68809ae07cf960a15831183

FROM alpine/git:v2.54.0@sha256:6a1fdb962814ca11508ca8d1bab94375b5b7ac4e4a9a40981c29fc32c02f095d AS source
ARG FIPS_REPO=https://github.com/jmcorgan/fips.git
ARG FIPS_COMMIT
WORKDIR /src
# Fetch exactly one commit by SHA, then prove that is what was checked out.
# A branch name would let two installs build different code. The SHA check is
# load-bearing: `docker build --build-arg` bypasses compose and check-pins.sh.
RUN set -e; \
    if ! printf '%s' "${FIPS_COMMIT}" | grep -Eqx '[0-9a-f]{40}'; then \
      echo "FIPS_COMMIT must be a full 40-char commit SHA, got '${FIPS_COMMIT}'" >&2; exit 1; \
    fi; \
    git init -q fips; \
    cd fips; \
    git fetch -q --depth 1 "${FIPS_REPO}" "${FIPS_COMMIT}"; \
    git checkout -q FETCH_HEAD; \
    test "$(git rev-parse HEAD)" = "${FIPS_COMMIT}"

FROM ${BUILDER_IMAGE} AS builder
RUN apt-get update \
    && apt-get install -y --no-install-recommends pkg-config libdbus-1-dev \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /build
COPY --from=source /src/fips ./
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    --mount=type=cache,target=/build/target \
    cargo build --release --locked --bin fips --bin fipsctl \
    && cp target/release/fips target/release/fipsctl /tmp/

FROM ${RUNTIME_IMAGE} AS runtime
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        iproute2 iputils-ping dnsutils nftables libdbus-1-3 libnftnl11 libmnl0 ca-certificates procps \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir -p /run/fips /etc/fips/fips.d /usr/share/fips-dns
COPY --from=builder /tmp/fips /tmp/fipsctl /usr/local/bin/
# Upstream's default-deny firewall for fips0, exactly as the pinned commit
# ships it. It includes /etc/fips/fips.d/*.nft, where allow-apply.sh writes
# the allow list (dns-allow.nft).
COPY --from=source /src/fips/packaging/common/fips.nft /usr/share/fips-dns/fips.nft
COPY --chmod=0755 netns.sh /usr/local/bin/fips-dns-netns
COPY --chmod=0755 allow-apply.sh /usr/local/bin/fips-dns-allow-apply
