# rei — code generation

> **Status: normative.** This document is part of the rei language specification (`README.md`) and defines **translation** (`compiler/backend/codegen.Translate`): the total fold `⟦·⟧` from the core IR (`CORE_IR.md`) to Go 1.27 source code, which defines the **dynamic semantics** of **rei v1**.
>
> Passages marked **Note** are non-normative. Everything outside `docs/spec/` is non-normative; where such a document disagrees with this specification, this specification governs.

```
source ──parse──▶ surface IR ──elaborate(⇝)──▶ core IR ──translate(⟦·⟧)──▶ Go 1.27 source ──go build──▶ binary
                  SURFACE_IR.md                CORE_IR.md
```

**Dynamic semantics principle.** The runtime behavior of a well-typed rei program `P` is the execution behavior of the Go 1.27 program `⟦elaborate(P)⟧` under the Go language specification.

---

## 1. Translation overview

`Translate(m *core.Module, pkgName string)` folds exclusively over `rei.dev/core` and `rei.dev/types`, constructing a `go/ast` syntax tree formatted with `go/format`. Where Go assigns identical runtime semantics to two syntactic forms (such as eliding `(*p).F` to `p.F` on struct field selection), code generation emits the idiomatic Go spelling.

---

## 2. Type and constraint translation (`⟦τ⟧`)

| Core type (`rei.dev/types`) | Go 1.27 type (`⟦τ⟧`) |
|---|---|
| `Int`, `Int8`, `Int16`, `Int32`, `Int64` | `int`, `int8`, `int16`, `int32`, `int64` |
| `Uint`, `Uint8`, `Uint16`, `Uint32`, `Uint64`, `Byte` | `uint`, `uint8`, `uint16`, `uint32`, `uint64`, `byte` |
| `Float`, `Float32` | `float64`, `float32` |
| `String`, `Bool`, `Unit` | `string`, `bool`, `struct{}` |
| `Dynamic`, `Error` | `any`, `error` |
| `Slice<τ>` | `[]⟦τ⟧` |
| `&Slice<τ>`, `&mut Slice<τ>` | `[]⟦τ⟧` (Go slice headers already alias backing storage; `&`/`*` on `Slice` erase) |
| `&τ`, `&mut τ` (`τ` non-`Slice`) | `*⟦τ⟧` (mutability verified in core; erased here) |
| `Map<κ, τ>` | `map[⟦κ⟧]⟦τ⟧` |
| `Chan<τ>` | `chan ⟦τ⟧` |
| `(τ₀, …, τ_{n-1})` | `TupleN[⟦τ₀⟧, …, ⟦τ_{n-1}⟧]` (emitted on demand: `struct { F0 T0; … }`) |
| `fn(τ̄) -> τ` | `func(⟦τ̄⟧) ⟦τ⟧` |
| `Option<τ>`, `Result<τ, ε>` | `Option[⟦τ⟧]`, `Result[⟦τ⟧, ⟦ε⟧]` (type-aliased to `rei.dev/std/option` and `rei.dev/std/result`) |
| Nominal `D<τ̄>` or interface `I<τ̄>` | `GoName(D)[⟦τ̄⟧]` (or `sel.D[⟦τ̄⟧]` for cross-package types; `[…]` omitted when nullary) |
| Type parameter `Var(a)` | `Exported(a)` (`a` → `A`, `elem_ty` → `ElemTy`) |

### 2.1 Representation uniformity

`⟦·⟧` is compositional: each rei type has exactly one Go type, and every expression of type `τ` translates to a Go expression of type `⟦τ⟧`. `Unit` is an ordinary type under this rule: `⟦fn(τ̄) -> Unit⟧ = func(⟦τ̄⟧) struct{}`, and every function declaration, method, interface method signature, closure, and function value of result type `Unit` has Go result type `struct{}`. A function value therefore keeps one Go type under instantiation of a type parameter to `Unit` (`fn(a) -> b` at `b = Unit` is `func(A) B` at `B = struct{}`).

Go signatures with zero results exist only at the Go boundary: the entry point (§3.3), Go procedure calls (§4.1), and function values crossing the FFI (`FFI.md` §4.1).

### 2.2 Capability constraints (`goConstraint`)

Each `core.TypeParam{Name: a, Bounds: caps}` lowers to Go type-parameter constraint `Exported(a) C`:
- `Ord` ↦ `cmp.Ordered` (imports `"cmp"`)
- `Comparable`, `Eq`, `Hash` ↦ `comparable`
- `Error` ↦ `error`
- User interface `I<σ̄>` ↦ `GoName(I)[⟦σ̄⟧]`
- `Show`, `Clone`, or empty bounds ↦ `any`
- Multiple distinct Go constraint terms `C₁, …, Cₖ` (`k ≥ 2`) combine into `interface { C₁; …; Cₖ }`.

---

## 3. Declaration translation

Identifier casing and cross-file collision qualification follow `MODULES.md` §9 (`exported`, `goSafe`, `qualType`, `topValueGoName`).

### 3.1 Records and ADTs

- **Record (`RecordBody`):**
  ```go
  type D[Ā constraints] struct {
      Field1 ⟦τ₁⟧
      Field2 ⟦τ₂⟧
  }
  ```
- **Sum type (`SumBody`):** Emits a sealed Go interface `D` containing an unexported marker method `isD()` plus the signatures of all non-generic instance methods defined on `D`, followed by one struct per variant `DV`:
  ```go
  type D[Ā constraints] interface {
      isD()
      M(⟦τ̄⟧) ⟦τ_r⟧
  }
  type DC1[Ā constraints] struct { F0 ⟦τ₀⟧; F1 ⟦τ₁⟧ }      // positional variant (IsRecord == false)
  type DC2[Ā constraints] struct {}                         // niladic variant
  type DC3[Ā constraints] struct { Width ⟦τ₀⟧; Height ⟦τ₁⟧ } // record variant (IsRecord == true)
  func (DC1[Ā]) isD() {}
  func (DC2[Ā]) isD() {}
  func (DC3[Ā]) isD() {}
  ```

### 3.2 Derived ordering and equality (`derive`)

- **Equality (`==`, `!=`):** Go `==` compares structs and interface values structurally. When comparing values of an ADT or interface type, both operands are boxed to the interface type `I(⟦e₁⟧) == I(⟦e₂⟧)` so dynamic variant tags compare safely.
- **Ordering (`derive(Ord)`):**
  - On a **record** `R`: emits `reiCmp_R[Ā](a R[Ā], b R[Ā]) int` comparing fields lexicographically in declaration order via `cmp.Compare` (or nested `reiCmp_*` for nested `derive(Ord)` types).
  - On an **ADT** `D`: emits `reiRank_D[Ā](s D[Ā]) int` (returning the 0-based declaration index of `s`'s variant) and `reiCmp_D[Ā](a D[Ā], b D[Ā]) int` (comparing variant ranks first, then fields lexicographically within matching variants).
  - Relational operators `a <op> b` (`<`, `<=`, `>`, `>=`) on a `derive(Ord)` type lower to `reiCmp_T(⟦a⟧, ⟦b⟧) <op> 0`.

### 3.3 Functions, Go 1.27 generic methods, interfaces, and aliases

- **Functions (`FnDecl`):** `func GoName[Ā constraints](x̂ ⟦τ̄⟧) ⟦τ_r⟧ { … }`.
- **Entry point:** In `package main` (`MODULES.md` §2), `fn main() -> Unit` emits the Go entry point `func main() { … }` with zero Go results, lowering its body with `bare` placement (§4.1). A reference to `main` as a value emits the inbound adapter `func() struct{} { main(); return struct{}{} }` (`FFI.md` §4.1).
- **Record methods (`ImplDecl` on a record `R`):** Emit directly as Go 1.27 methods, supporting method-level type parameters `[B̄ any]`:
  ```go
  func (self R[Ā])  M[B̄ any](x̂ ⟦τ̄⟧) ⟦τ_r⟧ { … }   // self or &self  → value receiver
  func (self *R[Ā]) M[B̄ any](x̂ ⟦τ̄⟧) ⟦τ_r⟧ { … }   // &mut self      → pointer receiver
  ```
  Method dispatch `e.m(ē)` on a record emits `⟦e⟧.M[⟦B̄⟧](⟦ē⟧)` (dropping leading owner type arguments already bound by the receiver).

  In a `&self` method the Go receiver holds the receiver value, and `self : &R` denotes a reference to it: `self` emits `&self`, while `*self`, `self.f`, and `self.m(ē)` use the Go receiver directly.
- **ADT methods (`ImplDecl` on an ADT `D`):** Because a Go interface cannot be a method receiver, each method body is emitted once as a shared free function `reiM_D_m` taking `self D[Ā]` first, accompanied by per-variant Go 1.27 delegating methods:
  ```go
  func reiM_D_m[Ā constraints, B̄ any](self D[Ā], x̂ ⟦τ̄⟧) ⟦τ_r⟧ { … }
  func (self DV[Ā]) M[B̄ any](x̂ ⟦τ̄⟧) ⟦τ_r⟧ { return reiM_D_m[Ā, B̄](self, x̂) }
  ```
  Non-generic methods on `D` (`B̄ = ∅`) appear in `D`'s Go interface and dispatch via `⟦e⟧.M(⟦ē⟧)`; generic methods on `D` (`|B̄| > 0`, which Go forbids inside `interface` definitions) dispatch directly to `reiM_D_m[⟦Ā⟧, ⟦B̄⟧](⟦e⟧, ⟦ē⟧)`.
- **Self loops:** A function, record method, or ADT shared function whose body contains a self tail call emits that body as a loop (§4.5).
- **Interfaces (`InterfaceDecl`):** Emit as `type I[Ā] interface { Embeds…; MethodSigs… }`.
- **Aliases and value re-exports:** `AliasDecl` emits `type Name[Ā] = ⟦Target⟧`; `ReexportDecl` emits `var GoName = ⟦Target⟧`.

---

## 4. Expression, statement, and control-flow translation

### 4.1 Tail placement vs. value IIFEs

Go `if`, `switch`, and `{ … }` blocks are statement forms. Code generation threads a **placement** (`return`, `assignTo(varName)`, or `bare` statement-for-effect) into tail positions of function bodies, `let` initializers (`let x = if …` when `x` does not occur free in the RHS), and outer control-flow branches, avoiding unnecessary closure allocations. When `If`, `Match`, or a multi-statement `Block` appears inside an arbitrary expression sub-term, it wraps in an immediately invoked function literal `func() ⟦τ⟧ { … }()`.

Function, method, and closure bodies lower with `return` placement; a block without a result expression places `struct{}{}`.

The placement a `FnDecl` or `Method` body lowers with — `return`, or `bare` for the entry point (§3.3) — is that declaration's **body placement**. It reaches the body's result expression, and from an expression it reaches each branch of an `If`, each arm body of a `Match`, and the result expression of a `Block`. The expressions it reaches are the declaration's **tail positions**. Closure bodies and IIFEs lower with a `return` placement of their own, so their contents are outside the tail positions of the enclosing declaration.

A **Go procedure call** is a call whose Go form yields no `struct{}` value: a `ForeignCall` of result type `Unit` (a Go function or method with zero results) or a diagnostic intrinsic (§5). It is a statement form:

| Placement | Emitted Go |
|---|---|
| `bare` | `call` |
| `return` | `call; return struct{}{}` |
| `assignTo(x)` | `call; x = struct{}{}` |
| expression sub-term | `func() struct{} { call; return struct{}{} }()` |

Under `bare` placement every other expression emits as a Go expression statement when it is a call (`App`, `Dispatch`, `ForeignCall`), emits nothing when it is a literal, and otherwise emits `_ = ⟦e⟧`.

### 4.2 Expressions

- **Literals (`Lit`):** Integer and byte values render in base 10; float values render with `strconv.FormatFloat` (appending `".0"` if neither decimal point nor exponent is present, preserving floating-point Go constant semantics); strings quote via `strconv.Quote`; booleans emit `true`/`false`; `Unit` emits `struct{}{}`.
- **Variables and calls (`Var`, `App`):** Resolve local shadow-renamed identifiers (`§5`), top-level package identifiers, cross-package `sel.Exported(name)` references, or prelude intrinsics (`§5`), instantiating `[⟦τ̄⟧]` when `TyArgs.Explicit()` holds.
- **Closures (`Lam`):** `func(x̂ ⟦τ̄⟧) ⟦τ_r⟧ { … }`.
- **Records, updates, tuples, slices:**
  - `Record`: `D[…]{ Field: ⟦val⟧, … }`.
  - `RecordUpd`: IIFE copying `⟦Base⟧` into temporary `__mN`, assigning each updated field `__mN.Field = ⟦val⟧`, and returning `__mN`.
  - `Con`: `DV[…]{ ⟦Args⟧… }` (positional composite literal matching declared variant field order).
  - `SliceLit`: `[]⟦τ_e⟧{ ⟦Elems⟧… }`, wrapped in `append(lit, ⟦Tail⟧...)` when `Tail != nil`.
  - `Slice`: `⟦Recv⟧[⟦Lo⟧:⟦Hi⟧]`, with `⟦Hi⟧ + 1` when `Inclusive == true`.
  - `Select` / `TupleField`: elides one explicit `Unary{Op: Deref}` on the receiver (`selBase`) so `(*r).Field` emits cleanly as `r.Field`.
- **`Coerce` and `Downcast`:** `Coerce` to `Dynamic` emits `any(⟦X⟧)`; interface widenings emit `⟦X⟧` directly. `Downcast` `as<τ>(x)` emits an IIFE testing `if v, ok := ⟦x⟧.(⟦τ⟧); ok { return OptionSome[⟦τ⟧]{v} }` and returning `OptionNone[⟦τ⟧]{}` otherwise.
- **`ForeignCall`:** Emits `sel.GoName(⟦Args⟧…)` wrapped with `reiOption`, `reiOptErr`, `reiTupleN`, or a multi-return nil-wrapping IIFE per `FFI.md` §4, adapting function-typed arguments and results per `FFI.md` §4.1. A `ForeignCall` of result type `Unit` is a Go procedure call (§4.1).

### 4.3 Statements (`Let`, `Assign`, `ExprStmt`)

- **`Let`:**
  - `let _ = e` emits `_ = ⟦e⟧`.
  - `let x = e` pins its explicit Go type `var x̂ ⟦τ⟧ = ⟦e⟧` when `τ` is an interface-backed type (`ADT`, `Option`, `Result`, `Error`, `Dynamic`, or user interface) or a non-default numeric width (anything other than `Int` or `Float`); otherwise it emits `x̂ := ⟦e⟧`.
  - Irrefutable tuple, record, single-variant constructor, and `as` patterns bind through a temporary `__mN` and project fields recursively (`bindIrrefutable`).
  - Unused local bindings (permitted in rei, rejected by `go build`) append `_ = x̂` whenever `x` does not occur free in the remainder of the enclosing block.
- **`Assign`:** Emits `⟦LValue⟧ = ⟦Value⟧`.
- **`ExprStmt`:** Lowers with `bare` placement so non-tail `if`/`match`/blocks emit plain Go statements.

### 4.4 Four-path `match` compilation

Before lowering a `Match`, `distributeOr` expands `OrPat` nodes at arbitrary nesting depth into their cartesian product of `OrPat`-free patterns in source order. `Match` then selects one of four Go representations:

1. **General `if`-chain (`chainMatch`):** Selected whenever any arm carries a `Guard`, a `SlicePat`, an `AsPat`, or a nested refutable pattern (`ConPat` or `LitPat` below depth 0). Binds the scrutinee once, emits comma-ok variant assertions (`v, ok := path.(DV[…])`), slice length checks (`len(path) == k` or `len(path) >= k`), and literal equality tests into sequential `if` statements, terminating with `panic("unreachable: non-exhaustive match")` unless an unconditional arm already closed the chain.
2. **Go type-switch (`typeSwitch`):** Selected for unguarded shallow ADT matches (`switch __mN := ⟦scrut⟧.(type) { case DV[…]: … }`), appending `default: panic("unreachable: non-exhaustive match")` when no wildcard/bind arm is present.
3. **Direct irrefutable destructuring (`irrefutableMatch`):** Selected for single-arm unguarded matches over `TuplePat`, `RecordPat`, `BindPat`, or `WildcardPat`.
4. **Go value-switch (`valueSwitch`):** Selected for unguarded scalar literal matches (`switch ⟦scrut⟧ { case lit1, lit2: … }`), appending the unreachable `default` clause when needed. A binder arm lowers to the `default` clause; when one is present the scrutinee binds once to a temporary `__mN`, which the switch tests and the binder arm reads (`x̂ := __mN`).

### 4.5 Self tail calls

A **self call** of a declaration is a call whose argument types and result type equal the declaration's parameter types and result type, in one of two forms:

- For a `FnDecl` `f` (a top-level function or an associated function): an `App` whose callee is `Var(f)`.
- For a `Method` `m` of owner `D`: a `Dispatch` of `m` whose receiver has type `D<ā>`, `&D<ā>`, or `&mut D<ā>` at the owner's own type parameters.

A self call in a tail position (§4.1) is a **self tail call**. A declaration containing one emits its Go parameters under fresh names (§5) and its body as a loop that binds the parameters anew on every iteration:

```go
func f(x̂₀ ⟦τ̄⟧) ⟦τ_r⟧ {
	for {
		x̂ := x̂₀
		…
	}
}
```

Each self tail call `f(ē)` emits `x̂₀ = ⟦ē⟧; continue`: one tuple assignment evaluating every argument in source order before any parameter changes, then the jump. The per-iteration bindings `x̂` are the variables the body and its closures refer to, so a closure created in one iteration keeps that iteration's parameter values. The loop binds exactly the parameters that occur free in the body.

For a method, the receiver joins the loop parameters when a self tail call names a receiver other than `self`. The emitted receiver value matches the Go receiver type: `*⟦e⟧` for a reference-typed receiver expression under a value receiver, `&⟦e⟧` for a non-reference receiver expression under a pointer receiver, and `⟦e⟧` otherwise.

In the entry point, the loop body ends with `return` on every path that completes without a self tail call.

Every self call outside the tail positions, and every call to another declaration, emits as an ordinary Go call.

---

## 5. Prelude intrinsics, `use`, and lexical shadowing

- **Shared `Option` / `Result` and `use` combinators:** Modules referencing `Option` or `Result` import `rei.dev/std/option` or `rei.dev/std/result` and emit local Go type aliases (`type Option[A any] = option.Option[A]`, etc.). Calls to `option::map`, `option::then`, `option::or`, `result::map`, `result::try`, and `result::map_err` — including `use` blocks elaborated into trailing-closure calls (`ELABORATION.md` §4) — emit `option.Then[…](⟦e⟧, func(x̂ ⟦τ⟧) … { … })` and `result.Try[…](⟦e⟧, func(x̂ ⟦τ⟧) … { … })` with explicit type arguments where needed.
- **Inlined runtime helpers (`reilib_*`):** `slice::*`, `map::*`, `chan::*`, and FFI folding functions (`result::from_go`, `result::from_err`, `option::from_ok`) emit dedicated generic `reilib_<mod>_<fn>` helpers on demand.
- **Diagnostic intrinsics:** `print_int` and `print_string` lower to `fmt.Println(…)`. `debug::print` and `debug::printf` write to `os.Stderr.WriteString(…)` using reflection-backed `reiShow` formatting values in rei syntax. Each application is a Go procedure call (§4.1); an intrinsic referenced as a value η-expands to `func(x̂ ⟦τ̄⟧) struct{} { call; return struct{}{} }`.
- **Lexical shadowing:** Re-declaring a variable name already bound in the current Go lexical scope allocates a fresh Go identifier `name__1`, `name__2`, … while updating the scope map so subsequent references resolve to the innermost binding. A binding whose Go name equals the target of an enclosing `assignTo` placement (§4.1) allocates a fresh identifier the same way, keeping the target visible to every assignment the placement emits. The Go parameters of a self loop (§4.5) draw their names from the same sequence.

---

## 6. Translation guarantees

Over every core module satisfying `CORE_IR.md` §3:

1. **Go 1.27 validity:** Every emitted `.go` file parses, formats cleanly via `go/format`, and compiles without error under Go 1.27 (`go build`).
2. **Unreachability of synthesized panics:** Exhaustiveness checking (`TYPING.md` §9.2) guarantees that synthesized `default: panic("unreachable: non-exhaustive match")` branches never execute.
3. **Nil-freedom:** Non-Slice references are backed by live variables, and inbound Go pointers/errors pass through `reiOption` / `reiOptErr` shims (`FFI.md` §4).
4. **Cross-package type identity:** Aliasing `Option` and `Result` to `rei.dev/std` ensures values of `Option` and `Result` interoperate seamlessly across compiled package boundaries.
5. **Constant-stack self tail calls:** A self tail call (§4.5) transfers control without growing the Go stack, so a chain of self tail calls of any length runs in constant stack space.
