#!/bin/bash
# Keeps Tart VM egress working on Jarvis (FEN-964).
#
# macOS Internet Sharing NATs the VM subnet with `-> (en0:0)`: the egress
# interface's *first* IPv4 address. When that interface also carries a
# link-local 169.254.x address (a LinkLocal network service on en0) and it
# comes up first after a reboot, every VM packet is translated to 169.254.x and
# HTTP/HTTPS times out while DNS (answered by the host) still works.
#
# This rewrites only the com.apple.internet-sharing/shared_v4 anchor so the
# translation targets the interface's DHCP address. It never touches the
# interface, Wi-Fi, network services or the main pf ruleset. Run as root by
# /Library/LaunchDaemons/dev.runta.fennec.vm-nat-guard.plist (at boot, on
# network changes and every 30 s). Idempotent; quiet when nothing changes.
set -u
ANCHOR=com.apple.internet-sharing/shared_v4
rules=$(pfctl -a "$ANCHOR" -s nat 2>/dev/null) || exit 0
nat=$(printf '%s\n' "$rules" | grep -E '^nat on [a-z0-9]+ inet from [0-9./]+ to any -> ' | head -1)
[ -n "$nat" ] || exit 0 # Internet Sharing not active: nothing to guard
iface=$(printf '%s\n' "$nat" | awk '{print $3}')
ip=$(ipconfig getifaddr "$iface" 2>/dev/null)
case "$ip" in "" | 169.254.*) exit 0 ;; esac # no usable DHCP address yet
target=$(printf '%s\n' "$nat" | sed -E 's/.* -> ([^ ]+).*/\1/')
first=$(ifconfig "$iface" 2>/dev/null | awk '$1=="inet"{print $2; exit}')
# Fine when it already targets the DHCP address, or (iface:0) resolves to it.
[ "$target" = "$ip" ] && exit 0
[ "$target" = "($iface:0)" ] && [ "$first" = "$ip" ] && exit 0
fixed=$(printf '%s\n' "$rules" | sed -E "s/^(nat on $iface inet from [0-9./]+ to any -> )[^ ]+/\1$ip/")
printf '%s\n' "$fixed" | pfctl -a "$ANCHOR" -f - 2>/dev/null
echo "$(date '+%F %T %z') vm-nat-guard: $iface NAT target $target (first inet $first) -> $ip"
