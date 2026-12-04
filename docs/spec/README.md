# rei — language specification

> **Status: normative.** The documents in this directory define **rei v1**: what a program may say, and what it means. Where code and this specification disagree, this specification governs. Passages marked **Note** are non-normative, as is everything outside this directory.

rei is pre-v1. Every language change lands **here first**.

---

## 1. Architecture of the specification

rei is specified across two intermediate representations connected by total, semantics-preserving transforms. The surface IR captures a program as written; the core IR captures its resolved, desugared typed calculus; translation to Go 1.27 defines its dynamic execution semantics.

```
   source text
        │
        │  parse              SYNTAX.md        lexical structure and concrete grammar
        ▼
   surface IR                 SURFACE_IR.md    positioned abstract syntax as written
        │
        │  check              TYPING.md        bidirectional typing, capabilities, exhaustiveness
        │  elaborate          ELABORATION.md   type-directed desugaring and resolution
        ▼
   core IR                    CORE_IR.md       solved typed calculus with explicit coercions
        │
        │  translate          CODEGEN.md       dynamic semantics by translation to Go 1.27
        ▼
   Go source ──go build──▶ binary
```

Three cross-cutting specifications supply the environment and boundary rules used across the pipeline:

- [`PRELUDE.md`](PRELUDE.md) — built-in scalar and composite types, ambient `Option`/`Result`/`Error` definitions, bare constructors, prelude namespaces, and `rei.dev/std`.
- [`MODULES.md`](MODULES.md) — Go-module roots, directory packages, file namespaces, three-tier visibility, `package.rei` facades, `using` aliases, `.d.rei` package interfaces, and Go symbol naming.
- [`FFI.md`](FFI.md) — Go package surfacing, directional nil-safe type and value marshaling, variadic calls, `Dynamic`, explicit convention folding, and Go-side interop.

---

## 2. The documents

| Document | Defines |
|---|---|
| [`SYNTAX.md`](SYNTAX.md) | lexical tokens, disambiguation rules, operator precedence, concrete EBNF |
| [`SURFACE_IR.md`](SURFACE_IR.md) | surface AST node inventory, spans, fidelity fields, program identity |
| [`PRELUDE.md`](PRELUDE.md) | predeclared types, constructors, functions, prelude namespaces, `rei.dev/std` |
| [`MODULES.md`](MODULES.md) | modules, packages, files, visibility tiers, imports, `.d.rei` interfaces, Go naming |
| [`FFI.md`](FFI.md) | Go package imports, nil-safety shims, variadics, `Dynamic`, `goffi` |
| [`TYPING.md`](TYPING.md) | type well-formedness, capability entailment, subsumption, typing judgments, places |
| [`ELABORATION.md`](ELABORATION.md) | surface-to-core mapping, sugar elimination, auto-deref, coercion insertion, normalization |
| [`CORE_IR.md`](CORE_IR.md) | core AST, solved type language, decidable well-formedness (`✓`), totality |
| [`CODEGEN.md`](CODEGEN.md) | dynamic semantics via translation `⟦·⟧` from core IR to Go 1.27 |

**Reading order.** By language surface: `SYNTAX.md` → `PRELUDE.md` → `TYPING.md` → `MODULES.md` → `FFI.md`. By semantic pipeline: `SURFACE_IR.md` → `TYPING.md` → `ELABORATION.md` → `CORE_IR.md` → `CODEGEN.md`.

---

## 3. Conventions

- **Grammar notation** follows `SYNTAX.md`: terminals in `"quotes"`, grouping `( )`, repetition `*` and `+`, optional `?`, alternation `|`.
- **Judgment notation** follows `TYPING.md` §1, extended for core verification in `CORE_IR.md` §3.
- `e ⇝ e'` denotes an elaboration rewrite (`ELABORATION.md`); `⟦·⟧` denotes Go translation (`CODEGEN.md`).
- Passages marked **Note** provide non-normative design rationale.

---

## 4. Implementation-defined surface

- **Diagnostic wording.** Which programs are rejected is normative across `SYNTAX.md`, `TYPING.md`, `MODULES.md`, and `FFI.md`; exact diagnostic phrasing and formatting are implementation-defined.
