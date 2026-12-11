package setup

const zcodeInstallScript = `set -eu
export PATH="$HOME/.local/fennec/node/bin:$HOME/.local/fennec/agents/bin:$HOME/.local/bin:$PATH"
if command -v zcode >/dev/null 2>&1 && zcode --version >/dev/null 2>&1; then exit 0; fi
umask 077
mkdir -p "$HOME/.local/fennec/install-locks" "$HOME/.local/fennec/agent-versions" "$HOME/.local/fennec/agents/bin" "$HOME/.local/bin"
exec 9>"$HOME/.local/fennec/install-locks/zcode.lock"
flock -w 180 9 || { echo 'Agent installation is busy; retry preparation' >&2; exit 75; }
if command -v zcode >/dev/null 2>&1 && zcode --version >/dev/null 2>&1; then exit 0; fi
stage=$(mktemp -d "$HOME/.local/fennec/agent-versions/zcode.XXXXXX")
trap 'rm -rf -- "$stage"' EXIT HUP INT TERM
npm install --prefix "$stage/tools" --no-audit --no-fund node@24.14.0 pnpm@10.33.2
export PATH="$stage/tools/node_modules/.bin:$PATH"
git init -q "$stage/source"
git -C "$stage/source" remote add origin https://github.com/zai-org/ZCode.git
git -C "$stage/source" fetch --depth 1 origin a4b4445141eb7d3b3e99eada9292775383bfc44e
git -C "$stage/source" checkout --detach FETCH_HEAD
cd "$stage/source"
pnpm install --frozen-lockfile --ignore-scripts --filter @zcode/cli...
NODE_OPTIONS=--max-old-space-size=2048 pnpm --workspace-concurrency=2 --filter @zcode/cli... build
node "$stage/source/apps/zcode-cli/packages/cli/dist/zcode.cjs" --version
printf '#!/bin/sh\nexec "%s" "%s" "$@"\n' "$stage/tools/node_modules/.bin/node" "$stage/source/apps/zcode-cli/packages/cli/dist/zcode.cjs" > "$stage/zcode"
chmod 755 "$stage/zcode"
ln -s "$stage/zcode" "$HOME/.local/fennec/agents/bin/zcode.tmp.$$"
mv -f "$HOME/.local/fennec/agents/bin/zcode.tmp.$$" "$HOME/.local/fennec/agents/bin/zcode"
ln -sfn "$HOME/.local/fennec/agents/bin/zcode" "$HOME/.local/bin/zcode"
trap - EXIT HUP INT TERM
`
