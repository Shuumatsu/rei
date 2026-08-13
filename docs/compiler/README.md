# rei — compiler design

> **Status: non-normative.** These documents describe **the compiler**: how it is structured, what its representations cost and buy, and where it does not yet do what the language specification says. None of them constrains what a rei program means — `docs/spec/` does that, and where the two disagree, the specification governs.

`docs/README.md` maps this directory against the other two.

---

## The documents

| Document | Covers |
|---|---|
| [`ARCHITECTURE.md`](ARCHITECTURE.md) | modules, packages by phase, the dependency graph, the driver, testing tiers, the bootstrap |
| [`IR.md`](IR.md) | why the two IRs are shaped as they are — reified trees over side-tables, the elaboration boundary, why the well-formedness check runs in production — and where the implementation diverges from `CORE_IR.md` and `SURFACE_IR.md` |
| [`PROTOCOL.md`](PROTOCOL.md) | the laws an IR satisfies as a protocol between phases, and the s-expression interchange form both are written in |

`IR.md` §6 is the live conformance-defect list: each entry cites the specification section it violates. It is the closest thing to a work queue for the compiler core.

Two related documents live outside this directory: `REVIEW.md` at the repository root (a full architectural review, with a priority table) and `bootstrap/compiler/codegen/FINDINGS.md` (what writing the compiler in rei revealed about rei).
