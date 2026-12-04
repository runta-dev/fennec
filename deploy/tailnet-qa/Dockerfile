FROM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl openssh-server openssh-client netcat-openbsd iproute2 iptables \
    && mkdir -p /qa-bin \
    && curl -fsSL https://pkgs.tailscale.com/stable/tailscale_1.104.7_amd64.tgz -o /tmp/tailscale.tgz \
    && echo 'e56693ff74a64f2591b7e819c280635a100aae1ddfb0ef058fcd052b7cd8d16c  /tmp/tailscale.tgz' | sha256sum -c - \
    && tar -xzf /tmp/tailscale.tgz --strip-components=1 -C /qa-bin \
    && rm -rf /tmp/tailscale.tgz /var/lib/apt/lists/* \
    && rm -f /etc/ssh/ssh_host_*
