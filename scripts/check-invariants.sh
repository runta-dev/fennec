#!/bin/sh
# Reruns the invariant suite described in docs/invariants/README.md.
#
#   sh scripts/check-invariants.sh [guards] [fuzz] [repro]
#
# With no arguments every section runs.
#   guards   the invariant guard tests (also part of make test), with -race.
#   fuzz     every invariant fuzz target for FUZZTIME (default 30s) each.
#   repro    the counterexample reproductions (build tag invariantrepro);
#            each must still fail. One that passes means its bug was fixed:
#            move it to a guard and update the README.
# Logs go to $INVARIANT_LOGS (default build/invariants).
set -eu
cd "$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
export FENNEC_TEST_MODE=1

FUZZTIME=${FUZZTIME:-30s}
logs=${INVARIANT_LOGS:-build/invariants}
mkdir -p "$logs"
failures=0

fail() {
	printf 'FAIL %s\n' "$*" >&2
	failures=$((failures + 1))
}

guard_packages="./internal/guardian ./internal/audit ./internal/updater ./internal/sandbox ./internal/commandstream ./internal/terminalinput ./internal/sessionid ./internal/launcher"
guard_tests='^(TestPresetSpellingsMapToThreePresets|TestRandomIDsAreValid|TestLaunchJournalLaunchesOncePerRequestUnderContention|TestSharedConnectionInitializesOncePerOutage|TestBeginDeliveryWinsOncePerSession|Fuzz.*)$'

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
		audit:FuzzRedactRemovesCredentials \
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

repro_packages="./internal/audit ./internal/sandbox ./internal/terminalinput"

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

sections=${*:-guards fuzz repro}
for section in $sections; do
	case $section in
	guards) run_guards ;;
	fuzz) run_fuzz ;;
	repro) run_repro ;;
	*) echo "unknown section $section" >&2; exit 2 ;;
	esac
done
if [ "$failures" -gt 0 ]; then
	echo "$failures invariant check(s) changed outcome" >&2
	exit 1
fi
