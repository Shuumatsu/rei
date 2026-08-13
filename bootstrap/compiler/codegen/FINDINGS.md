# Compiler findings — discovered while writing the rei codegen

A running log of rei compiler bugs / limitations and the FFI work done while
building a code generator *in rei* (`rei.bootstrap/compiler`, packages
`types`/`core`/`codegen`): it lowers the rei **core IR → real `go/ast` →
`go/format`**, the intended architecture (docs/compiler/ARCHITECTURE.md §2). The `codegen` package
compiles, its rei unit suite passes (`rei run bootstrap/compiler/codegen`), and
its *emitted* Go is `go build` + `go vet` + `gofmt` clean.

## Language gotchas hit while authoring the codegen in rei (not bugs, but sharp edges)

- **A leading `&` on a statement's own line is read as infix bitwise-and.** ✅ FIXED.
  Root cause: newline-significant statements with a line-continuation heuristic
  (SYNTAX.md §7c clause 2) — a line beginning with a binary operator continued the
  previous line, and `&` is a binary operator, so `let x = …` followed by `&ast::Foo{…}`
  glued as `x & …`. Resolved by adopting Rust-style statement termination: newlines are
  now insignificant whitespace and statements are terminated by `;` (SYNTAX.md §1, §7c;
  the whole continuation heuristic was deleted). Write `let x = …;` and `&ast::Foo{…}` on
  the next line is its own take-reference statement — no `let`-binding workaround needed.
  (`;` is mandatory, so as in Rust a *forgotten* `;` before a `&`/`-`/`*` line still
  continues the expression; but that is now an explicit omission, not silent reliance on
  newline layout.)
- **A rei empty slice is a non-nil Go slice.** `([] : Slice<T>)` lowers to
  `[]T{}`, never `nil`; rei cannot produce a nil slice. Go APIs that distinguish
  nil from empty need the field *omitted* instead — e.g. `ast.CaseClause.List`
  must be nil for `default:`; an empty non-nil list prints the malformed `case :`.
  **Workaround:** omit the field so Go zero-values it to nil (`default_case`).
- **`match`→type-switch needs an emitted `default: panic`.** Not a compiler issue
  — a self-inflicted codegen bug, noted because it's easy to miss: an exhaustive
  rei `match` has no wildcard, but the Go type-switch it lowers to needs a
  `default: panic("unreachable")` or Go rejects the function ("missing return").
  CODEGEN.md §4/§7 mandate exactly this.


## Stream status

### Stream 2 — rei↔Go FFI for `go/ast` ✅ implemented (ffi + sema + codegen; ffi/sema/codegen/driver/cli suites green)

`FFI.md` §3 ("an exported-field Go struct is a literal-constructible rei
record") and cross-FFI structural satisfaction were unimplemented. Implemented:

- **`ffi`**: `ForeignType` now carries `Fields` (exported struct fields:
  rei-name→Go-name + type), `IsStruct`, `IsInterface`; `surfaceNamed` walks
  struct fields and flags interfaces; the package loader surfaces **every**
  exported named type (not only those a function mentions) so all `go/ast`
  nodes are constructible.
- **`ffi`**: a `*T` **parameter** now surfaces as `&T` (not `Option<&T>`) — the
  nil-safety wrap guards values flowing *into* rei; an argument flows out and a
  rei reference is never nil. (Results keep `Option<&T>`.)
- **`sema`**: foreign record construction `pkg::T { f: v }` and field access
  `e.f` (`foreign_records.go`); structural satisfaction across the FFI so a
  concrete Go type (or `&` of one) satisfies a foreign Go interface
  (`foreign_iface.go`) — `&ast.BasicLit <: ast.Expr`, `&bytes.Buffer <: io.Writer`.
- **`codegen`**: emits `pkg.T{GoField: v}` / `e.GoField` with surfaced Go names.

Exit test (passes): a rei program builds `1 + 2` as a `*ast.BinaryExpr` and
`format.Node`s it to `"1 + 2"`.

Follow-ups found while building real nodes (all fixed):
- **Keyword field names.** Many go/ast fields are named for a construct
  (`Return`/`Type`/`If`/…); their lower-cased rei name is a keyword. The FFI now
  escapes those with a trailing `_` (`return_`, `type_`), mapping back via GoName.
- **Construction marshaling (the shim).** A `*T` struct **field** stays
  `Option<&T>` (nil-safe reads), so *building* one needs the reverse marshal
  `Option<&T> → *T` / `Slice<Option<&T>> → []*T` (None → nil). codegen emits
  `reiUnopt`/`reiUnoptSlice` for foreign-struct construction. (A `*T` **parameter**
  is `&T` and needs none.) This is the only structural glue the boundary needs to
  *build* a Go struct.

Builder pipeline (passes): rei builders construct `func answer() int { return 1 + 2 }`
and `go/format` renders it.

### Finding — a match-arm binding that shadows a same-package function is not renamed

`match e { .Index { recv, index } -> goast::index(...) }` — the field binding
`index` shadows the same-package function `goast::index` (lowered to a bare Go
`index`), and codegen emits the call `index(...)` resolving to the *local*:
`cannot call index (variable of type core.Expr): core.Expr is not a function`.
`CODEGEN.md` §5 renames shadowing `let`s to fresh Go names; a **match-arm
pattern binding** that shadows a top-level/same-package function is not renamed
(nor is the call qualified), so it captures. **Workaround:** don't name a binding
after a function in scope (`index: idx`).

### Stream 1 — native rei cross-package interface ✅ implemented (sema + codegen; all suites green)

`codegen` consumes `core`/`types` cross-package (one module, three packages). Fixed:
- **§7 (sema)** a `package.rei` type alias `pub using T = sib::T` now promotes the
  sibling's record/ADT/interface **structure** into the package interface
  (`resolveTypeReexports`), not an opaque alias — so importers can construct and
  destructure it.
- **§8 (codegen)** a same-package type alias **promotes** (no duplicate / recursive
  `type T = T`).
- **§9 (codegen)** a cross-package rei type used in *type position* (a struct
  field) now registers its package import.

Exit test (passes): `codegen` imports `core`+`types`, builds a `core::Expr` with a
`types::Type`, destructures `core::ExprKind` — compiles, runs, prints `42`.

---

The string-concat prototype + cross-package probe findings below are kept as a
record; the live architecture is `core IR → go/ast → go/format`.

---

## 1. List patterns `[] | [head, ..tail]` are not recognized as exhaustive

**Symptom.** A `match` on a `List<τ>` covering both the empty and cons shapes is
rejected as non-exhaustive; a `_` wildcard arm is required.

```rei
fn sum(xs: List<Int>) -> Int {
    match xs {
        []             -> 0
        [head, ..tail] -> head + sum(tail)
        // error: non-exhaustive match on List<Int> unless a `_` arm is added
    }
}
```

**Assessment.** `[]` and `[head, ..tail]` partition `List<τ>` exactly (nil vs.
cons), so this is genuinely exhaustive. `TYPING.md` §9.2 only enumerates ADTs,
Bool, and the infinite scalar domains; lists aren't listed, so the checker
appears to fall back to "infinite domain ⇒ wildcard required". Either lists
should be treated as the two-constructor (nil/cons) ADT they are for
exhaustiveness, or the spec should state the wildcard requirement explicitly.
**Workaround:** add a dead `_ ->` arm to every list match.

---

## 2. Non-exhaustive-match diagnostic misattributed across files

**Symptom.** A non-exhaustive list match in `doc.rei` was reported at
`main.rei:31:5` — a file/line that does not exist (`main.rei` is ~22 lines). The
caret pointed at a blank line.

**Assessment.** Position mapping for this diagnostic crosses file boundaries in a
multi-file package build, anchoring to the wrong file (and a past-EOF line). The
underlying error was real; only its location was wrong. Front-end diagnostics are
supposed to report true `.rei` positions (README "Diagnostics").

---

## 3. `let _ = e` emits an invalid `_ = ⟦e⟧` for void / multi-value calls

**Symptom.** Discarding the result of a call with `let _ =` generates Go that does
not compile when the lowered call yields zero or more-than-one Go values:

```rei
let _ = os::exit(0)    // → `_ = os.Exit(0)`     : "os.Exit(0) (no value) used as value"
let _ = print_int(5)   // → `_ = fmt.Println(5)` : "1 variable but fmt.Println returns 2 values"
```

`os::exit(0)` and `print_int(5)` as **bare statements** compile fine; only the
`let _ =` discard form breaks.

**Assessment.** `let _ = e` is lowered uniformly to a single-LHS Go assignment
`_ = ⟦e⟧`. That is invalid when `⟦e⟧` is a void Go call (`os.Exit`) or a builtin
that lowers to a multi-value Go call (`print_int` → `fmt.Println`, which returns
`(int, error)`). The discard of a `Unit`-typed expression should lower to an
**expression statement** (evaluate for effect, bind nothing), matching
`CODEGEN.md` §5 ("`_` lowers to Go `_` **or to a discard temporary when a value
must be evaluated for effect**"). Note `let _ = fmt::println(...)` (the FFI path,
which returns a wrapped rei tuple value) *does* work — the bug is specific to
zero/multi-value lowerings reaching the `_ =` form. **Workaround:** call
void/`print_*` effects as bare statements, not via `let _ =`.

---

## 4. A sibling function used as a first-class value (`file::fn`) does not resolve

**Symptom.** Referencing a sibling file's `pub fn` *unapplied* — as a value to
pass to a higher-order function — fails to resolve, though *calling* it is fine:

```rei
// a.rei
pub fn wrap(s: String) -> String { s }

// b.rei
list::map(xs, a::wrap)        // error: undefined name "a"
list::map(xs, |x| a::wrap(x)) // OK
```

**Assessment.** `SYNTAX.md` §7d says an unapplied path member is a first-class
function value (`list::map(Counter::get)`), and `MODULES.md` §5 says a path "may
resolve to a value or function". That holds for `Type::method` and for
*same-file* top-level functions used bare, but a **sibling-file** `file::fn` used
as a value reports `undefined name "<file>"` — the resolver seems to treat the
path head as a value name here rather than a file namespace, only in
value (non-call) position. **Workaround:** eta-expand into a closure
`|x| file::fn(x)`. (This one is pervasive when writing functional rei across
files — every `list::map(xs, other_file::f)` must be wrapped.)

---

## 5. Same-named functions in different files get their *signatures* cross-wired (serious) — ✅ FIXED

**Fix.** Root cause: `sema.Info.FnScheme` (a function's resolved scheme, consumed
only by codegen) was keyed by **bare name**, so the driver's `mergeInfos`
collapsed two files' same-named functions (last wins) and codegen zipped one
`FnDecl`'s params with the other's scheme. Now keyed **file-qualified**
(`sema.FnSchemeKey(file, name)` + `sema.MergeFnSchemes`); `codegen.fn` looks it up
by `(curStem, name)` (falling back to bare for a single unmerged module, where no
collision is possible). Regression: `driver/cross_file_fnsig_test.go`. All suites
green. `a::dup` → `func a_dup(x int) int`, `b::dup` → `func b_dup[A any](xs []A, ys []A) []A`.

**Symptom (original).** Two `pub fn` of the same name in different files of one package
produce correctly *file-qualified* Go names, but one inherits the **other's whole
signature** (type parameters, parameter types, result type) while keeping its own
body. The generated Go does not compile.

```rei
// doc.rei
pub fn concat(parts: List<Doc>) -> Doc { .Concat(parts) }     // NOT generic; -> Doc
// util.rei
pub fn concat(xs: List<a>, ys: List<a>) -> List<a> { ... }    // generic; -> List<a>
```

Generated Go:

```go
func doc_concat[A any](parts []A) []A {   // ← stole util_concat's [A any] / []A / []A signature
	return DocConcat{parts}               //   body is doc::concat's (correct), so it won't compile
}
func util_concat[A any](xs []A, ys []A) []A { ... }
```

**Assessment.** This is a split-brain in the package-wide name table introduced by
the "file-qualify on collision" work (`git log`: *"package-wide name table —
file-qualify on collision"*, *"full cross-file type collisions"*). The
collision-resolved **name** is keyed per-declaration (good: `doc_concat` vs.
`util_concat`), but the **signature/type-parameters** are keyed by the *original*
name `concat`, so both pick up one declaration's scheme. Symptoms are arbitrary
Go type errors at the call sites and in the cross-wired body. It is silent at the
rei level (`rei check` passes — the rei types are correct); it only blows up in
the emitted Go. **Workaround:** never reuse a function name across files in one
package. (Renaming `util::concat` → `util::append` fixes it.)

This is the most consequential finding: cross-file name collisions are exactly
what a multi-file package invites, and the failure is invisible until `go build`.

---

## Cross-MODULE consumption is the input-side blocker (codegen must consume `bootstrap/core`)

The codegen package is meant to consume the layered IR (`typeslib` → `corelib`).
Three distinct bugs make a separate package unable to consume another rei
module's types with full structure:

### 7. Imported types surface OPAQUE — no fields, not an ADT (even with a `package.rei` facade)

```rei
// consumer importing rei.bootstrap/corelib:
match e.kind { ... }   // error: type core.Expr has no fields
.Lit { .. } -> ..      // error: constructor pattern .Lit used against non-ADT type
```
Adding `bootstrap/core/package.rei` with `pub using Expr = core::Expr` does **not**
help. Root cause (`sema/modules.go` `exportedIface`): a `pub using T = file::T`
re-export is recorded as an **alias** (`iface.Aliases`), but the underlying
record/ADT *definition* (its fields/variants) is package-internal and is **never
placed in `iface.Records`/`iface.ADTs`** — so the consumer holds a dangling alias
to an invisible type. A type **directly** `pub`-declared in `package.rei` fares
better (it lands in Records/ADTs), but then hits #8/#9.

### 8. A same-package `pub using T = file::T` re-export DUPLICATES the Go type decl

With the facade in place, `corelib`'s own generated Go fails:
`Symbol redeclared in this block` (emitted once for `core.rei`, once for the
re-export). MODULES §9 says a same-package re-export must **promote** the
underlying declaration (no extra Go), not re-emit it.

### 9. A rei module built as a TRANSITIVE dependency loses its own imports

Building `codegenlib` → `corelib` → `typeslib`, the generated `corelib.go`
references `types.Symbol` etc. but emits no `import` for `typeslib`:
`../mod1/corelib.go: undefined: types`. The scratch-workspace materialization of
a transitive rei dependency drops its import set.

**Net:** consuming `bootstrap/core` from a *separate* package is blocked by
#7–#9. The fixes belong in `sema` (#7: re-export must carry structure; #8:
promote not duplicate) and `driver`/`codegen` (#9: emit transitive imports).
Until then, a separate codegen package cannot pattern-match the core IR.

---

## 6. A user function named after a Go builtin (`append`) breaks lowerings that use that builtin

**Symptom.** Defining `fn append(...)` emits a Go `func append(...)` that shadows
the predeclared `append`. The list-spread lowering `[head, ..tail]` emits
`append([]T{head}, tail...)` using the predeclared `append`, which now resolves
to the user function:

```
./main.go:973:10: cannot use ... in call to non-variadic append
```

**Assessment.** rei lowers `[x, ..rest]` through Go's predeclared `append`
(`CODEGEN.md` §4 / codegen prelude). A user function whose emitted Go name
equals a predeclared identifier the code generator *itself* depends on
(`append`, and likely `len`, `cap`, `make`, `copy`, `new`, `delete`, `panic`)
shadows it in package scope and breaks that lowering. Codegen should emit its
builtin uses unshadowably, or mangle user names that collide with predeclared
identifiers it relies on. **Workaround:** don't name rei functions after Go
predeclared identifiers (renamed `append` → `cat`).
