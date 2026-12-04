# rei — protocol laws and interchange form

> **Status: non-normative.** Toolchain protocol specification for intermediate representations. [`docs/spec/`](../spec/README.md) defines language semantics; [`IR.md`](IR.md) §2 and §5.4 track implementation status.

Three compiler representations act as **value protocols** connecting decoupled producers and consumers:

| Protocol | Specification | Producer → Consumer |
|---|---|---|
| surface IR | [`SURFACE_IR.md`](../spec/SURFACE_IR.md) | `parser` → `typecheck`, `elaborate`, `reilsp` |
| core IR | [`CORE_IR.md`](../spec/CORE_IR.md) | `elaborate` → `core.Lint`, `codegen` |
| package interface | [`MODULES.md`](../spec/MODULES.md) §8 | compiled package → downstream `typecheck` |

---

## 1. Protocol laws

For a protocol's encoder `enc` and decoder `dec`:

1. **Round-trip identity (`dec ∘ enc = id`):** Decoding an encoded well-formed value yields a value structurally equal to the original, guaranteeing zero hidden pointer identity or cross-phase mutable solver state.
2. **Canonical encoding (`enc ∘ dec = id`):** Every well-formed value has a single deterministic textual encoding suitable for golden snapshot comparison and content hashing.
3. **Consumer invariance (`C(dec(enc(M))) = C(M)`):** Every consumer `C` produces identical output given a round-tripped value (`codegen.Translate` emits byte-identical Go source; `typecheck` produces identical schemes and diagnostics).

---

## 2. Canonical S-expression wire form

Values serialize as S-expression text `(head element*)` built from symbol, quoted-string, and integer atoms:

- **Schema derivation:** Each node serializes as `(node-name field₁ … fieldₙ)` following the canonical field order in its specification document.
- **Fixed arity:** Absent optional fields emit `#f`, fixing list arity per node head.
- **String atoms:** Escapes use `\"`, `\\`, `\n`, `\t`, `\r`, and `\xNN`. Core strings carry decoded byte values; surface literal lexemes carry raw source text (`SURFACE_IR.md` §2.4).

### 2.1 Declared field elision

An encoder may accept an explicit **elision set** replacing designated metadata fields with `#f`. Decoding reconstructs a value equal to the original modulo the elided fields.

The standard elision set is **`spans`**, omitting `[start, end)` byte-offset spans on `rei.dev/surface` nodes so recorded parser snapshots remain stable under whitespace edits.

---

## 3. Conformance obligations

Each of the three protocols satisfies protocol completeness when:

1. Both `enc` and `dec` are implemented.
2. Round-trip identity, canonicity, and consumer invariance are verified by automated tests.
3. One shared S-expression lexical/structural codec backs `ir/surface`, `ir/core`, and `ir/iface`.
