#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
export PATH="/usr/local/go/bin:$PATH"

mkdir -p /root/.local/bin /root/.local/state /root/.cargo /root/.cache/cargo-target

echo "Building cloud-disk-guard..."
(cd "$REPO_ROOT" && go build -o /root/.local/bin/cloud-disk-guard.new ./cmd/cloud-disk-guard)
mv -f /root/.local/bin/cloud-disk-guard.new /root/.local/bin/cloud-disk-guard
chmod 0755 /root/.local/bin/cloud-disk-guard

# Keep /root/.local/bin/cloud-disk-sweep as a compatible wrapper for any manual invocation.
cat >/root/.local/bin/cloud-disk-sweep <<'EOF'
#!/usr/bin/env bash
exec /root/.local/bin/cloud-disk-guard sweep --threshold=85 --log=/root/.local/state/cloud-disk-sweep.log "$@"
EOF
chmod 0755 /root/.local/bin/cloud-disk-sweep

# Configure a shared Cargo target directory on Linux cloud so per-thread worktrees
# do not create separate 4-6 GiB target/ directories.
if [ ! -f /root/.cargo/config.toml ] || ! grep -q 'target-dir' /root/.cargo/config.toml; then
  cat >>/root/.cargo/config.toml <<'EOF'

[build]
target-dir = "/root/.cache/cargo-target"
EOF
fi

# Permanently cap systemd journald disk usage.
mkdir -p /etc/systemd/journald.conf.d
cp "$REPO_ROOT/deploy/cloud-disk-guard/journald-fennec-disk-guard.conf" /etc/systemd/journald.conf.d/fennec-disk-guard.conf
systemctl restart systemd-journald 2>/dev/null || true

# Install 15-minute systemd timer and service.
cp "$REPO_ROOT/deploy/cloud-disk-guard/cloud-disk-sweep.service" /etc/systemd/system/cloud-disk-sweep.service
cp "$REPO_ROOT/deploy/cloud-disk-guard/cloud-disk-sweep.timer" /etc/systemd/system/cloud-disk-sweep.timer
# CI jobs ask for a sweep by writing /var/lib/fennec-ci/disk-sweep/request (FEN-1251).
if id fennecci >/dev/null 2>&1; then
  install -d -o fennecci -g fennecci -m 0755 /var/lib/fennec-ci/disk-sweep
  cp "$REPO_ROOT/deploy/cloud-disk-guard/cloud-disk-sweep-request.service" /etc/systemd/system/cloud-disk-sweep-request.service
  cp "$REPO_ROOT/deploy/cloud-disk-guard/cloud-disk-sweep-request.path" /etc/systemd/system/cloud-disk-sweep-request.path
fi
systemctl daemon-reload
systemctl enable --now cloud-disk-sweep.timer
if id fennecci >/dev/null 2>&1; then
  systemctl enable --now cloud-disk-sweep-request.path
fi

echo "Installed cloud-disk-guard and 15-minute cloud-disk-sweep.timer."
