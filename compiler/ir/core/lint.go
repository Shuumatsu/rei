package core

import (
	"fmt"

	"rei.dev/compiler/typing/types"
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

// Lint decides the well-formedness of CORE_IR.md §3 over a module and returns every
// violation. A clean module is fully typed, resolved, mutability-sound (§3.4), and free
// of sugar — the last structurally, since the sugar node kinds do not exist here.
//
// Non-conformance (docs/compiler/IR.md §6): §4.3 wants Lint on the production path, but a
// complete LintEnv is only assembled in tests. And a residual unsolved metavariable is
// still permitted inside an App/Dispatch TyArgs vector, where §2.3 wants an explicit
// `elided`; an unsolved principal type on any node is already a violation.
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
		l.g.bind(p.Name, binding{ty: p.Ty})
	}
	body()
}

// recvParamType is the type `self` has inside a method body: the owner, or a reference to
// it, per the receiver kind (CORE_IR.md §3.6, KD-Method).
func recvParamType(m *Method) types.Type {
	switch m.Recv {
	case RecvRef:
		return &types.Ref{Elem: m.RecvType}
	case RecvRefMut:
		return &types.Ref{Mut: true, Elem: m.RecvType}
	default:
		return m.RecvType
	}
}

// typed checks a principal type: it must be present and fully solved.
func (l *linter) typed(t types.Type, what string) {
	if t == nil {
		l.errf("%s: nil type", what)
		return
	}
	if _, unsolved := types.Force(t).(*types.Meta); unsolved {
		l.errf("%s: unsolved metavariable type %s", what, t)
	}
}

func (l *linter) decl(d Decl) {
	switch d := d.(type) {
	case *FnDecl:
		for _, p := range d.Params {
			l.typed(p.Ty, "fn "+d.Name+" param "+p.Name)
		}
		l.typed(d.Result, "fn "+d.Name+" result")
		if d.Body != nil {
			l.inFrame(d.Params, func() { l.expr(d.Body) })
		}
	case *ImplDecl:
		for i := range d.Methods {
			m := &d.Methods[i]
			l.typed(m.RecvType, "method "+m.Name+" receiver")
			for _, p := range m.Params {
				l.typed(p.Ty, "method "+m.Name+" param "+p.Name)
			}
			l.typed(m.Result, "method "+m.Name+" result")
			if m.Body != nil {
				// `self` is bound at the receiver kind: a &mut self body mutates through
				// *self, which mut(lv) admits via the reference (TYPING.md §10).
				l.inFrame(append([]Param{{Name: "self", Ty: recvParamType(m)}}, m.Params...),
					func() { l.expr(m.Body) })
			}
		}
	case *TypeDecl:
		l.typeBody(d.Name, d.Body)
	case *InterfaceDecl:
		for _, sig := range d.Methods {
			for _, p := range sig.Params {
				l.typed(p.Ty, "iface "+d.Name+"."+sig.Name+" param "+p.Name)
			}
			l.typed(sig.Result, "iface "+d.Name+"."+sig.Name+" result")
		}
	}
}

func (l *linter) typeBody(owner string, b TypeBody) {
	switch b := b.(type) {
	case *SumBody:
		for _, v := range b.Variants {
			for _, f := range v.Fields {
				l.typed(f.Ty, "variant "+owner+"."+v.Name+" field "+f.Name)
			}
		}
	case *RecordBody:
		for _, f := range b.Fields {
			l.typed(f.Ty, "record "+owner+" field "+f.Name)
		}
	case *AliasBody:
		l.typed(b.Type, "alias "+owner)
	}
}

// stmt checks one statement and threads its bindings into Γ (CORE_IR.md §3.4).
func (l *linter) stmt(s Stmt) {
	switch s := s.(type) {
	case *Let:
		l.expr(s.Init) // Init is checked before the binders are in scope
		l.pat(s.Pat)
		if !irrefutable(s.Pat, l.env) {
			l.errf("Let: refutable pattern %T in a binding position", s.Pat)
		}
		if s.Mut {
			if _, ok := s.Pat.(*BindPat); !ok {
				l.errf("Let: mut on a non-binder pattern %T", s.Pat)
			}
		}
		patBindings(s.Pat, s.Mut, &l.g)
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
	l.typed(e.Ty(), fmt.Sprintf("%T", e))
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
			l.typed(p.Ty, "lam param "+p.Name)
		}
		l.inFrame(e.Params, func() { l.expr(e.Body) })
	case *Match:
		l.expr(e.Scrutinee)
		for _, arm := range e.Arms {
			l.pat(arm.Pat)
			l.g.push()
			patBindings(arm.Pat, false, &l.g) // arm binders are imm (TYPING.md §9.1)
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
		if l.env != nil && !l.env.VariantExists(e.Con) {
			l.errf("Con %s.%s: unknown variant", e.Con.Ty, e.Con.Variant)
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
		l.expr(e.X) // the target is the node's own type, already checked by l.typed above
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
	l.typed(p.Ty(), fmt.Sprintf("%T", p))
	switch p := p.(type) {
	case *WildcardPat, *LitPat, *BindPat:
		// nothing further
	case *ConPat:
		if l.env != nil && !l.env.VariantExists(p.Con) {
			l.errf("ConPat %s.%s: unknown variant", p.Con.Ty, p.Con.Variant)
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
