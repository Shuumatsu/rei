#!/usr/bin/env bash

set -u

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CLI_DIR="$REPO_ROOT/tooling/cli"
EXAMPLES_DIR="$REPO_ROOT/examples"

fail_count=0
pass_count=0

run_step() {
  local label="$1"
  shift
  local out
  out="$(cd "$CLI_DIR" && "$@" 2>&1)"
  local rc=$?
  if [ "$rc" -eq 0 ]; then
    printf 'PASS  %s\n' "$label"
    pass_count=$((pass_count + 1))
  else
    printf 'FAIL  %s (exit %d)\n' "$label" "$rc"
    if [ -n "$out" ]; then
      printf '%s\n' "$out" | sed 's/^/        /'
    fi
    fail_count=$((fail_count + 1))
  fi
}

for rei in "$EXAMPLES_DIR"/*.rei; do
  [ -e "$rei" ] || continue
  name="$(basename "$rei")"
  run_step "check $name" go run ./cmd/rei check "$rei"
  run_step "build $name" go run ./cmd/rei build "$rei"
  if grep -Eq '\bfn[[:space:]]+main\b' "$rei"; then
    run_step "run   $name" go run ./cmd/rei run "$rei"
  fi
done

for proj in calc; do
  dir="$EXAMPLES_DIR/$proj"
  [ -d "$dir" ] || continue
  run_step "check $proj/" go run ./cmd/rei check "$dir"
  run_step "build $proj/" go run ./cmd/rei build "$dir"
  run_step "run   $proj/" go run ./cmd/rei run "$dir"
done

echo "----------------------------------------"
printf 'e2e: %d passed, %d failed\n' "$pass_count" "$fail_count"
if [ "$fail_count" -ne 0 ]; then
  exit 1
fi
