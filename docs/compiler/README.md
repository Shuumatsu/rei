# rei — compiler design

> **Status: non-normative.** These documents specify the architecture, representation invariants, and interchange protocols of the Go implementation of the rei compiler. [`docs/spec/`](../spec/README.md) defines the language normatively and governs wherever the two differ.

[`docs/README.md`](../README.md) indexes this directory alongside [`docs/spec/`](../spec/README.md).

---

## Documents

| Document | Covers |
|---|---|
| [`ARCHITECTURE.md`](ARCHITECTURE.md) | workspace modules, package DAG, orchestration driver, fused checking/elaboration, testing tiers, experimental bootstrap |
| [`IR.md`](IR.md) | reified representations, the elaboration boundary, `core.Lint` verification, and open specification conformance items |
| [`PROTOCOL.md`](PROTOCOL.md) | value-representation laws and canonical S-expression wire encoding across `ir/surface`, `ir/core`, and `ir/iface` |
