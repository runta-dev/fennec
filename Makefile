.PHONY: dev hooks build test check check-vet check-gofmt check-english check-gomobile-api check-agent-rules
.PHONY: preview-ui
preview-ui:
	go run ./cmd/ui-preview

hooks:
	git config core.hooksPath .githooks

dev: hooks
	go run . serve
build:
	go build -trimpath -o bin/fennec .
test:
	go test -race ./...
.PHONY: test-board-performance
# FEN-600: board operations behind send/open/scroll at a real account's size.
test-board-performance:
	FENNEC_BOARD_PERF=1 go test ./internal/board -run '^TestBoardOperationBudgets$$' -count=1 -v
.PHONY: bench-board-cli
# Agent board commands as fresh processes on a board the size of a real
# account, BENCH_BASE against HEAD (docs/benchmarks/agent-board-commands.md).
BENCH_BASE ?= origin/main
BENCH_FIXTURE ?= /tmp/fennec-board-fixture
bench-board-cli:
	rm -rf $(BENCH_FIXTURE) && mkdir -p $(BENCH_FIXTURE)
	go run ./cmd/bench-board-cli fixture -home $(BENCH_FIXTURE)
	go run ./cmd/bench-board-cli run -fixture $(BENCH_FIXTURE) -build before=$(BENCH_BASE) -build after=HEAD -rounds 7
.PHONY: test-owner-performance
test-owner-performance:
	FENNEC_OWNER_PERF=1 go test ./internal/agents/owner -run '^TestOverheadUnderTenMilliseconds$$' -count=3 -v
check-vet:
	go vet ./...

check-gofmt:
	# website/demo/fixture is a separate module the landing demo's agents
	# work on as recorded; it is kept as written.
	@unformatted="$$(gofmt -l . | grep -v '^website/demo/fixture/' || true)"; \
	if [ -n "$$unformatted" ]; then \
		printf 'gofmt failed — unformatted Go files:\n%s\n' "$$unformatted" >&2; \
		printf '%s\n' "$$unformatted" | while IFS= read -r f; do gofmt -d "$$f" >&2; done; \
		exit 1; \
	fi

check-english:
	go run ./cmd/check-english

# Swift calls into FennecCore must still be exported by mobile/ (gomobile
# API is invisible to Go dead-code tools; see 961d7a8d).
check-gomobile-api:
	go run ./cmd/check-gomobile-api

check-agent-rules:
	go run ./cmd/check-agent-rules

check: check-vet check-gofmt check-english check-gomobile-api check-agent-rules

.PHONY: macos macos-run
macos:
	go build -trimpath -o "$(or $(FENNEC_BUILD_DIR),build)/fennec-daemon" .
	FENNEC_DAEMON_BINARY="$(or $(FENNEC_BUILD_DIR),build)/fennec-daemon" ./scripts/build-macos.sh
macos-run: macos
	open build/Fennec.app

.PHONY: check-ui test-connector
check-ui:
	python3 scripts/tests/ci-guard.py
	node --test website/deploy/ssh-tunnel.test.js
	node --test website/deploy/preparation-failure.test.js
	node --test website/deploy/telemetry.test.js
	node --test website/deploy/push.test.js
	node --test website/deploy/*.property.test.js
	node --test scripts/tests/download-channels.mjs
	node --test scripts/tests/nightly-release.mjs
	node --test scripts/tests/release-r2-channels.mjs
	node --test scripts/tests/fen-install.mjs
	node --test scripts/tests/browser-keepalive.mjs
	node --test scripts/tests/ci-workflow.mjs
	node --check internal/gui/assets/app.js
	node --check native/macos/UI/panel.js
	node --check native/macos/UI/agent-login.js
	node --check native/macos/UI/updater.js
	node --check native/macos/UI/developer.js
	node --check native/macos/UI/wrapped.js
	node --check native/macos/UI/wrapped-copy.js
	node --check native/macos/UI/sandbox-audit.js
	node --check native/macos/UI/onboarding.js
	node --check native/macos/UI/byoc.js
	node --check native/macos/UI/tailnet.js
	node --check native/macos/UI/locale.js
	node --check native/macos/UI/menus.js
	node --check native/macos/UI/terminal.js
	node --check native/macos/UI/terminal-links.js
	@set -e; for test in scripts/tests/*.cjs; do node "$$test"; done
	node desktop/src/app/computer_chrome.test.cjs
	node --test internal/computer/web/client.test.cjs

test-connector: build
	go test ./internal/localssh -run "TestRelay|TestGoRelay"
	FENNEC_TEST_BINARY="$(CURDIR)/bin/fennec" python3 scripts/tests/never-ask.py
	FENNEC_TEST_BINARY="$(CURDIR)/bin/fennec" python3 scripts/tests/connector-cancellation.py
	FENNEC_TEST_BINARY="$(CURDIR)/bin/fennec" python3 scripts/tests/forward.py
	FENNEC_TEST_BINARY="$(CURDIR)/bin/fennec" python3 scripts/tests/sftp.py

.PHONY: test-e2e-ops
test-e2e-ops:
	FENNEC_LIVE_E2E=1 FENNEC_E2E_BINARY="$(CURDIR)/build/Fennec.app/Contents/MacOS/fen" go test -count=1 -timeout=4m -v ./internal/ope2e

# Live permission-mode matrix through the installed app and real cloud computer.
test-e2e-permissions:
	go run ./cmd/verify-permissions

.PHONY: test-e2e-startup test-e2e-performance test-e2e-configuration
test-e2e-configuration:
	go run ./cmd/profile-launch --binary "$(CURDIR)/build/Fennec.app/Contents/MacOS/fen" --mode daemon-cold --invalidate-configuration --samples 3

test-e2e-startup:
	go run ./cmd/profile-launch --binary "$(CURDIR)/build/Fennec.app/Contents/MacOS/fen" --mode daemon-cold --samples 3
	go run ./cmd/profile-launch --binary "$(CURDIR)/build/Fennec.app/Contents/MacOS/fen" --mode cold --samples 3
	go run ./cmd/profile-launch --binary "$(CURDIR)/build/Fennec.app/Contents/MacOS/fen" --mode warm --samples 3

# Serialize live measurements even under make -j: parallel profilers contend
# for the same shared machine and distort the wall-time acceptance boundary.
test-e2e-performance:
	$(MAKE) test-e2e-startup
	$(MAKE) test-e2e-ops
	$(MAKE) test-e2e-configuration

.PHONY: test-cmux
test-cmux:
	test -n "$(CMUX_BINARY)" && test -x "$(CMUX_BINARY)"
	FENNEC_CMUX_BINARY="$(CMUX_BINARY)" go test -race -count=1 -timeout=90s ./internal/cmuxhooks ./internal/hookbridge ./internal/hookplugins ./internal/localssh ./internal/control ./internal/terminalstream ./internal/launcher ./internal/cli ./cmd/fennec-terminal
# Self-hosted (BYOC) end to end with a locally built image and an isolated daemon.
# Set FENNEC_BYOC_E2E_CODEX_AUTH=~/.codex/auth.json to launch a real agent.
.PHONY: test-e2e-byoc
test-e2e-byoc:
	docker build -f deploy/byoc/Dockerfile -t fennec-cloud:e2e .
	FENNEC_BYOC_E2E=1 FENNEC_BYOC_IMAGE=fennec-cloud:e2e go test -count=1 -timeout=25m -v -run '^TestEndToEnd$$' ./deploy/byoc

# The same flow with the daemon and terminal service shipped in a built
# Fennec.app (FENNEC_BUILD_DIR, nothing installed or restarted).
# Export projects and sessions from one self-hosted computer and import them
# on another (THI-165).
test-e2e-byoc-archive:
	docker build -f deploy/byoc/Dockerfile -t fennec-cloud:e2e .
	FENNEC_BYOC_E2E=1 FENNEC_BYOC_IMAGE=fennec-cloud:e2e go test -count=1 -timeout=25m -v -run '^TestArchiveMovesToAnotherComputer$$' ./deploy/byoc

.PHONY: test-e2e-byoc-app
FENNEC_E2E_APP_BUILD ?= $(CURDIR)/build/byoc-e2e-app
test-e2e-byoc-app:
	test "$$(uname -s)" = Darwin
	go build -trimpath -o "$(FENNEC_E2E_APP_BUILD)/fennec-daemon" .
	FENNEC_DAEMON_BINARY="$(FENNEC_E2E_APP_BUILD)/fennec-daemon" FENNEC_BUILD_DIR="$(FENNEC_E2E_APP_BUILD)" ./scripts/build-macos.sh
	docker build -f deploy/byoc/Dockerfile -t fennec-cloud:e2e .
	FENNEC_BYOC_E2E=1 FENNEC_BYOC_IMAGE=fennec-cloud:e2e FENNEC_BYOC_E2E_APP="$(FENNEC_E2E_APP_BUILD)/Fennec.app" go test -count=1 -timeout=25m -v -run '^TestEndToEnd$$' ./deploy/byoc

.PHONY: test-e2e-launchd-demand
test-e2e-launchd-demand:
	test "$$(uname -s)" = Darwin
	FENNEC_LAUNCHD_E2E=1 go test -count=1 -timeout=30s -v ./internal/cli -run '^TestLaunchAgentWaitsForExplicitDemand$$'

.PHONY: test-e2e-installation
FENNEC_ACCEPTANCE_APP ?= $(CURDIR)/build/Fennec.app
test-e2e-installation:
	test "$$(uname -s)" = Darwin
	go run ./cmd/check-installation --app "$(FENNEC_ACCEPTANCE_APP)"

# iPhone app: bind the shared Go client (mobile/) into ios/Frameworks.
.PHONY: ios-core ios
ios-core:
	gomobile bind -target ios/arm64,iossimulator/arm64 -iosversion 26.0 -o ios/Frameworks/FennecCore.xcframework ./mobile
ios: ios-core
	cd ios && xcodegen generate
