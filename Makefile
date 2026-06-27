# Verification harness for the rei compiler workspace.
#
# This repo is a Go workspace (go.work) with NO root module, so `go build ./...`
# from the root fails. Every target iterates the workspace modules and runs the
# per-module go command from inside that module's directory.
#
# Invoke from anywhere with: make -C /path/to/rei <target>

MODULES := shared syntax typesys ffi stdlib sema codegen driver cli lsp

# Repo root = directory containing this Makefile, independent of cwd.
ROOT := $(patsubst %/,%,$(dir $(abspath $(lastword $(MAKEFILE_LIST)))))

.PHONY: build vet fmtcheck test e2e tidy-check verify lint

# build: per-module `go build ./...`
build:
	@set -e; \
	fail=0; \
	for m in $(MODULES); do \
		if (cd "$(ROOT)/$$m" && go build ./...); then \
			echo "PASS  build  $$m"; \
		else \
			echo "FAIL  build  $$m"; fail=1; \
		fi; \
	done; \
	if [ $$fail -ne 0 ]; then echo "build: FAIL"; exit 1; fi; \
	echo "build: PASS"

# vet: per-module `go vet ./...`
vet:
	@set -e; \
	fail=0; \
	for m in $(MODULES); do \
		if (cd "$(ROOT)/$$m" && go vet ./...); then \
			echo "PASS  vet    $$m"; \
		else \
			echo "FAIL  vet    $$m"; fail=1; \
		fi; \
	done; \
	if [ $$fail -ne 0 ]; then echo "vet: FAIL"; exit 1; fi; \
	echo "vet: PASS"

# fmtcheck: `gofmt -l` over all module dirs; fail if any file is listed.
fmtcheck:
	@set -e; \
	flagged=""; \
	for m in $(MODULES); do \
		out="$$(gofmt -l "$(ROOT)/$$m")"; \
		if [ -n "$$out" ]; then \
			echo "FAIL  fmt    $$m"; \
			echo "$$out" | sed 's/^/        /'; \
			flagged="$$flagged $$m"; \
		else \
			echo "PASS  fmt    $$m"; \
		fi; \
	done; \
	if [ -n "$$flagged" ]; then echo "fmtcheck: FAIL ($$flagged)"; exit 1; fi; \
	echo "fmtcheck: PASS"

# test: per-module `go test ./...`
test:
	@set -e; \
	fail=0; \
	for m in $(MODULES); do \
		if (cd "$(ROOT)/$$m" && go test ./...); then \
			echo "PASS  test   $$m"; \
		else \
			echo "FAIL  test   $$m"; fail=1; \
		fi; \
	done; \
	if [ $$fail -ne 0 ]; then echo "test: FAIL"; exit 1; fi; \
	echo "test: PASS"

# e2e: run the end-to-end pipeline harness over every example.
e2e:
	@bash "$(ROOT)/scripts/e2e.sh"

# tidy-check: report whether `go mod tidy` would change go.mod/go.sum, without
# modifying anything. Uses `go mod tidy -diff` when the toolchain supports it
# (Go 1.23+); otherwise skips gracefully with a printed note.
#
# Caveat: `go mod tidy` does NOT honor go.work, so for modules whose go.mod
# requires sibling rei.dev/* modules (wired only through go.work replace
# directives), tidy tries to fetch them over the network and errors out before
# computing a diff. That is a workspace artifact, not an out-of-date go.mod, so
# we classify those as UNRESOLVABLE (reported, non-fatal) and only treat an
# actual non-empty diff as a real "would change" failure.
tidy-check:
	@set -e; \
	if go help mod tidy 2>/dev/null | grep -q -- '-diff'; then \
		dirty=""; \
		for m in $(MODULES); do \
			out="$$(cd "$(ROOT)/$$m" && go mod tidy -diff 2>&1)" && rc=0 || rc=$$?; \
			if [ $$rc -eq 0 ]; then \
				echo "PASS  tidy   $$m (clean)"; \
			elif printf '%s' "$$out" | grep -Eq 'unrecognized import path|no such host|dial tcp|cannot find module|module lookup disabled'; then \
				echo "SKIP  tidy   $$m (UNRESOLVABLE: cross-module dep needs go.work, not honored by go mod tidy)"; \
			else \
				echo "FAIL  tidy   $$m (go.mod/go.sum would change)"; \
				printf '%s\n' "$$out" | sed 's/^/        /'; \
				dirty="$$dirty $$m"; \
			fi; \
		done; \
		if [ -n "$$dirty" ]; then echo "tidy-check: would change ($$dirty)"; exit 1; fi; \
		echo "tidy-check: PASS (no module's go.mod/go.sum would change)"; \
	else \
		echo "tidy-check: SKIP (go mod tidy -diff unsupported on $$(go version))"; \
	fi

# lint: per-module golangci-lint using the shared .golangci.yml at the repo
# root. This is a Go *workspace* with no root module, so golangci-lint is run
# from inside each module directory (it does not understand go.work). If
# golangci-lint is not installed, fall back to `go vet` (already covered by the
# `vet` target) plus a `gofmt -l` check so `make lint` is always meaningful.
lint:
	@set -e; \
	if command -v golangci-lint >/dev/null 2>&1; then \
		fail=0; \
		for m in $(MODULES); do \
			if (cd "$(ROOT)/$$m" && golangci-lint run --config "$(ROOT)/.golangci.yml" ./...); then \
				echo "PASS  lint   $$m"; \
			else \
				echo "FAIL  lint   $$m"; fail=1; \
			fi; \
		done; \
		if [ $$fail -ne 0 ]; then echo "lint: FAIL"; exit 1; fi; \
		echo "lint: PASS"; \
	else \
		echo "lint: golangci-lint not installed; falling back to vet + gofmt -l"; \
		$(MAKE) -C "$(ROOT)" vet fmtcheck; \
		echo "lint: PASS (fallback)"; \
	fi

# verify: full gate.
verify: build vet fmtcheck test e2e
	@echo "verify: PASS"
