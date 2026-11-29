#!/bin/sh
# This script runs the real tmux tests verbosely and fails when one of them skips or when a package runs none.
# Usage: test-tmux.sh PATTERN PACKAGE... where PATTERN is the go test -run pattern.
set -u

pattern="$1"
shift
out=$(mktemp)
trap 'rm -f "$out"' EXIT

# A TMUX value from the caller's shell would point tmux at the caller's server.
unset TMUX
go test -race -count=1 -v -run "$pattern" "$@" >"$out" 2>&1
status=$?
cat "$out"
if [ "$status" -ne 0 ]; then
	exit "$status"
fi
if grep -q -- '--- SKIP' "$out"; then
	echo "test-tmux: a tmux test skipped. Run this target where tmux can start a pane." >&2
	exit 1
fi
if grep -q 'no tests to run' "$out" || ! grep -q -- '--- PASS' "$out"; then
	echo "test-tmux: a package ran no tmux test. Check the pattern in the Makefile." >&2
	exit 1
fi
