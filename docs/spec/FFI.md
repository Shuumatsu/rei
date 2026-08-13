# rei — the Go boundary

> **Status: normative.** This document is part of the rei language specification (`README.md`) and defines the **shim layer** between rei and Go: how a Go package is surfaced to rei, how values cross in each direction, and what rei exports to Go. It specifies **rei v1**.
>
> Passages marked **Note** are non-normative. Everything outside `docs/spec/` is non-normative; where such a document disagrees with this specification, this specification governs.

rei compiles to Go and lives inside a Go module (`MODULES.md` §2), so Go is not a foreign platform reached through a declaration file — it is the same program. The boundary this document defines is therefore narrow, and it is a boundary of **types**, not of calling conventions. Nothing at it is annotated: `import "fmt"` is all a program writes, and the mapping of §3 does the rest.

---

## 1. What the boundary does

**The boundary does nil-safety, and nothing else.**

Its one transform is to keep `nil` out of rei: every nilable Go value is wrapped in `Option` (`nil → None`), losslessly. This **cannot be skipped**: rei has no `nil`.

It does **not** fold Go's calling conventions. A `(T, error)` is surfaced as the *tuple* `(T, Option<Error>)`, never auto-folded to `Result<T, Error>`. The reason is fidelity: a Go API may return a meaningful value *and* an error — `io.Reader.Read` returns `(n>0, io.EOF)` — and folding to `Result` would discard one. Folding a nil-safe shape into the idiomatic `Result`/`Option` is the **standard library's** job, done explicitly (§7), so a library that deviates from convention is never silently mis-marshaled.

The mapping of §3 is deterministic on the Go type language, with no per-package special case.

---

## 2. Importing a Go package

`import "pkg"` (`MODULES.md` §7) surfaces every export of the Go package `pkg` as a rei declaration, under the mapping of §3. A Go export's leading capital is lowercased on import (`Read` → `read`), and the name maps back on emission.

A call of an imported Go member is a `foreigncall` (`CORE_IR.md` §1.2), the only core node that names an entity of the target language. It names it by import path; the Go selector is `MODULES.md` §9.

**Opaque surfacing.** A Go construct that does not map cleanly becomes **opaque**: it can be held and passed, but not inspected. The import still succeeds.

**Opaque with reason.** A function or method whose signature has a part with no rei representation — an unrepresentable parameter or result type such as `uintptr` or `unsafe.Pointer`, or an unsupported generic constraint — is surfaced **opaque-with-reason**, not dropped. The import succeeds and the name resolves; *calling* it is a precise error naming the offending part:

```
cannot call os.foo: parameter 2 has unsupported type uintptr
```

never the misleading "package has no exported function". A sibling with a representable signature in the same package is unaffected and callable.

---

## 3. Type mapping (Go → rei)

| Go | rei | notes |
|---|---|---|
| `int` `int64` `uint32` … `float32/64` | `Int` `Int64` `Uint32` … `Float32`/`Float` | full width set; `Int` = `int`, `Float` = `float64` |
| `string` `bool` `byte` `rune` | `String` `Bool` `Byte` `Int32` | Go's `rune` *is* `int32`, so the two are indistinguishable |
| `[]T` | `Slice<T>` | zero-copy: a rei `Slice<T>` **is** a Go `[]T` (shared backing array, Go aliasing/mutable semantics); `nil → []` |
| `[N]T` | *(unsupported)* | a fixed array is a value type (copied, fixed length), not interchangeable with `[]T`; surfaced as a clear "unsupported type" error, never a silent copy or miscompile |
| `map[K]V` | `Map<K, V>` | `nil → empty` |
| `*T` | `Option<&T>` | `nil → None`; else a reference, no copy |
| `error` | `Option<Error>` | `nil → None`; `Error` is the prelude open interface (= Go `error`) |
| `(T, error)` | `(T, Option<Error>)` | a tuple — fold with `result::from_go` if value-XOR-error |
| `(*T, error)` | `(Option<&T>, Option<Error>)` | a tuple — nothing discarded |
| `(T, bool)` (comma-ok) | `(T, Bool)` | a tuple — fold with `option::from_ok` |
| `(A, B, …)` | `(A, B, …)` | tuple |
| `interface { M() … }` | `interface { m() … }` | rei interface (open); a nil interface → `None` |
| `any` / `interface{}` | `Dynamic` | the top of the boundary (§6) |
| `chan T` (`<-chan` / `chan<-`) | `Chan<T>` (recv / send variants) | |
| `func(A) B` | `fn(A) -> B` | a func returning `(B, error)` is surfaced raw; the caller folds |
| `func(T, ...U)` (variadic) | a variadic call `f(t, u₁, u₂, …)` | a **call-site** feature, not a `Slice<U>` parameter (§5) |
| `struct { X int }` (exported fields) | record `pkg::S { x: Int }` | literal-constructible |
| `struct` with unexported fields | opaque `pkg::S` | constructed via the package's functions |
| `type Celsius float64` (defined) | nominal `pkg::Celsius` | distinct from `Float`; methods surface |
| `const ( A = iota; … )` | values of a nominal type | open ⇒ a `match` requires a wildcard |
| `func F[T any](…)` (Go generic) | generic `fn f(…)` | Go constraints → rei `where` bounds |
| method `func (r T)` / `func (r *T)` | `fn m(self)` / `fn m(&mut self)` | value vs. pointer receiver |

---

## 4. Marshaling

Each nilable Go leaf is wrapped so no nil enters rei-typed code; a multi-return packs into a tuple, wrapping each element:

```
Go *T      ↦   Option<&T>       nil ↦ None ; else Some(&*p)
Go error   ↦   Option<Error>    nil ↦ None ; else Some(e)
Go (A, B)  ↦   (⟦A⟧, ⟦B⟧)        each element wrapped as above
```

The wrapping is a **shim**, and it is explicit in the program: it is the `coerce` node elaboration inserts (`ELABORATION.md` §5.2, `CORE_IR.md` §1.5). All nil ingress to a rei program is confined to these shims, which is what makes `TYPING.md` §13 guarantee 3 — no rei-nil-dereference — a property of the whole language and not only of rei-authored code.

---

## 5. Variadic calls

A Go variadic `func(T, ...U)` is a **call-site** feature, not a `Slice<U>` parameter. The surfaced signature marks the function variadic and carries `U` as its trailing element type.

A call `f(t, u₁, u₂, …)` checks the fixed leading parameters positionally, then each of zero or more trailing arguments against `U`, with the coercion of §6 — so a `...any` element `Dynamic` accepts any value. Code generation emits the trailing arguments **directly** into the native Go variadic call, `pkg.F(t, u₁, u₂)`: no intermediate list and no `xs...` spread.

Together with §6 this makes the everyday `fmt` calls work: `fmt::println("hello")`, `fmt::println("a", "b")`, `fmt::println(1, "two", true)` (mixed types coerce to `Dynamic`), `fmt::println()` (zero variadic arguments), and `fmt::printf("n=%d\n", 7)` (a fixed format plus a variadic argument).

---

## 6. `Dynamic`

`Dynamic` is the rei view of Go's `any`/`interface{}`, and the top of the boundary. It satisfies no capability (`TYPING.md` §2).

Because in Go every value is assignable to `any`, **every** rei type coerces *into* `Dynamic` in argument and assignment position: `let d: Dynamic = 5`, `let s: Dynamic = "hi"`, and passing an `Int`, `String` or `Bool` where a `Dynamic` parameter is expected all check. The coercion is a `coerce` node in core and the identity in Go, which auto-boxes the value. This is sound: the boxed `any` holds exactly that concrete value.

The reverse direction is **never** implicit. Recovering a concrete type out of a `Dynamic` requires the checked downcast `as<T>(d) : Option<T>` (`SYNTAX.md` §9.4, `CORE_IR.md` §1.2), which yields `None` on a failed assertion.

---

## 7. Convention folding

The standard library turns a nil-safe shape into the idiomatic `Result`/`Option` when the API truly follows the convention. This is a library function applied explicitly, never an implicit step of the boundary:

```
result::from_go  : (a, Option<Error>) -> Result<a, Error>     // value XOR error
result::from_err : Option<Error>      -> Result<Unit, Error>  // a bare error
option::from_ok  : (a, Bool)          -> Option<a>            // comma-ok
```

e.g. `use n <- result::try(result::from_go(strconv::atoi(s)))`. A library that deviates — returning a value *alongside* an error, or a bool that is not comma-ok — is served by destructuring the raw tuple directly, with no convention assumed.

---

## 8. Exporting rei to Go

The mapping of §3 inverts. An exported `pub fn` (`MODULES.md` §6) is an ordinary Go function of the corresponding Go signature, with one case decided by the error type. For `-> Result<T, E>`:

- `E : Error` (an error type) ⇒ the idiomatic `func F(…) (T, error)`; the boundary converts `Ok(v) → (v, nil)` and `Err(e) → (zero, e)`.
- `E` not a Go error ⇒ the `Result[T, E]` struct; Go callers use `.IsOk()` / `.Value()` / `.Err()`.

A rei type whose method set covers a Go interface satisfies that interface structurally, in **both** directions. This is the same structural rule that governs satisfaction of rei's own interfaces (`TYPING.md` §5, `E-Iface`), not a special FFI case.
