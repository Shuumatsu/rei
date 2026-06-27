# Rei — Complete Architectural Review

**Date:** 2026-06-27
**Baseline:** reviewed at `4296076` (`lsp-semantic-tokens`) + working tree; that state is now committed as `9a3b874` on `master`. `master` and `lsp-semantic-tokens` are identical, and `master` carries the full modular layout and the `lsp` module — **every finding below applies to the current `master` HEAD.**
**Method:** every module read in full and exercised. Build/vet/test run per module; `-race` where goroutines exist; determinism checked by repeated golden runs; the headline tooling bugs were reproduced end-to-end (noted inline). No `//line` directives, no parser generator — a hand-written front end translating Rei to Go via `go/ast` + `go/format`.

---

## Verdict

The **compiler core is genuinely good; the engineering around it is not yet at a best-practices bar.** The type-system core, exhaustiveness checker, code-generation strategy, dependency resolver, and the module migration itself are well-designed and verified-correct. But the repo currently ships a cluster of bugs that **violate the language's own central promise** — *"a well-typed Rei program emits Go that compiles and faithfully implements it"* (DESIGN §10, STATICS §13.1, DYNAMICS §8) — and the surrounding process (CI, docs, module hygiene, tooling lifecycle) shows a reactive, patch-on-patch pattern.

This is **not a rewrite**. It is "install the missing invariants and a few single-source-of-truth abstractions, then whole classes of bugs disappear."

## Root cause that explains most Criticals

Six of nine Critical findings are one failure mode in different costumes: **the spec promises Go-typeability, but nothing end-to-end enforces it.**

- `x < y` / `a == b` type-checks but emits Go that won't compile *(sema)*
- `x + y` on `Int8` is rejected; on a type variable it is wrongly accepted *(sema)*
- a `match` arm that shadows an outer binding emits `undefined: x__1` *(codegen)*
- `|(a, b)| a + b` emits a body referencing undefined `a`, `b` *(codegen)*
- `rei fmt` rewrites `(a+b)*c` into `a+b*c` — a **different program** *(formatter)*
- importing `fmt` silently yields one usable function *(ffi)*

**The architectural keystone: a CI gate that runs `check → build → go build` (+ `go vet`, `gofmt -l`) on every example, every golden, and a fuzz corpus, asserting the emitted Go actually compiles.** That single mechanized obligation — the spec's Go-typeability claim, made executable — would have caught all six before commit. Its absence is the deepest issue in the repo.

---

## Master priority table — Critical & High

| # | Sev | Area | Problem | Location |
|---|-----|------|---------|----------|
| 1 | 🔴 | codegen | `match`/`if-let` arms share one emitter scope → shadow-rename leaks → emitted Go has `undefined: x__N` | `codegen/codegen_adt.go:448,613,584,376,684` |
| 2 | 🔴 | codegen | Destructuring closure params `\|(a,b)\|` drop their bindings → undefined idents in emitted Go | `codegen/codegen_prelude.go:47` |
| 3 | 🔴 | sema | `< > <= >= == !=` require no `Ord`/`Comparable` → emit non-compiling Go on type vars | `sema/sema.go:1203` |
| 4 | 🔴 | sema | Arithmetic rejects all fixed-width numerics (`Int8`…`Float32`); lets unbounded type vars through (no `Num`) | `sema/sema.go:1218,1192` |
| 5 | 🔴 | formatter | `rei fmt` strips required parens → silently rewrites valid code into a different program (**verified**) | `syntax/ast/format_expr.go:74` |
| 6 | 🔴 | formatter | `rei fmt` emits non-reparseable nested comparisons (`(a<b)==(c<d)`) | `syntax/ast/format_expr.go:101` |
| 7 | 🔴 | LSP | Any unhandled **notification** (`didSave`, sent on every save) → connection-fatal → silent zombie (**reproduced**) | `lsp/internal/server/server.go:172` + `lsp/cmd/reilsp/main.go:19` |
| 8 | 🔴 | build | `lsp/go.mod` declares **none** of its `rei.dev/*` requires → non-buildable outside the workspace | `lsp/go.mod` |
| 9 | 🔴 | build | `lsp/test_hover.go` is a 2nd `package main` at module root, compiled into every `go build ./...` | `lsp/test_hover.go` |
| 10 | 🟠 | lexer | Byte-oriented lexer mangles UTF-8 source (spec mandates UTF-8) into per-byte `ILLEGAL` + mojibake | `syntax/lexer/lexer.go:77,396` |
| 11 | 🟠 | parser | Chained tuple projection `t.0.1` is unparseable (lexer eats `0.1` as a float) | `syntax/lexer/lexer.go:216`; `syntax/parser/expr.go:174` |
| 12 | 🟠 | parser | One stray token → cascade of 6–7 diagnostics + phantom AST nodes (no panic-mode recovery) | `syntax/parser/parser.go:111,128` |
| 13 | 🟠 | sema | Free type var in `let`/ascription → fresh rigid var → "expected `a`, found `a`" | `sema/sema.go:611` |
| 14 | 🟠 | sema | `where a: Bogus` accepted, compiles to `any` — silently guts the "declared bounds" guarantee | `sema/methods.go:296` |
| 15 | 🟠 | sema | Or-patterns don't enforce identical binding sets/types → unsound (`P-Or`) | `sema/check_adt.go:249` |
| 16 | 🟠 | driver | FFI resolution depends on process cwd the CLI never sets → `rei build ../proj` can't resolve local Go pkgs | `ffi/ffi.go:72`; `driver/driver.go:54` |
| 17 | 🟠 | driver | Duplicate `replace rei.dev/std` → `go.mod` the Go toolchain rejects (**reproduced**) | `driver/stdmod.go:97` |
| 18 | 🟠 | ffi | Variadics silently dropped → `fmt` surfaces **1** function (`Printf`/`Println`/… gone) | `ffi/ffi.go:96` |
| 19 | 🟠 | ffi | One unrepresentable param drops the **whole** function + false "has no exported function" message | `ffi/ffi.go:117`; `sema/imports.go:178` |
| 20 | 🟠 | LSP | No `exit` handler + no-op `stdio.Close()` → shutdown/exit lifecycle and exit codes unimplemented | `lsp/internal/server/server.go:85`; `lsp/cmd/reilsp/main.go:19` |
| 21 | 🟠 | docs | README documents the deleted `cmd/rei`+`internal/*` layout; its commands don't run | `README.md` |
| 22 | 🟠 | hygiene | `.gitignore` `/bin/` misses `cli/rei`, `lsp/lsp` → multi-MB binaries one `git add -A` from being committed | `.gitignore` |
| 23 | 🟠 | build | Design doc says "avoid `replace`"; the `go.work` replaces are **load-bearing** — design is wrong | design vs `go.work` |

---

## Critical findings (detail)

### Theme A — Well-typed programs emit non-compiling Go

The most serious cluster: the compiler accepts a program and produces Go that fails `go build`. The spec explicitly promises this cannot happen.

**#3 / #4 — Operators are outside the type system.** `synthBinary` types `<`/`==` as "synth left, check right, return `Bool`" with **zero** capability obligation, and arithmetic hard-codes `Con{"Int"}`/`Con{"Float"}` while waving through any `Meta`. Consequences:
- `fn f(x: a, y: a) -> Bool { x < y }` → `func F[A any](...) bool { return x < y }` → *"type parameter A cannot use operator <"*.
- `a == b` on `List<Int>` → `a == b` on `[]int` → *"slice can only be compared to nil"*.
- `Int8 + Int8` is rejected ("arithmetic requires Int or Float, found Int8") — every fixed-width numeric is unusable.

**Best-practice fix:** one operator-properties table mapping each operator to its capability requirement (`Ord`, `Comparable`, a future `Num`), pushed through the existing `obligs`/`dischargeObligations`/`entails` machinery that *already works correctly* for variable instantiation (`sema/sema.go:1114`). Use the existing-but-unused `types.IsIntegral`/`IsFloating` for concrete numerics. This is one table feeding infrastructure you already have. (Spec: STATICS §12, §13.1; TYPES §5.)

**#1 / #2 — Pattern binding has three code paths and only one is correct.** Match arms, if-let, and tuple/record/value switches emit into one *shared* emitter scope, so a shadow-rename in arm 1 (`x` → `x__1`) leaks into arm 2, which then references the now-undefined `x__1`. Only `ifChainMatchStmts` (`codegen/codegen_adt.go:167`) correctly does per-arm `pushScope`/`popScope`. Separately, destructuring closure params route through `closureParam`, which returns `"_"` for anything that isn't a bare identifier, silently dropping the bindings.

Verified emitted Go (`match s { .A(x) -> x+x   .B -> x }` with an outer `x`):
```go
case TA: x__1 := __m1.F0; return x__1 + x__1
case TB: return x__1   // undefined: x__1
```

**Best-practice fix:** funnel *every* binding site — `let` patterns, match arms, closure params — through **one** pattern-lowering routine with consistent per-arm scoping, so the discipline cannot be forgotten per call site. Also push an emitter scope around the whole `matchExpr`/`ifExpr` IIFE so arm bindings don't leak into the enclosing function's rename bookkeeping. (Spec: DYNAMICS §5, §8.)

### Theme B — Tooling silently corrupts or hangs

**#5 / #6 — `rei fmt` is not semantics-preserving (verified end-to-end via the CLI):**

| Source | `rei fmt` output | Meaning change |
|---|---|---|
| `(a + b) * c` | `a + b * c` | now `a + (b*c)` |
| `c * (a - b)` | `c * a - b` | now `(c*a) - b` |
| `-(a * b)` | `-a * b` | now `(-a) * b` |
| `(a < b) == (c < d)` | `a < b == c < d` | rejected on re-parse |

Root cause: `Paren` is treated as an atom (binds tightest) so precedence never reconstructs the parens, and comparison non-associativity is not encoded in the printer. With `rei fmt -w`, the formatter rewrites the user's files into a different program. **Best-practice fix:** make `Paren` fully transparent and let a single precedence+associativity table (shared with the parser — Theme C) reconstruct parentheses, exactly as `go/printer`/rustfmt do. Add round-trip tests that assert the *parsed AST* is preserved (text idempotence alone misses these — the corrupted output is itself a fixed point). **This is the worst failure mode a formatter can have; fix first.**

**#7 / #20 — The LSP becomes a zombie on normal editing.** The hand-rolled method `switch` returns `ErrMethodNotFound` for any unmatched method — correct for a *request*, fatal for a *notification* (the jsonrpc2 library treats a notification-handler error as connection-fatal via `c.fail`). Because `stdio.Close()` is a no-op, the connection half-dies: answers nothing, never restarts, no log. Triggered by `textDocument/didSave`, which VSCode sends on **every save** (reproduced against the built binary: hover answered before `didSave`, unanswered after, process still alive). No `exit` handler exists, so the shutdown→exit lifecycle and exit codes are unimplemented.

**Best-practice fix:** stop hand-rolling the switch; adopt the library's own `protocol.ServerHandler(server, jsonrpc2.MethodNotFoundHandler)`, which drops unknown notifications, returns `-32601` for unknown requests, and provides typed lifecycle hooks — resolving #7, #20, and the whole notification-safety class. Give `stdio.Close()` real semantics and handle `exit` with the correct code. Then add the missing JSON-RPC lifecycle integration test (the existing unit/fuzz/race tests are strong but bypass the wire layer, which is why these slipped).

### Theme C — Module/build incoherence

**#8 — `lsp/go.mod` is incoherent.** The LSP correctly *imports* `rei.dev/syntax/{lexer,parser,ast}`, `rei.dev/sema`, `rei.dev/typesys`, `rei.dev/shared/*` (good — it reuses the real front end, no split-brain), but its `go.mod` **requires none of them**, and marks the `go.lsp.dev/*` deps it *does* use as `// indirect`. `GOWORK=off go build` fails with `no required module provides package rei.dev/sema`. `go mod tidy` was never run. **Fix:** every module's `go.mod` must independently express its own graph; run `go mod tidy` in-workspace, add the missing `require`s, and add matching `replace` entries for `lsp` to `go.work`.

**#9 — `lsp/test_hover.go` pollutes the build.** A `package main` file at the module root (hard-coded path, `panic` on error) becomes the package occupying `rei.dev/lsp`, compiled into every `go build ./...` and shadowing the real entrypoint at `cmd/reilsp`. **Fix:** delete it (and `lsp/test_client.py`); the behavior it smoke-tests is already covered by `audit_test.go` + `FuzzSemanticTokens`. A library module must never have a `package main` at its root.

---

## High findings (detail)

**#10 / #11 — Byte-oriented lexer.** Works one byte at a time; `isIdentStart` accepts only ASCII; the default operator path emits one `ILLEGAL` per byte. `café` lexes as `IDENT("caf")` + two mojibake `ILLEGAL`s; spans count bytes mid-rune. Also makes `t.0.1` unparseable (the lexer forms `0.1` as a `FLOAT`). **Fix:** lex over runes (`utf8.DecodeRuneInString` + `unicode.IsLetter`/`IsDigit`); resynchronize on decode error; keep byte offsets as the canonical span unit but add a `source.File` byte→UTF-16 conversion (needed by the LSP). For `t.0.1`, split a `FLOAT` matching `\d+\.\d+` after `.` into two projections, mirroring the existing `>>` split.

**#12 — Error recovery cascades.** `expect` reports without advancing, so a single stray token in a member list yields 6–7 diagnostics plus phantom AST nodes. **Fix:** panic-mode recovery with synchronization sets — on the first `expect` failure, record one diagnostic, stop building the node, and `sync` to the nearest terminator; suppress further reports until the next sync. Don't double-report tokens the lexer already flagged `ILLEGAL`.

**#13 / #14 / #15 — Sema correctness/error-handling holes.**
- *#13:* `resolveType` fabricates a fresh rigid `Var` for an unknown type-variable name (`sema/sema.go:611`), so two occurrences of `a` in a `let`/ascription annotation get different identities → "expected `a`, found `a`". **Fix:** emit "undefined type variable" and return a `Meta` (as `resolveAlias` already does).
- *#14:* `resolveConstraint` accepts any name as a capability (`sema/methods.go:296`); `where a: Bogus` compiles to `any`. **Fix:** validate against the six built-ins or a known interface (deferred check after `collect`).
- *#15:* or-patterns check each alternative independently (`sema/check_adt.go:249`, comment admits "future refinement") → `.A(x) | .B(x)` with differing payload types is unsound. **Fix:** check each alternative in its own scope and require equal binding maps (unifying types), per `P-Or`.

**#16 / #17 — Driver ambient state.**
- *#16:* `packages.Load` is called with no `Dir` (`ffi/ffi.go:72`), so FFI resolution reads ambient cwd; `rei build ../proj` can't find project-local Go packages. Masked only by tests doing `os.Chdir`. **Fix:** thread an explicit `Dir` from the driver through `sema`/`ffi`; the compiler must never read cwd.
- *#17:* `go.mod` assembled by string concatenation → duplicate `replace rei.dev/std` produces a file the toolchain rejects (reproduced). **Fix:** build module files with `golang.org/x/mod/modfile` (already a dependency).

**#18 / #19 — FFI is too lossy for "import always succeeds."** Variadics are `continue`d (importing `fmt` yields one function); one unrepresentable parameter drops the *entire* function with a false "has no exported function" message. **Fix:** map `func(T, ...U)` to a trailing `List<U>` spread with `xs...`; keep partially-unmappable functions opaque-with-reason and emit a precise call-site diagnostic. (Spec: DYNAMICS §6 — which also omits variadics entirely.)

**#21 / #22 / #23 — Process/docs/build.**
- *#21:* README documents the deleted `cmd/rei`+`internal/*` layout; `go run ./cmd/rei`, `go test ./internal/...`, `gofmt -l internal cmd` all fail; no mention of the LSP/editor tooling. **Fix:** rewrite to the module layout and provide a workspace-wide build command (see Roadmap).
- *#22:* `.gitignore`'s anchored `/bin/` misses `cli/rei` and `lsp/lsp` (binaries now land in module dirs). **Fix:** ignore the artifacts by pattern, or standardize builds to emit into `bin/`.
- *#23:* the design doc says "avoid `replace` directives," but with `GOWORK=off` the bare `use` set fails to resolve transitive `rei.dev/*` requires — the `go.work` replaces are **load-bearing**. **Fix:** correct the design doc; add CI that the `use`/`replace`/inter-module-`require` sets agree.

---

## Medium findings

| Area | Problem | Location | Fix |
|---|---|---|---|
| formatter | Comments inside expressions / single-line constructs are dropped or relocated | `syntax/ast/format.go`, `format_expr.go` | Attach comments to AST nodes at parse time (à la `go/ast` `CommentGroup`); until then document "comments best-effort" |
| parser/fmt | Precedence ladder duplicated in parser, formatter, and spec; formatter copy already wrong on associativity | `syntax/parser/expr.go:30`; `syntax/ast/format_expr.go:15` | One `OpInfo(kind) → {prec, assoc, capability}` table consumed by parser + formatter + operator typer |
| parser | Any expression accepted as an assignment l-value (contra GRAMMAR §9.3) | `syntax/parser/parser.go:843` | Validate l-value shape and emit a precise diagnostic, or document the deferral |
| sema | Structural satisfaction uses *mutating* `Unify` for a should-be-pure admissibility check | `sema/methods.go:366` | Make satisfaction pure: trial-unify against fresh local metas, commit only on success |
| sema | Prelude `*adtDef`/`*ifaceDef` and module interfaces shared mutably across checkers (unenforced read-only) | `sema/prelude.go:64`; `sema/imports.go:106` | Make published interfaces immutable, or deep-copy on import |
| sema | Exhaustiveness computed against a possibly-unsolved scrutinee meta | `sema/check_adt.go:216` | Defer to a drained obligation list (symmetric with `dischargeObligations`), or `Force` + re-check |
| sema | Arithmetic/comparison biased to the left operand → asymmetric inference & literal widening | `sema/sema.go:1192` | Synthesize both operands, unify, then apply the operator's obligation |
| codegen | `derive(Show)` emits `fmt.Sprintf("%v", self)` — inconsistent with `reiShow`/`debug.print` | `codegen/codegen.go:470,509` | Delegate to `reiShow` so there is one Show semantics |
| codegen | `reiShow` only special-cases `int`/`byte`/`float64`; other widths fall to `%v` | `codegen/codegen_prelude.go:664` | Add the integer/float width arms (with `strconv` + bit size) |
| diag | Carets misalign on tabs and multibyte/Unicode; multi-line spans render only line 1 | `shared/diag/diag.go:108`; `shared/token/token.go:191` | Build the caret prefix from the real source-line prefix (tabs as tabs), measure in display cells; underline multi-line spans |
| ffi | `ffi.Load` has no caching — `packages.Load` re-runs per import per module | `ffi/ffi.go:71` | A cached `*ffi.Loader` threaded through the checker/driver |
| driver | No `context`/cancellation; `exec.Command` not `CommandContext` | `cli/cmd/rei/main.go:37`; `driver/driver.go:99` | `signal.NotifyContext` in `main`; thread `ctx`; `exec.CommandContext` + `Cancel`/`WaitDelay` |
| driver | `rei run` shells `go run`, conflating compile errors with the program's exit code/stderr | `driver/driver.go:99` | Split into `go build` (reserved "internal" exit code) + exec the binary |
| driver | `usesStd` decides materialization by `strings.Contains(generatedGo, "rei.dev/std")` | `driver/stdmod.go:84` | Drive it from codegen's actual emitted import set |
| driver | Hardcoded `go 1.26` in ~6 production sites | `driver/driver.go:88` etc. | Centralize as a constant / derive from the toolchain & project go.mod |
| LSP | No request cancellation; unbounded concurrency; full re-check per keystroke (no debounce) | `lsp/cmd/reilsp/main.go:32`; `lsp/internal/workspace/workspace.go:41` | `CancelHandler` + `Preempter` for `$/cancelRequest`; debounce/coalesce per-URI re-checks |
| LSP | `go.mod` not tidy: direct deps marked `// indirect`; intra-repo deps unrequired | `lsp/go.mod:6` | `go mod tidy` in-workspace |
| build | `go 1.26.4` (lsp, go.work) vs `go 1.26` (all others); patch level in the `go` directive | `go.work:1`; `lsp/go.mod:3` | Uniform `go 1.26`; use a `toolchain` line if a patch level must be pinned |
| build | `go.work.sum` bloated to 233 lines incl. a golangci-lint graph; real dep surface is 7 packages | `go.work.sum` | Regenerate from clean; keep dev tooling in a separate `tools/` module |
| build | `lsp` module entirely absent from the architecture spec — no defined dependency direction | `docs/superpowers/...` | Document `rei.dev/lsp` as a top-level consumer tier (peer of `cli`) |

## Low findings

| Area | Problem | Location |
|---|---|---|
| parser | Dead code: `bpPrefix`, `RecvNone`, leftover `_ =` discards | `syntax/parser/expr.go:41`; `syntax/ast/ast.go:171`; `parser.go:856` |
| parser | `closeAngle` mutates the shared token slice (latent hazard for cached/LSP streams) | `syntax/parser/parser.go:773` |
| sema | Redundant/unreachable match arms never warned (TYPES §7.2) | `sema/exhaust.go` |
| sema | Dead `print_int`/`print_string`/`IdentBuiltin` "M3" scaffolding overlaps `debug` | `sema/sema.go:241` |
| sema | `sema.go` is a ~1350-LOC god-file; operators buried in the expr switch | `sema/sema.go` |
| codegen | `map_err` → `Map_err` (snake/Pascal hybrid) in exported Go API | `codegen/codegen.go:1213` |
| codegen | `if true {…}` + redundant per-arm `{ }` in if-chain matches | `codegen/codegen_adt.go:191` |
| codegen | Unconditional IIFE wrapping for `match`/`if`/block even in tail position | `codegen/codegen_adt.go:65,660,756` |
| driver | `depProjects` ordered by dir name, not topo/build order (`dep-N` indices meaningless) | `driver/workspace.go:140` |
| driver | Symlink resolution only in the workspace runner, not the other two | `driver/workspace.go:189` vs `driver.go:79`, `project.go:390` |
| driver | Project diagnostics use zero `Pos` + placeholder file → unanchored `:0:0:` errors | `driver/project.go` (pervasive) |
| driver | Temp-dir + std + `go run` + exit-decode triplicated and already drifting | `driver.go:79`; `project.go:390`; `workspace.go:188` |
| driver | Entry-module presence re-scanned at run time instead of recorded at build | `driver/project.go:373` |
| driver | stdlib re-checked/re-emitted every `run`; no cache | `driver/stdmod.go:26` |
| cli | `EnableShellCompletion` set but no command/test/docs (dead config) | `cli/cmd/rei/main.go:27` |
| cli | `lex`/`parse` bypass `oneFileArg`; inconsistent directory-arg handling | `cli/cmd/rei/main.go:49,226` |
| LSP | Full sync only; `Version` parsed but unused | `lsp/internal/server/server.go:66,97` |
| LSP | Exported `LogFile` global, hard-coded `/tmp/reilsp.log` (correctly off stdout) | `lsp/internal/server/server.go:18` |
| LSP | Hover smallest-span tie-break depends on map iteration order (theoretical) | `lsp/internal/server/hover.go:59` |
| vscode | No activate-failure handling; no configurable server path; unbundled | `editors/vscode/extension.js` |
| testing | Zero unit tests for `ffi`, `stdlib`, `shared/source`, `shared/token` | those packages |

---

## What is genuinely good (do not rewrite)

- **`typesys` core** — proper occurs-check (`typesys/unify.go:92`), capture-avoiding substitution (`subst.go:43`), single structural transformer, rigid-var-vs-meta discipline.
- **Exhaustiveness** — a real Maranget usefulness algorithm, verified correct on nested/tuple/or-pattern/recursive/guarded cases. Bound entailment terminates on recursive bounds.
- **Codegen strategy** — real `go/ast` + `go/format`, **no global mutable state**, and **deterministic output** (every output-bearing map is sorted; verified byte-stable across 5 runs).
- **Driver** — textbook iterative-DFS topological sort with cycle *paths* in errors, correct temp-dir cleanup, no command injection, `-race` clean. The `.d.rei` codec is a careful, panic-free, round-trip-tested isomorphism (var identity preserved).
- **Mutability/places & `use` desugaring** — sound and well-tested.
- **LSP semantic tokens** — legend/delta/multi-line/UTF-16 encoding verified correct; strong unit + fuzz + concurrency (`-race`) tests.
- **The migration itself** — boundaries, dependency direction, and import rewrites are correct; no stale `rei/internal` imports anywhere; all 10 modules build & vet clean under the workspace.
- **The spec** — mature, normative, cross-referenced, no TODO holes.

---

## Remediation roadmap

1. **CI correctness gate (keystone).** Per-module `go build` + `go vet` + `gofmt -l` + `go test`; a scheduled fuzz job; and an **end-to-end `check → build → go build`** over every example, golden, and a fuzz corpus. Also: `go mod tidy` diff check and a `use`/`replace`/`require` consistency check. This converts every fix below into a permanent guarantee and would have caught the entire Critical cluster.
2. **Operator-properties table** (precedence + associativity + capability), shared by parser/formatter/sema → fixes #3, #4, #5, #6.
3. **One pattern-binding routine with per-arm scopes** → fixes #1, #2.
4. **Adopt `protocol.ServerHandler` + lifecycle integration test** → fixes #7, #20.
5. **Rune-aware lexer + byte→UTF-16 position conversion** → fixes #10, #11, and LSP columns.
6. **Explicit `Dir` + `modfile`-built `go.mod` in the driver** → fixes #16, #17.
7. **FFI variadics + opaque-with-reason** → fixes #18, #19.
8. **Module/doc hygiene sweep:** `go mod tidy`, uniform Go version, document `lsp` + reconcile the `replace` contradiction, fix `.gitignore`, regenerate `go.work.sum`, rewrite README → fixes #8, #21, #22, #23.
9. **Then the Mediums** (sema or-patterns #15, `where` validation #14, diagnostic carets, `derive(Show)` consistency) and a **unit-test pyramid** for `ffi`/`stdlib`/`typesys`/`codegen` (currently almost all coverage is E2E in `driver`/`cli`).

---

## Appendix — build/test status at review time

| Module | `go build`/`vet` | tests | notes |
|---|---|---|---|
| shared | clean | `diag` ok; `source`/`token` none | — |
| syntax | clean | lexer/parser ok; `ast` none | golden + fuzz present |
| typesys | clean | ok | thin but correct |
| ffi | clean | **none** | mapping exercised only via driver |
| stdlib | clean | **none** | — |
| sema | clean | ok | strong tables + fuzz |
| codegen | clean | ok (deterministic ×5) | mostly golden + E2E |
| driver | clean | ok; `-race` clean (12–22s) | heavy E2E |
| cli | clean | ok (testscript ×34) | thin, well-factored |
| lsp | clean *(workspace only)* | server ok; `-race` clean | `go.mod` incoherent off-workspace (#8) |

*From repo root, `go build ./...` / `go test ./...` do **not** work — there is no root module. Use per-module commands or add a workspace-aware task runner (see Roadmap #1).*

---

## Addendum — found during remediation (2026-06-27)

| # | Sev | Area | Problem | Location |
|---|-----|------|---------|----------|
| 24 | 🔴 | codegen | An **unused** ADT-payload match binding emits non-compiling Go. `match t { .A(n) -> 5 }` (n unused) emits `n := __m1.F0` with no use → `go build` → `declared and not used: n`. Another "well-typed Rei → non-compiling Go." | `codegen` con-field bind path (`bindConFields`) lacks the `_ = x` suppressor tuple binds already have |

**Fix #24 — DONE & verified green:** every ADT-payload match binding now routes through `bindPatternName`, which emits `name := …; _ = name` (the same suppressor the tuple-bind path already used), so an unused payload no longer trips Go's `declared and not used`. Applied uniformly to the constructor-field path (`bindConFields`), the record/record-variant field path (`bindFieldPat`), and the whole-value binder cases in the type-switch, value-switch, record, and if-let paths — all of which had the same latent bug. Composes with the #1 per-arm scoping (a shadowing arm whose payload IS used still emits the used name; an unused one is suppressed). Tests: codegen golden `testdata/codegen/unusedbind.{rei,go}` (unused / used / mixed multi-field / record-variant / nested) and a driver e2e case `unused-payload-binding` in `driver/codegen_gaps_test.go`. (Surfaced by the Workflow-1 adversarial verifier; orthogonal to #1's `undefined:x__N`.)

### Progress

- **Wave 1 (Criticals #1–#6) — DONE & verified green:** one shared operator-properties table (`syntax/ast/operators.go`) now drives the parser, the formatter (#5/#6, `Paren` transparent + associativity), and sema operator typing via the capability-obligation system (#3/#4); a single per-arm-scoped pattern-binding routine fixes #1/#2. Verification harness added: `Makefile` (`make verify`) + `scripts/e2e.sh` (compiles emitted Go for every example). No regressions, no weakened tests.

- **Wave 2 (LSP lifecycle & build coherence #7–#9, #20) — DONE & verified green:** the server now routes through `protocol.ServerHandler(s, jsonrpc2.MethodNotFoundHandler)` (`lsp/internal/server/server.go:101`), so an unknown **notification** (e.g. `didSave`) is dropped instead of being connection-fatal, and unknown requests return `-32601`; `Exit`/`shutdown` lifecycle and exit codes are implemented (`server.go:177`). `lsp/go.mod` now independently `require`s its `rei.dev/*` graph (#8), and the stray `lsp/test_hover.go` + `lsp/test_client.py` root `package main` files were removed (#9). No `go.mod` is incoherent off-workspace anymore.

- **Wave 3 (rune-aware lexer & parser recovery #10–#12) — DONE & verified green:** the lexer scans over runes (`utf8.DecodeRuneInString` + `unicode.IsLetter`/`IsDigit`, `syntax/lexer/lexer.go:97`), so UTF-8 source (`café`, `é日本`) lexes correctly and byte offsets stay the canonical span unit (with a byte→UTF-16 conversion in the LSP); chained tuple projection `t.0.1` parses (the `FLOAT`-after-`.` split). The parser has panic-mode recovery with synchronization sets, so a single stray token no longer cascades into 6–7 phantom diagnostics (#12).

- **Wave 4 (sema correctness/soundness holes #13–#15) — DONE & verified green:** unknown type-variable names are reported (`type alias … references undefined type variable …`, `sema/resolve.go:40`) instead of fabricating mismatched rigid vars (#13); `where`/embed capability references are validated through `resolveConstraint` (#14, `sema/methods.go:310`); or-patterns enforce P-Or — every alternative is checked in its own scope and must bind the same names at the same types (#15, `sema/check_adt.go:268`).

- **Wave 5 (driver/FFI ambient state & lossiness #16–#19) — DONE & verified green:** FFI resolution threads an explicit `Dir` into `packages.Config` (`ffi/ffi.go:145`) so the compiler never reads process cwd (#16); `go.mod` files are built with `golang.org/x/mod/modfile` (`driver/driver.go:105`), eliminating the duplicate-`replace` corruption (#17); Go variadics surface natively at the call site rather than being dropped (#18, `ffi/ffi.go:30`), and a partially-unmappable function stays opaque-with-reason instead of vanishing with a false "no exported function" message (#19).

- **Wave 6 (process / docs / build hygiene + Medium/Low tiers #21–#23, Medium, #24) — DONE & verified green:** README rewritten to the module layout; `.gitignore` now ignores the module-local `cli/rei`, `lsp/lsp`, `lsp/cmd/reilsp/reilsp` artifacts (#22); the `go.work` `use`/`replace`/inter-module-`require` sets agree and the design-doc `replace` contradiction is reconciled (#23). The Medium tier (pure structural satisfaction, exhaustiveness after late unification, symmetric operator inference, `derive(Show)` ↦ `reiShow`, width-aware `reiShow`, diagnostic-caret tab/multibyte/multi-line alignment, FFI loader caching, `context` cancellation, split `go build`+exec, centralized Go version) and the unused-payload-bind crash (#24) are all fixed with tests. Unit-test pyramid filled in for `ffi`/`stdlib`/`shared/source`/`shared/token`.

- **Roadmap #1 — CI keystone — DONE & verified green:** added `.github/workflows/ci.yml` (push + PR run `make build`/`vet`/`fmtcheck`/`test`/`e2e` = `make verify`, plus a per-module `golangci-lint` job, with Go 1.26 via `actions/setup-go` and build/module caching) and a separate **scheduled** (cron) job that runs each fuzzer briefly — `FuzzLex` (`syntax/lexer`), `FuzzParse` (`syntax/parser`), `FuzzCheck` (`sema`), `FuzzSemanticTokens` (`lsp/internal/server`) — `go test -run x -fuzz … -fuzztime 60s` per module. Added `.golangci.yml` (non-pedantic: govet + staticcheck/QF + ineffassign + unused + tuned errcheck; opinionated `ST1000` stylecheck disabled) and a `make lint` target wired through both. Ran the modernize/staticcheck sweep across all 10 modules and cleared every nit (`min`/`max`, `slices.Backward`/`ContainsFunc`, `range`-over-int, `maps.Copy`, `reflect.TypeFor`, `errors.AsType`, `atomic.Int64`, `reflect.Pointer`, QF1001/QF1002/QF1003 tagged-switch/De-Morgan, S1011 append-spread, the always-true `parseStmt` nil guard SA4023). Standing up the `FuzzCheck` gate immediately surfaced a latent **index-out-of-range panic** in the usefulness/exhaustiveness checker (`sema/exhaust.go`) on an over-arity constructor pattern (`match s { A(0) -> 0 }` where `A` is nullary): the query's sub-pattern columns were built from the pattern's arity while the column types came from the constructor's arity, so an over-arity pattern desynced `q` from `colTypes`. Fixed by normalizing the head's sub-patterns to *exactly* the constructor's field count in both directions (pad-with-wildcards when too few, drop the surplus when too many) — behavior-preserving for well-typed programs; the ill-typed input now reports clean arity/type diagnostics. Regression tests added (`sema/review_medium_test.go`) and the fuzz-discovered input retained as a corpus seed.

