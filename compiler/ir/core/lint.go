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
}

// Lint verifies the core invariants of IR.md §5 over a module and returns every
// violation. A clean module is fully typed (every node has a solved principal
// type), resolved (every Var has a known kind, every constructor names a real
// variant), and free of sugar (guaranteed structurally, since the sugar node kinds
// do not exist in this package).
//
// It is a test/debug oracle, not wired into the production driver: on the live path
// translate is a total fold over every core node kind, so a malformed node is a
// compiler-bug invariant (it panics), not a recoverable condition a lint gate would
// catch — and a complete LintEnv (every local, prelude, and imported variant) is
// only assembled in tests.
//
// A residual unsolved metavariable is permitted only inside an App/Dispatch
// TyArgs vector (translate drops it and lets Go infer); an unsolved principal
// type on any node is a violation.
func Lint(m *Module, env LintEnv) []error {
	l := &linter{env: env}
	for _, d := range m.Decls {
		l.decl(d)
	}
	return l.errs
}

type linter struct {
	env  LintEnv
	errs []error
}

func (l *linter) errf(format string, args ...any) {
	l.errs = append(l.errs, fmt.Errorf(format, args...))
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
			l.expr(d.Body)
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
				l.expr(m.Body)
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

func (l *linter) stmt(s Stmt) {
	switch s := s.(type) {
	case *Let:
		l.pat(s.Pat)
		l.expr(s.Init)
	case *Assign:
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
		l.expr(e.Body)
	case *Match:
		l.expr(e.Scrutinee)
		for _, arm := range e.Arms {
			l.pat(arm.Pat)
			if arm.Guard != nil {
				l.expr(arm.Guard)
			}
			l.expr(arm.Body)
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
		if e.To == nil {
			l.errf("Coerce: nil target type")
		}
		l.expr(e.X)
	case *Block:
		for _, s := range e.Stmts {
			l.stmt(s)
		}
		if e.Result != nil {
			l.expr(e.Result)
		}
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
