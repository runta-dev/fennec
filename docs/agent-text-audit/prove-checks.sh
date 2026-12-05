#!/bin/sh
# Plants one real violation per rule in a scratch worktree of HEAD and records
# that make check-agent-rules fails on it and passes on the clean tree.
# Usage: sh docs/agent-text-audit/prove-checks.sh > docs/agent-text-audit/check-proof.txt
set -u
repo=$(git rev-parse --show-toplevel)
scratch=$(mktemp -d)
trap 'git -C "$repo" worktree remove --force "$scratch/tree" >/dev/null 2>&1; rm -rf "$scratch"' EXIT
git -C "$repo" worktree add --detach "$scratch/tree" HEAD >/dev/null 2>&1
cd "$scratch/tree" || exit 1

run() {
	printf '\n## %s\n$ %s\n' "$1" "make check-agent-rules"
	go run ./cmd/check-agent-rules 2>&1 | sed 's/^/  /'
	printf '  exit=%s\n' "$(go run ./cmd/check-agent-rules >/dev/null 2>&1; echo $?)"
	git checkout -q -- . && git clean -qfd
}

printf '# check-agent-rules proof against %s\n' "$(git rev-parse --short HEAD)"
run "clean tree"

sed -i 's|actions/checkout@[0-9a-f]\{40\}|actions/checkout@v4|' .github/workflows/static-checks.yml
run "workflow action pinned to a tag"

printf 'print("probe")\n' > scripts/probe.py
run "new Python file"

printf '#!/bin/sh\npython3 -c "print(1)"\n' > scripts/probe.sh
run "Python embedded in shell"

sed -i 's|"ui.provider_billing_plan": {"en-US":"Plan"|"ui.provider_billing_plan": {"en-US":"Plan."|' native/macos/UI/translations.json
run "UI copy with a sentence-ending period"

printf '.probe{font-weight:700}\n' >> native/macos/UI/panel.css
run "browser bold in UI CSS"

printf 'func probe(done: ((Bool) -> Void)?, url: URL) { done?(NSWorkspace.shared.open(url)) }\n' >> native/macos/Fennec.swift
run "side effect inside an optional-chained closure call"

sed -i '1i import { z } from "zod";' .agent/skills/github/github.ts
run "service skill imports a package"

touch native/macos/UI/locale-data.js
run "generated locale artifact in source"

printf '<button data-i18n="ui.uninstall_fennec">Uninstall Fennec</button>\n' >> native/macos/UI/index.html
run "uninstall entry in production UI"

sed -i 's|<option value="auto"|<option value="workspace">Workspace</option><option value="auto"|' native/macos/UI/index.html
run "a fourth permission preset"

sed -i '0,/^import (/s//import (\n\t"os\/exec"/' internal/guardian/guardian.go
run "auto-review shelling out from internal/guardian"

printf '\n## fix commit without a regression check\n'
printf '// probe\n' >> internal/board/fix.go
git -c commit.gpgsign=false -c core.hooksPath=/dev/null -c user.name=probe -c user.email=probe@localhost commit -qam 'fix(board): probe'
printf '$ AGENT_RULES_COMMITS=HEAD~1..HEAD make check-agent-rules\n'
AGENT_RULES_COMMITS=HEAD~1..HEAD go run ./cmd/check-agent-rules 2>&1 | sed 's/^/  /'
git reset -q --hard HEAD~1

printf '\n## Chinese literal outside and inside a Go test (check-english)\n'
printf 'package board\n\nvar probe = "\345\267\241\346\243\200"\n' > internal/board/zz_probe.go
printf '$ make check-english (internal/board/zz_probe.go)\n'
go run ./cmd/check-english 2>&1 | sed 's/^/  /' | cut -c1-200
mv internal/board/zz_probe.go internal/board/zz_probe_test.go
printf '$ make check-english (internal/board/zz_probe_test.go)\n'
go run ./cmd/check-english 2>&1 | sed 's/^/  /'
rm -f internal/board/zz_probe_test.go

printf '\n## Magpie argv (internal/setup)\n'
sed -i 's|magpie " + shellQuote(id) + " model " + shellQuote(selected) + "\\nfi|magpie " + shellQuote(id) + " " + shellQuote(selected) + "\\nfi|' internal/setup/gateway.go
printf '$ go test ./internal/setup -run TestGatewayRouteWritesNameTheModelField (model field dropped)\n'
go test ./internal/setup -run TestGatewayRouteWritesNameTheModelField -count=1 2>&1 | sed 's/^/  /'
git checkout -q -- .
printf '$ go test ./internal/setup -run TestGatewayRouteWritesNameTheModelField (clean)\n'
go test ./internal/setup -run TestGatewayRouteWritesNameTheModelField -count=1 2>&1 | sed 's/^/  /'
