#!/bin/sh
# Claude Code PreToolUse hook for shell commands (see .claude/settings.json).
# Blocks Python that is not one of the tracked legacy scripts under scripts/;
# exit 2 hands the message on stderr back to the agent instead of running.
input=$(cat)
offending=$(printf '%s' "$input" |
	grep -oE '(^|[^A-Za-z0-9_.-])python3?([^A-Za-z0-9_.-][^"]{0,60}|$)' |
	grep -vE 'python3? scripts/([A-Za-z0-9_-]+/)*[A-Za-z0-9_-]+\.py' |
	head -n 1)
[ -z "$offending" ] && exit 0
printf '%s\n' "Blocked: this repository does not use Python for edits, probes or tools (found:${offending}). Change files with the Edit tool, and write any script or probe in Go (go run path/to/probe.go; go test path/to/probe_test.go)." >&2
exit 2
