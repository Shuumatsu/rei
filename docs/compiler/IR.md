# rei — intermediate representations

> **Status: non-normative.** Design companion to [`SURFACE_IR.md`](../spec/SURFACE_IR.md), [`CORE_IR.md`](../spec/CORE_IR.md), [`MODULES.md`](../spec/MODULES.md) §8, and [`PROTOCOL.md`](PROTOCOL.md). Where this document and [`docs/spec/`](../spec/README.md) differ, [`docs/spec/`](../spec/README.md) governs.

The compiler bridges source text and Go 1.27 through closed, immutable intermediate representations:

```
surface IR ──elaborate(⇝)──▶ core IR (typed) ──translate(⟦·⟧)──▶ Go 1.27 source ──go build──▶ binary
```

| Representation | Go module | Primary invariant | Consumers |
|---|---|---|---|
| **surface IR** ([`SURFACE_IR.md`](../spec/SURFACE_IR.md)) | `rei.dev/surface` | **Syntactic fidelity** — preserves every source construct and `[start, end)` byte span | `typecheck`, `elaborate`, `reilsp` |
| **core IR** ([`CORE_IR.md`](../spec/CORE_IR.md)) | `rei.dev/core` over `rei.dev/types` | **Semantic uniformity** — sugar-free, position-free calculus carrying solved types on every node | `core.Lint`, `codegen` |
| **package interface** ([`MODULES.md`](../spec/MODULES.md) §8) | `rei.dev/iface` over `rei.dev/types` | **Boundary encapsulation** — deterministic `.d.rei` summary of external package exports | `typecheck`, `depresolve` |

---

## 1. Reified semantic facts in `rei.dev/core`

`compiler/typing/elaborate` materializes all semantic decisions directly into `rei.dev/core` nodes so `compiler/backend/codegen` operates as a pure structural fold:

| Semantic decision | Reified core representation |
|---|---|
| expression & pattern type | `core.Typed` embedded on every `Expr` and `Pattern` |
| `$` application and `\|>` pipeline | `core.App` / `core.Dispatch` / `core.ForeignCall` |
| `use p̄ <- f(ā); rest` | `core.App` / `core.Dispatch` with trailing `core.Lam` |
| contextual `.C` and bare constructors | `core.Con` / `core.ConPat` carrying resolved `core.ConRef` |
| identifier and `::` path resolution | `core.Var` carrying `core.Symbol` (`SymLocal`, `SymParam`, `SymTopFn`, `SymBuiltin`, `SymCrossPkg`) |
| reference projection auto-deref | explicit `core.Unary{Op: Deref}` layers |
| `Dynamic` boxing | explicit `core.Coerce` |
| generic call instantiation | `core.TypeArgs` (`Explicit` slice or `core.Elided`) |
| `debug::printf` format string | interleaved `[seg₀, val₁, seg₁, …]` arguments |

---

## 2. Value-protocol discipline

Treating each representation as a serializable value protocol (`PROTOCOL.md`) enforces strict phase decoupling:
- `rei.dev/types` contains zero solver pointers (`Meta`), guaranteeing structural equality (`types.Equal`).
- `rei.dev/iface` round-trips losslessly through `.d.rei` (`iface.Load(iface.Emit(M)) == M`).
- `compiler/layering` guarantees `backend/codegen` has zero compile-time access to `surface`, `typecheck`, or `ffi`.

---

## 3. Six responsibilities of `compiler/typing/elaborate`

`elaborate` (`ELABORATION.md`) lowers `(surface.Module, Resolver, Info)` to `core.Module`:

1. **Name resolution** — maps identifiers and `::` paths to `core.Symbol` and associated functions to `Owner_fn`.
2. **Type zonking** — converts solver types to `rei.dev/types` via `typing/types.Solved` and erases `(e : τ)` ascriptions.
3. **Sugar elimination** — rewrites `|>`, `$`, `use`, `if let`, `lv op= e`, destructuring closure parameters, and field puns.
4. **Explicit deref & coercion insertion** — materializes projection auto-dereferences (`Unary{Op: Deref}`) and `Dynamic` boxing (`Coerce`).
5. **Dispatch & constructor normalization** — separates `App`, `Dispatch`, and `ForeignCall`; η-expands constructor and instance-method values; normalizes record-variant fields to declared positional order.
6. **Literal decoding & foreign shape synthesis** — decodes numeric/string/byte literals into `core.Value`, splits `debug::printf` format holes, and populates `Module.Foreign` for imported rei types.

---

## 4. Core well-formedness checking (`core.Lint`)

`core.Lint` (`ir/core/lint.go`, `CORE_IR.md` §3) verifies non-nil solved types, resolved symbol kinds, variant existence, `Let` irrefutability, and `Assign` / `&mut` place mutability directly over `core.Module` without consulting surface AST state.

---

## 5. Open implementation conformance items

Four concrete engineering items remain tracked to bring the implementation to 100% mechanical alignment with [`docs/spec/`](../spec/README.md) and [`PROTOCOL.md`](PROTOCOL.md):

### 5.1 `Uint8` capability registration (`TYPING.md` §5)

`compiler/typing/typecheck/entail.go` registers `Int`..`Int64`, `Uint`, `Uint16`..`Uint64`, `Byte`, `Float`, `Float32`, and `String` in `baseCaps`, omitting `"Uint8"`. Adding `"Uint8": orderedCaps` aligns `Uint8` with `TYPING.md` §5.

### 5.2 Nominal single-type declarations (`SYNTAX.md` §9.1, `CORE_IR.md` §1.1)

`ir/surface.AliasBody` and `ir/core.NewtypeBody` define the representation for nominal `type Name = Type` declarations (distinct from transparent `using Name = Type`), while `typecheck.collectType`, `elaborate.typeDecl`, and `codegen.typeDecl` currently implement `RecordBody` and `SumBody` exclusively.

### 5.3 Production `core.Lint` wiring and `ForeignCall` case (`CORE_IR.md` §3)

`core.Lint` runs in `ir/core/lint_test.go` and `compiler/core_pipeline_test.go`. Adding the `*ForeignCall` arm in `ir/core/lint.go` (`linter.expr`) and invoking `core.Lint` in `compiler/driver.go` and `compiler/project.go` over a `LintEnv` populated with `Module.Foreign` completes production boundary verification.

### 5.4 Structured cross-package type identity and unified S-expression codecs (`PROTOCOL.md` §3)

Cross-package types currently store qualified Go selector strings (`"pkg.Type"`) inside `types.Con.Name` and `core.ForeignType.Name`. Carrying structured `(Module, Name)` pairs and sharing one fixed-arity S-expression codec across `ir/surface`, `ir/core`, and `ir/iface` completes `PROTOCOL.md` §3 conformance.
