# Compiler findings — discovered while writing `bootstrap/codegen` in rei

A running log of rei compiler bugs / limitations hit while building a code
generator *in rei*. Each entry: symptom, minimal repro, assessment.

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
cons), so this is genuinely exhaustive. `STATICS.md` §9.2 only enumerates ADTs,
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
`DYNAMICS.md` §5 ("`_` lowers to Go `_` **or to a discard temporary when a value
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

**Assessment.** `GRAMMAR.md` §7d says an unapplied path member is a first-class
function value (`list::map(Counter::get)`), and `MODULES.md` §5 says a path "may
resolve to a value or function". That holds for `Type::method` and for
*same-file* top-level functions used bare, but a **sibling-file** `file::fn` used
as a value reports `undefined name "<file>"` — the resolver seems to treat the
path head as a value name here rather than a file namespace, only in
value (non-call) position. **Workaround:** eta-expand into a closure
`|x| file::fn(x)`. (This one is pervasive when writing functional rei across
files — every `list::map(xs, other_file::f)` must be wrapped.)

---

## 5. Same-named functions in different files get their *signatures* cross-wired (serious)

**Symptom.** Two `pub fn` of the same name in different files of one package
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

## 6. A user function named after a Go builtin (`append`) breaks lowerings that use that builtin

**Symptom.** Defining `fn append(...)` emits a Go `func append(...)` that shadows
the predeclared `append`. The list-spread lowering `[head, ..tail]` emits
`append([]T{head}, tail...)` using the predeclared `append`, which now resolves
to the user function:

```
./main.go:973:10: cannot use ... in call to non-variadic append
```

**Assessment.** rei lowers `[x, ..rest]` through Go's predeclared `append`
(`DYNAMICS.md` §4 / codegen prelude). A user function whose emitted Go name
equals a predeclared identifier the code generator *itself* depends on
(`append`, and likely `len`, `cap`, `make`, `copy`, `new`, `delete`, `panic`)
shadows it in package scope and breaks that lowering. Codegen should emit its
builtin uses unshadowably, or mangle user names that collide with predeclared
identifiers it relies on. **Workaround:** don't name rei functions after Go
predeclared identifiers (renamed `append` → `cat`).
