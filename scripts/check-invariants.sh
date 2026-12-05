#!/bin/sh
# Reruns the invariant suite described in docs/invariants/README.md.
#
#   sh scripts/check-invariants.sh [tla] [guards] [fuzz] [explore] [repro]
#
# With no arguments every section runs.
#   tla      TLC on every model in formal/tla; each must match expected.txt.
#   guards   the invariant guard tests (also part of make test), with -race.
#   fuzz     every invariant fuzz target for FUZZTIME (default 30s) each.
#   explore  the bounded lifecycle merge exploration (minutes); it must still
#            find the documented counterexamples.
#   repro    the counterexample reproductions (build tag invariantrepro);
#            each must still fail. One that passes means its bug was fixed:
#            move it to a guard and update the README.
# Logs go to $INVARIANT_LOGS (default build/invariants).
set -eu
cd "$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
export FENNEC_TEST_MODE=1

TLA_VERSION=1.7.4
TLA_SHA256=936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88
FUZZTIME=${FUZZTIME:-30s}
logs=${INVARIANT_LOGS:-build/invariants}
mkdir -p "$logs"
failures=0

fail() {
	printf 'FAIL %s\n' "$*" >&2
	failures=$((failures + 1))
}

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d' ' -f1
	else
		shasum -a 256 "$1" | cut -d' ' -f1
	fi
}

tla_jar() {
	cache=${XDG_CACHE_HOME:-$HOME/.cache}/fennec-invariants
	jar=$cache/tla2tools-$TLA_VERSION.jar
	if [ ! -f "$jar" ] || [ "$(sha256 "$jar")" != "$TLA_SHA256" ]; then
		mkdir -p "$cache"
		curl -fsSL -o "$jar.tmp" "https://github.com/tlaplus/tlaplus/releases/download/v$TLA_VERSION/tla2tools.jar"
		if [ "$(sha256 "$jar.tmp")" != "$TLA_SHA256" ]; then
			rm -f "$jar.tmp"
			echo "tla2tools.jar checksum mismatch" >&2
			exit 1
		fi
		mv "$jar.tmp" "$jar"
	fi
	printf '%s\n' "$jar"
}

run_tla() {
	command -v java >/dev/null 2>&1 || { fail "tla: java is required"; return; }
	jar=$(tla_jar)
	while read -r config outcome invariant; do
		case $config in "" | "#"*) continue ;; esac
		spec=${config%%_*}
		log=$logs/$config.log
		meta=$(mktemp -d)
		java -XX:+UseParallelGC -cp "$jar" tlc2.TLC -workers auto -deadlock -metadir "$meta" \
			-config "formal/tla/$config.cfg" "formal/tla/$spec.tla" >"$log" 2>&1 || true
		rm -rf "$meta"
		states=$(grep -o '[0-9,]* distinct states found' "$log" | tail -1 | cut -d' ' -f1)
		depth=$(grep -o 'depth of the complete state graph search is [0-9]*' "$log" | grep -o '[0-9]*$' || true)
		if [ "$outcome" = holds ]; then
			if grep -q 'No error has been found' "$log"; then
				printf 'ok   %-38s holds: %s distinct states, complete search to depth %s\n' "$config" "$states" "$depth"
			else
				fail "tla $config: expected to hold; see $log"
			fi
		elif grep -q "Invariant $invariant is violated" "$log"; then
			trace=$(grep -c '^State [0-9]*:' "$log" || true)
			printf 'ok   %-38s violates %s: %s-state counterexample\n' "$config" "$invariant" "$trace"
		else
			fail "tla $config: expected a violation of $invariant; see $log"
		fi
	done <formal/tla/expected.txt
}

guard_packages="./internal/board ./internal/guardian ./internal/boardwire ./internal/audit ./internal/updater ./internal/sandbox ./internal/commandstream ./internal/terminalinput ./internal/sessionid ./internal/launcher ./internal/threadrunner"
guard_tests='^(TestReplicationConformsToModelWithoutRoutingClaims|TestDeletedRequestStaysDeletedAcrossOfflineReplies|TestPresetSpellingsMapToThreePresets|TestRandomIDsAreValid|TestLaunchJournalLaunchesOncePerRequestUnderContention|TestSharedConnectionInitializesOncePerOutage|TestBeginDeliveryWinsOncePerSession|Fuzz.*)$'

run_guards() {
	# shellcheck disable=SC2086
	if go test -race -count=1 -run "$guard_tests" $guard_packages >"$logs/guards.log" 2>&1; then
		echo "ok   guards (go test -race)"
	else
		fail "guards; see $logs/guards.log"
	fi
}

run_fuzz() {
	for target in \
		board:FuzzRunHandleRoundTrip board:FuzzSpanRoundTrip \
		boardwire:FuzzEncodeDecodeRoundTrip audit:FuzzRedactRemovesCredentials \
		updater:FuzzNewerIsStrictOrder sandbox:FuzzPresetMapping sandbox:FuzzShellQuote \
		sandbox:FuzzParseEscalationOfHintForm commandstream:FuzzRecordFraming guardian:FuzzParseAssessmentFailsClosed \
		terminalinput:FuzzDecoderIgnoresReadBoundaries sessionid:FuzzMemorableImpliesValid; do
		package=${target%%:*}
		name=${target#*:}
		if go test "./internal/$package" -run '^$' -fuzz "^$name\$" -fuzztime "$FUZZTIME" >"$logs/fuzz-$name.log" 2>&1; then
			printf 'ok   fuzz %-36s %s\n' "$name" "$FUZZTIME"
		else
			fail "fuzz $name; see $logs/fuzz-$name.log (the failing input is under internal/$package/testdata/fuzz)"
		fi
	done
}

run_explore() {
	log=$logs/explore.log
	FENNEC_INVARIANT_EXPLORE=1 go test -count=1 -timeout 30m -run '^TestLifecycleMergeExploration$' ./internal/board >"$log" 2>&1 || true
	for kind in fence pair; do
		if grep -q "merge_explore_test.go:[0-9]*: $kind: " "$log"; then
			printf 'ok   explore finds %s counterexamples: %s\n' "$kind" "$(grep -o "$kind: [0-9]* cases" "$log" | head -1)"
		else
			fail "explore: no $kind counterexample any more; see $log"
		fi
	done
	if grep -q "merge_explore_test.go:[0-9]*: diverged: " "$log"; then
		fail "explore: replicas diverged; see $log"
	fi
}

repro_packages="./internal/board ./internal/threadrunner ./internal/agents/owner ./internal/audit ./internal/boardwire ./internal/sandbox ./internal/terminalinput"

run_repro() {
	log=$logs/repro.log
	# shellcheck disable=SC2086
	go test -tags invariantrepro -count=1 -v -run '^TestRepro' $repro_packages >"$log" 2>&1 || true
	if grep -q '^--- PASS: TestRepro' "$log"; then
		fail "repro: now passing (fixed? move to a guard): $(grep '^--- PASS: TestRepro' "$log" | cut -d' ' -f3 | tr '\n' ' ')"
	fi
	if grep -q '^FAIL.*\[build failed\]' "$log"; then
		fail "repro: build failed; see $log"
	fi
	awk '
		/^=== RUN   TestRepro/ { name = $3; message = "" }
		/ violated/ && message == "" { message = $0; sub(/^ *[a-z_]*\.go:[0-9]*: /, "", message) }
		/^--- FAIL: TestRepro/ { printf "ok   repro %-50s still fails: %s\n", $3, substr(message, 1, 100) }
	' "$log"
}

sections=${*:-tla guards fuzz explore repro}
for section in $sections; do
	case $section in
	tla) run_tla ;;
	guards) run_guards ;;
	fuzz) run_fuzz ;;
	explore) run_explore ;;
	repro) run_repro ;;
	*) echo "unknown section $section" >&2; exit 2 ;;
	esac
done
if [ "$failures" -gt 0 ]; then
	echo "$failures invariant check(s) changed outcome" >&2
	exit 1
fi
