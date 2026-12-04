# rei — the Go boundary

> **Status: normative.** This document is part of the rei language specification (`README.md`) and defines the **FFI boundary** between rei and Go in **rei v1**: Go package surfacing, directional nil-safe type and value marshaling, call-site variadics, `Dynamic`, explicit convention folding, and Go-side interop.
>
> Passages marked **Note** are non-normative. Everything outside `docs/spec/` is non-normative; where such a document disagrees with this specification, this specification governs.

rei compiles to Go source inside standard Go modules (`MODULES.md` §2). Importing a Go package requires zero annotations beyond `import "pkg"`; the compiler introspects `pkg`'s `go/types` scope and applies the deterministic type mapping below.

---

## 1. The nil-safety invariant

**Every nilable Go value entering rei is wrapped in `Option` (`nil ↦ None`).**

rei has zero `nil` inhabitants (`TYPING.md` §13). Inbound Go pointers (`*T`) surface as `Option<&T>` and Go `error` values surface as `Option<Error>`.

Multi-return Go signatures surface directly as tuples: `(T, error)` becomes `(T, Option<Error>)`, preserving both components when an API (such as `io.Reader.Read`) returns a valid payload alongside a non-nil error. Folding `(T, Option<Error>)` into `Result<T, Error>` is performed explicitly by standard-library functions (§7).

---

## 2. Surfacing an imported Go package

`import "pkg"` (`MODULES.md` §7) loads `pkg` via `go/packages` and surfaces its exported functions, package variables, constants, and named types:

- **Identifier casing (`lowerFirst`):** Exported Go functions, methods, constants, and variables have their initial Unicode rune lowercased (`Atoi` → `atoi`, `MustCompile` → `mustCompile`, `Second` → `second`). Code generation restores the original `GoName` on emission.
- **Keyword-safe struct fields:** Exported Go struct field names have their initial rune lowercased; if the resulting identifier matches an active or reserved rei keyword (`SYNTAX.md` §4), `_` is appended (`Type` → `type_`, `Return` → `return_`), mapping back to the original Go field name in generated Go.
- **Opaque-with-reason callables:** When an exported Go function or method mentions an unrepresentable parameter, result, or type-parameter constraint (§3), the import succeeds and registers the callable as **opaque** with a diagnostic reason. Referencing the package or calling sibling functions succeeds; calling the opaque function reports the exact offending parameter or result:

  ```
  cannot call pkg.fn: parameter 2 has unsupported type uintptr
  ```

---

## 3. Type mapping (Go ↔ rei)

| Go type | Position | Surfaced rei type | Notes |
|---|---|---|---|
| `int`, `int8`, `int16`, `int32` / `rune`, `int64` | any | `Int`, `Int8`, `Int16`, `Int32`, `Int64` | `rune` aliases `int32` in Go |
| `uint`, `uint16`, `uint32`, `uint64` | any | `Uint`, `Uint16`, `Uint32`, `Uint64` | exact width |
| `byte` / `uint8` | any | `Byte` | `byte` aliases `uint8` in Go |
| `float32`, `float64` | any | `Float32`, `Float` | IEEE-754 floats |
| `string`, `bool` | any | `String`, `Bool` | direct |
| untyped `const` (`int`, `float`, `string`, `bool`, `rune`) | package value | `Int`, `Float`, `String`, `Bool`, `Int32` | Go default constant types |
| `[]T` | any | `Slice<T>` | zero-copy shared backing slice |
| `map[K]V` | any | `Map<K, V>` | zero-copy Go map |
| `chan T`, `<-chan T`, `chan<- T` | any | `Chan<T>` | operated via `chan::*` (`PRELUDE.md` §4.5) |
| `*T` | **function/method parameter** | `&T` | outbound rei references are non-nil pointers |
| `*T` | **result or struct field** | `Option<&T>` | inbound nil-safe wrapping (`nil ↦ None`) |
| `error` | any | `Option<Error>` | `nil ↦ None`; `Error` is Go `error` (`PRELUDE.md` §2.2) |
| `()` (zero results) | function/method result | `Unit` | |
| `(A, B, …)` (2+ results) | function/method result | `(⟦A⟧, ⟦B⟧, …)` | element-wise nil-safe tuple; `(T, error)` ↦ `(T, Option<Error>)` |
| `any` / `interface{}` | any | `Dynamic` | boundary top type (§6) |
| `func(A…) R` | parameter, result, struct field, or package variable | `fn(⟦A⟧…) -> ⟦R⟧` | monomorphic, non-variadic, 0 or 1 non-`error` result; zero results ↦ `Unit` (§4.1) |
| `func(T, ...U)` | package fn or method | variadic `fn(⟦T⟧, ...⟦U⟧)` | call-site variadic (§5) |
| `func F[P C](…)` | package fn | generic `fn f(…) where p: κ` | constraints: `any` ↦ unbounded, `comparable` ↦ `Comparable`, `cmp.Ordered` ↦ `Ord` |
| named `struct` `pkg.S` | any | nominal `pkg::S` | literal-constructible over exported representable fields (§3.1) |
| named `interface` `pkg.I` | any | nominal `pkg::I` | structurally satisfied by foreign types (§3.2) |
| other named type `pkg.T` | any | nominal `pkg::T` | opaque value carrying its exported monomorphic method set |
| `[N]T`, `uintptr`, `complex64/128`, `unsafe.Pointer` | any | *(unrepresentable)* | triggers opaque-with-reason on callables; omitted on struct fields |

### 3.1 Foreign struct literals and field projection

A Go named type whose underlying type is `struct` surfaces as `pkg::S` together with its exported, representable fields:

- **Construction:** `pkg::S { f: e, … }` checks each supplied field against its surfaced rei type (supporting field punning and interface subsumption). Omitted fields are permitted and initialize to Go's zero value. Unrepresentable or unexported Go fields are omitted from the rei field list and remain zero-initialized.
- **Projection:** `s.f` (including auto-dereferencing through `&pkg::S`) projects the exported Go field.

### 3.2 Foreign interfaces and methods

Exported monomorphic methods on `T` and `*T` surface on `pkg::T` with lowercased names. When a parameter expects a Go non-empty interface `pkg::I`, any concrete foreign type `pkg::T` or reference `&pkg::T` whose surfaced non-opaque method signatures match `pkg::I`'s method set satisfies `pkg::I` structurally (`TYPING.md` §6).

---

## 4. Boundary marshaling shims

Code generation (`CODEGEN.md` §4) inserts minimal runtime shims at the FFI boundary:

- **Inbound call results (`foreigncall`):**
  - `Option<&T>` result wraps the Go pointer via `reiOption[T](p)` (`nil ↦ None`, `p ↦ Some(p)`).
  - `Option<Error>` result wraps the Go error via `reiOptErr(err)` (`nil ↦ None`, `err ↦ Some(err)`).
  - Non-nilable multi-return `(A, B, …)` packs via `reiTupleN(g(…))`.
  - Multi-return containing any `Option<&T>` or `Option<Error>` element binds temporary variables and wraps each nilable element into `TupleN`.
- **Outbound struct-field construction:** Writing an `Option<&T>` or `Slice<Option<&T>>` into a Go `*T` or `[]*T` struct field unwraps via `reiUnopt` / `reiUnoptSlice` (`None ↦ nil`, `Some(p) ↦ p`).

### 4.1 Function values

A rei function value of type `fn(τ̄) -> ρ` is the Go value `func(⟦τ̄⟧) ⟦ρ⟧` (`CODEGEN.md` §2.1). Its **Go-side type** `func(τ̄ᴳ) ρᴳ` takes each `τᵢᴳ` and `ρᴳ` from the type mapping of §3 and has zero results when `ρ = Unit`. Where the two types differ — `ρ = Unit`, or a parameter or result is marshaled — code generation adapts the value at the boundary:

- **Outbound (rei → Go)** — foreign call arguments, foreign struct-field initializers and assignments, and results returned to Go callbacks:
  ```go
  func(ȳ τ̄ᴳ) ρᴳ { return out(f(in(ȳ))) }   // ρ ≠ Unit
  func(ȳ τ̄ᴳ)    { f(in(ȳ)) }                // ρ = Unit
  ```
- **Inbound (Go → rei)** — foreign call results, foreign struct-field reads, package variables, and parameters received from Go callbacks:
  ```go
  func(x̂ ⟦τ̄⟧) ⟦ρ⟧      { return in(g(out(x̂))) }           // ρ ≠ Unit
  func(x̂ ⟦τ̄⟧) struct{} { g(out(x̂)); return struct{}{} }   // ρ = Unit
  ```

`in` and `out` are the inbound and outbound conversions of this section applied to each parameter and result, recursively for function-typed components.

- **Single evaluation:** The adapted expression is evaluated exactly once, at the point the adapter is created. A closure literal, a declared function, an adapter parameter, and a destructured multi-return component are called from the adapter body directly; every other expression is bound first: `func(v S) T { return adapter(v) }(⟦e⟧)`.
- **Procedure calls:** A call to a Go function or method with zero results has type `Unit` and translates as a Go procedure call (`CODEGEN.md` §4.1).

---

## 5. Variadic calls

A Go variadic function or method `func(T₁, …, Tₖ, ...U)` surfaces with `k` fixed parameters followed by variadic element type `U`.

At a call site `pkg::f(a₁, …, aₖ, u₁, …, uₘ)` (`m ≥ 0`), `a₁..aₖ` check against `T₁..Tₖ` and each `uⱼ` checks against `U` (including coercion into `Dynamic` when `U` is `any`). Code generation passes `u₁..uₘ` directly as positional arguments to the native Go variadic call `pkg.F(a₁, …, aₖ, u₁, …, uₘ)`.

---

## 6. `Dynamic` and checked downcasts

`Dynamic` represents Go's `any` (`interface{}`) and satisfies zero capability bounds (`TYPING.md` §5).

- **Upcast coercion (into `Dynamic`):** Every concrete rei type coerces implicitly to `Dynamic` in checking positions (`TYPING.md` §6): function/variadic arguments, `let x: Dynamic = e`, assignments, branch results, and slice elements. Elaboration records an explicit `coerce` node (`ELABORATION.md` §5.2), translated to `any(⟦e⟧)`.
- **Checked downcast (out of `Dynamic`):** Recovering a concrete type `τ` requires `as<τ>(e)` (`SYNTAX.md` §9.4), which checks `e ⇐ Dynamic` and synthesizes `Option<τ>`, evaluating at runtime via a comma-ok Go type assertion (`v, ok := x.(⟦τ⟧)` ↦ `Some(v)` or `None`).

---

## 7. Explicit convention folding

`PRELUDE.md` §4.1–§4.2 provides pure conversion functions for standard Go return idioms:

```
result::from_go  : fn((a, Option<Error>)) -> Result<a, Error>
result::from_err : fn(Option<Error>) -> Result<Unit, Error>
option::from_ok  : fn((a, Bool)) -> Option<a>
```

Example chaining a `(int, error)` Go call with `use`:

```rei
use n <- result::try(result::from_go(strconv::atoi(input)));
```

---

## 8. Calling exported rei from Go (`rei.dev/std/goffi`)

An `external` rei declaration (`MODULES.md` §6) compiles to an exported Go declaration in the package's generated Go source (`MODULES.md` §9, `CODEGEN.md` §2–§3):

- Exported functions `pub fn parse_id(s: String) -> Result<Int, Error>` compile to `func ParseId(s string) Result[int, error]`, where `Option` and `Result` alias `rei.dev/std/option.Option` and `rei.dev/std/result.Result`.
- An exported function or method of result type `Unit` has Go result type `struct{}` (`CODEGEN.md` §2.1): `pub fn close(&self) -> Unit` compiles to `func (self T) Close() struct{}`.
- Go callers bridge `result.Result[T, error]` and idiomatic `(T, error)` through `rei.dev/std/goffi` (`PRELUDE.md` §5.3):
  - `goffi.ToGo[T](r result.Result[T, error]) (T, error)` — returns `(v, nil)` on `ResultOk` and `(zero, err)` on `ResultErr`.
  - `goffi.Ok[T](v T) result.Result[T, error]` and `goffi.Err[T](e error) result.Result[T, error]` — construct `Result` values from Go.
- Any rei record or ADT whose exported Go methods match a Go interface (including `Error() string` from `fn error(&self) -> String`) satisfies that Go interface directly with zero wrapper overhead.
