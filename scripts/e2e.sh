#!/usr/bin/env bash
#
# End-to-end pipeline harness for the rei toolchain.
#
# Drives the built CLI (from the `cli` module) over EVERY bundled example to
# exercise the full pipeline: parse -> check -> codegen -> compile emitted Go ->
# run. `rei build` compiles to Go and `rei run` additionally `go run`s the
# emitted package, so a passing `run` proves the generated Go compiles.
#
# Coverage:
#   - Single-file programs in examples/*.rei: `check` and `build` always; `run`
#     when the file defines `fn main` (only those are runnable per the spec — a
#     mainless file still type-checks and builds as a Go library package).
#   - Project directories examples/modules and examples/showcase: check, build,
#     run.
#
# All example paths are absolute so the harness is cwd-independent. We invoke the
# CLI from the `cli` module directory (the driver resolves local Go FFI packages
# and external rei libraries via go/packages relative to the current working
# directory, e.g. the showcase project's go.mod replace directive); running from
# `cli` keeps that resolution stable for every example and matches how the
# driver's own FFI tests drive the toolchain.
#
# Prints one PASS/FAIL line per example invocation and exits nonzero if any fail.

set -u

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CLI_DIR="$REPO_ROOT/cli"
EXAMPLES_DIR="$REPO_ROOT/examples"

fail_count=0
pass_count=0

# run_step <label> <cmd...>: run a CLI invocation, assert exit 0, print result.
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

# Single-file programs.
for rei in "$EXAMPLES_DIR"/*.rei; do
  [ -e "$rei" ] || continue
  name="$(basename "$rei")"
  run_step "check $name" go run ./cmd/rei check "$rei"
  run_step "build $name" go run ./cmd/rei build "$rei"
  # Only files defining `fn main` are runnable; the rest are library packages.
  if grep -Eq '\bfn[[:space:]]+main\b' "$rei"; then
    run_step "run   $name" go run ./cmd/rei run "$rei"
  fi
done

# Project directories.
for proj in modules showcase; do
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
