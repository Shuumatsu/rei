package core

import (
	"fmt"
	"strings"

	"rei.dev/types"
)

// LintEnv is the resolution context Lint needs to verify the "resolved"
// invariant. It is deliberately minimal so core stays free of any dependency on
// typecheck/ffi; the real elaborator Resolver satisfies it.
type LintEnv interface {
	// VariantExists reports whether cr names a real ADT variant or record
	// constructor.
	VariantExists(cr ConRef) bool
	// VariantCount is how many variants cr's owning type has. A constructor pattern
	// is irrefutable only at 1 (CORE_IR.md §3.5).
	VariantCount(cr ConRef) int
}

// VariantSet is a LintEnv backed by the constructors of each owning type.
type VariantSet struct {
	byType map[string]map[string]struct{}
}

func NewVariantSet() *VariantSet {
	return &VariantSet{byType: map[string]map[string]struct{}{}}
}

// Add records that ty declares variant.
func (v *VariantSet) Add(ty, variant string) {
	vs := v.byType[ty]
	if vs == nil {
		vs = map[string]struct{}{}
		v.byType[ty] = vs
	}
	vs[variant] = struct{}{}
}

func (v *VariantSet) VariantExists(cr ConRef) bool {
	_, ok := v.byType[cr.Ty][cr.Variant]
	return ok
}

func (v *VariantSet) VariantCount(cr ConRef) int { return len(v.byType[cr.Ty]) }

// ModuleEnv is the Σ a module carries itself: the variants its own sum types declare, plus
// those of the imported types whose shape it records (CORE_IR.md §1.6). It is what makes
// well-formedness answerable from the module alone (§3.7).
func ModuleEnv(m *Module) *VariantSet {
	env := NewVariantSet()
	for _, d := range m.Decls {
		td, ok := d.(*TypeDecl)
		if !ok {
			continue
		}
		if sb, ok := td.Body.(*SumBody); ok {
			for _, v := range sb.Variants {
				env.Add(td.Name, v.Name)
				if td.Stem != "" {
					env.Add(td.Stem+"."+td.Name, v.Name)
				}
			}
		}
	}
	for _, ft := range m.Foreign {
		for _, v := range ft.Variants {
			env.Add(ft.Name, v.Name)
		}
	}
	return env
}

// Lint decides the well-formedness of CORE_IR.md §3 over a module and returns every
// violation. A clean module is fully typed, resolved, mutability-sound (§3.4), and free
// of sugar — the last structurally, since the sugar node kinds do not exist here. env is
// required: the constructor judgments have no meaningful answer without one.
//
// Invariant (4), "no solver state", is structural rather than checked: core's type
// language has no unsolved form (§2.2.1) and a TypeArgs vector is complete or Elided
// (§2.3), so there is nothing left for Lint to decide.
//
// Non-conformance (docs/compiler/IR.md §6.2): §4.3 wants Lint on the production path. Σ is
// reachable from the module through ModuleEnv, but the prelude's constructors are not in
// the module, so a caller still seeds them, and no production caller runs Lint yet.
func Lint(m *Module, env LintEnv) []error {
	l := &linter{env: env}
	for _, d := range m.Decls {
		l.decl(d)
	}
	return l.errs
}

type linter struct {
	env  LintEnv
	g    scope // Γ (CORE_IR.md §3.2), threaded so mut(lv) is decidable — see place.go
	errs []error
}

func (l *linter) errf(format string, args ...any) {
	l.errs = append(l.errs, fmt.Errorf(format, args...))
}

// inFrame runs body with ps bound as immutable locals in a fresh Γ frame. Parameters are
// imm (TYPING.md §11, D-Fn); a parameter of reference type is still a mutable place
// through its deref, which mut(lv) handles.
func (l *linter) inFrame(ps []Param, body func()) {
	l.g.push()
	defer l.g.pop()
	for _, p := range ps {
		l.g.bind(p.Name, false)
	}
	body()
}

// typed checks a principal type: it must be present. Whether it is *solved* is not
// a question Lint can ask — core's type language has no unsolved form (§2.2.1). The label
// is assembled only on failure, so the clean walk allocates nothing for it.
func (l *linter) typed(t types.Type, what ...string) {
	if t == nil {
		l.errf("%s: nil type", strings.Join(what, ""))
	}
}

// typedNode is typed for a node that names itself in the diagnostic.
func (l *linter) typedNode(t types.Type, node any) {
	if t == nil {
		l.errf("%T: nil type", node)
	}
}

// signature checks that a callable's parameters and result all carry a type; what names it
// in a diagnostic ("fn answer", "method push").
func (l *linter) signature(what string, ps []Param, result types.Type) {
	for _, p := range ps {
		l.typed(p.Ty, what, " param ", p.Name)
	}
	l.typed(result, what, " result")
}

func (l *linter) decl(d Decl) {
	switch d := d.(type) {
	case *FnDecl:
		l.signature("fn "+d.Name, d.Params, d.Result)
		if d.Body != nil {
			l.inFrame(d.Params, func() { l.expr(d.Body) })
		}
	case *ImplDecl:
		for i := range d.Methods {
			m := &d.Methods[i]
			l.typed(m.RecvType, "method ", m.Name, " receiver")
			l.signature("method "+m.Name, m.Params, m.Result)
			if m.Body != nil {
				l.inFrame(m.Params, func() {
					// A &mut self body mutates through *self, which mut(lv) admits from the
					// reference type the node carries (TYPING.md §10).
					l.g.bind("self", false)
					l.expr(m.Body)
				})
			}
		}
	case *TypeDecl:
		l.typeBody(d.Name, d.Body)
	case *InterfaceDecl:
		for _, sig := range d.Methods {
			l.signature("iface "+d.Name+"."+sig.Name, sig.Params, sig.Result)
		}
	case *AliasDecl:
		l.typed(d.Target, "alias ", d.Name)
	case *ReexportDecl:
		l.expr(d.Target)
	default:
		l.errf("unknown decl %T", d)
	}
}

func (l *linter) typeBody(owner string, b TypeBody) {
	switch b := b.(type) {
	case *SumBody:
		for _, v := range b.Variants {
			for _, f := range v.Fields {
				l.typed(f.Ty, "variant ", owner, ".", v.Name, " field ", f.Name)
			}
		}
	case *RecordBody:
		for _, f := range b.Fields {
			l.typed(f.Ty, "record ", owner, " field ", f.Name)
		}
	case *NewtypeBody:
		l.typed(b.Type, "newtype ", owner)
	default:
		l.errf("unknown type body %T", b)
	}
}

// stmt checks one statement and threads its bindings into Γ (CORE_IR.md §3.4).
func (l *linter) stmt(s Stmt) {
	switch s := s.(type) {
	case *Let:
		l.expr(s.Init) // Init is checked before the binders are in scope
		l.pat(s.Pat)
		if !l.irrefutable(s.Pat) {
			l.errf("Let: refutable pattern %T in a binding position", s.Pat)
		}
		if _, ok := s.Pat.(*BindPat); s.Mut && !ok {
			l.errf("Let: mut on a non-binder pattern %T", s.Pat)
		}
		l.g.bindPattern(s.Pat, s.Mut)
	case *Assign:
		if !isLValue(s.LValue) {
			l.errf("Assign: %T is not an l-value", s.LValue)
		} else if !l.g.mutable(s.LValue) {
			l.errf("Assign: %s is not a mutable place", describe(s.LValue))
		}
		l.expr(s.LValue)
		l.expr(s.Value)
	case *ExprStmt:
		l.expr(s.X)
	default:
		l.errf("unknown stmt %T", s)
	}
}

func (l *linter) expr(e Expr) {
	l.typedNode(e.Ty(), e)
	switch e := e.(type) {
	case *Var:
		if e.Sym.Kind == SymUnknown {
			l.errf("Var %q: unresolved symbol kind", e.Sym.Name)
		}
	case *Lit:
		// nothing further
	case *Tuple:
		l.exprs(e.Elems)
	case *SliceLit:
		l.exprs(e.Elems)
		if e.Tail != nil {
			l.expr(e.Tail)
		}
	case *Slice:
		l.expr(e.Recv)
		if e.Lo != nil {
			l.expr(e.Lo)
		}
		if e.Hi != nil {
			l.expr(e.Hi)
		}
	case *Unary:
		if e.Op == Ref && isMutRef(e.Ty()) && !l.g.mutable(e.X) {
			l.errf("&mut: %s is not a mutable place", describe(e.X))
		}
		l.expr(e.X)
	case *Binary:
		l.expr(e.L)
		l.expr(e.R)
	case *App:
		l.expr(e.Fn)
		l.exprs(e.Args)
	case *Dispatch:
		l.expr(e.Recv)
		l.exprs(e.Args)
	case *Index:
		l.expr(e.Recv)
		l.expr(e.Index)
	case *Select:
		l.expr(e.Recv)
	case *TupleField:
		l.expr(e.Recv)
	case *Lam:
		for _, p := range e.Params {
			l.typed(p.Ty, "lam param ", p.Name)
		}
		l.inFrame(e.Params, func() { l.expr(e.Body) })
	case *Match:
		l.expr(e.Scrutinee)
		for _, arm := range e.Arms {
			l.pat(arm.Pat)
			l.g.push()
			l.g.bindPattern(arm.Pat, false) // arm binders are imm (TYPING.md §9.1)
			if arm.Guard != nil {
				l.expr(arm.Guard)
			}
			l.expr(arm.Body)
			l.g.pop()
		}
	case *If:
		l.expr(e.Cond)
		l.expr(e.Then)
		l.expr(e.Else)
	case *Con:
		if !l.env.VariantExists(e.Con) {
			l.errf("Con %s: unknown variant", e.Con)
		}
		l.exprs(e.Args)
	case *Record:
		l.fieldInits(e.Fields)
	case *RecordUpd:
		l.expr(e.Base)
		l.fieldInits(e.Fields)
	case *Downcast:
		if e.Target == nil {
			l.errf("Downcast: nil target type")
		}
		l.expr(e.X)
	case *Coerce:
		l.expr(e.X)
	case *ForeignCall:
		if e.Recv != nil {
			l.expr(e.Recv)
		}
		l.exprs(e.Args)
	case *Block:
		l.g.push()
		for _, s := range e.Stmts {
			l.stmt(s)
		}
		if e.Result != nil {
			l.expr(e.Result)
		}
		l.g.pop()
	default:
		l.errf("unknown expr %T", e)
	}
}

func (l *linter) exprs(es []Expr) {
	for _, e := range es {
		l.expr(e)
	}
}

func (l *linter) fieldInits(fs []FieldInit) {
	for _, f := range fs {
		l.expr(f.Value)
	}
}

func (l *linter) pat(p Pattern) {
	l.typedNode(p.Ty(), p)
	switch p := p.(type) {
	case *WildcardPat, *LitPat, *BindPat:
		// nothing further
	case *ConPat:
		if !l.env.VariantExists(p.Con) {
			l.errf("ConPat %s: unknown variant", p.Con)
		}
		l.pats(p.Args)
	case *RecordPat:
		for _, f := range p.Fields {
			if f.Pat != nil {
				l.pat(f.Pat)
			}
		}
	case *TuplePat:
		l.pats(p.Elems)
	case *SlicePat:
		l.pats(p.Elems)
	case *OrPat:
		l.pats(p.Alts)
	case *AsPat:
		l.pat(p.Pat)
	default:
		l.errf("unknown pattern %T", p)
	}
}

func (l *linter) pats(ps []Pattern) {
	for _, p := range ps {
		l.pat(p)
	}
}
