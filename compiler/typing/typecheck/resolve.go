// Type resolution (TYPING.md §3, §6): converting a surface surface.Type to a
// semantic types.Type, including transparent-alias expansion and well-formedness
// checks. This file is a cohesive slice of the checker, extracted from checker.go as
// a pure move.
package typecheck

import (
	"rei.dev/compiler/typing/types"
	"rei.dev/ir/surface"
	"rei.dev/ir/token"
)

// resolveAlias resolves a transparent alias's body once (cached on the
// aliasInfo), with its type parameters in scope so the body can reference them,
// and guarding against cycles (`using A<a> = B<a>`, `using B<a> = A<a>`). A body
// that mentions a type variable that is not one of the alias's parameters is an
// error (a free variable has no meaning in a transparent alias).
func (c *checker) resolveAlias(name string, a *aliasInfo, pos token.Pos) types.Type {
	if a.target != nil {
		return a.target
	}
	if c.aliasResolving[name] {
		c.bag.Errorf(pos, "type alias %q is recursive", name)
		return c.fresh()
	}
	c.aliasResolving[name] = true
	defer delete(c.aliasResolving, name)

	savedTvars, savedXi := c.tvars, c.xi
	c.tvars, c.xi = a.byName, nil
	target := c.resolveType(a.rhs)
	c.tvars, c.xi = savedTvars, savedXi

	allowed := map[*types.Var]bool{}
	for _, v := range a.params {
		allowed[v] = true
	}
	types.Map(target, func(n types.Type) types.Type {
		if v, ok := n.(*types.Var); ok && !allowed[v] {
			c.bag.Errorf(pos, "type alias %q references undefined type variable %q", name, v.Name)
		}
		return n
	})
	a.target = target
	return target
}

// instantiateAlias expands an alias application `Name<ā>`: it substitutes the
// alias's parameters with the resolved arguments in its target. Arity is checked.
func (c *checker) instantiateAlias(name string, params []*types.Var, target types.Type, args []surface.Type, pos token.Pos) types.Type {
	if len(args) != len(params) {
		c.bag.Errorf(pos, "type alias %s expects %d type argument(s), found %d", name, len(params), len(args))
		return target
	}
	if len(params) == 0 {
		return target
	}
	sub := make(map[*types.Var]types.Type, len(params))
	for i, p := range params {
		sub[p] = c.resolveType(args[i])
	}
	return types.Substitute(target, sub)
}

func posOf(n surface.Node) token.Pos {
	p, _ := n.Span()
	return p
}

// resolveType converts a surface type to a semantic type. M3 covers base types,
// references, function types, and tuples; other named types pass through as a
// Con and unknown type variables become rigid Vars (fully handled in M6).
func (c *checker) resolveType(t surface.Type) types.Type {
	switch t := t.(type) {
	case *surface.NamedType:
		// A module-qualified type `mod.T` from an imported rei module resolves to
		// its Go-qualified name (e.g. "geom.Shape"), which the foreign type was
		// registered under in loadImports.
		if t.Module != "" {
			if iface := c.reiModules[t.Module]; iface != nil {
				name := iface.GoPkgName + "." + t.Name
				// A `pub using` alias is transparent: resolve `mod.Alias<ā>` to the
				// dependency's (already-qualified) target with its parameters
				// substituted.
				if ad, ok := c.reiAliases[name]; ok {
					return c.instantiateAlias(name, ad.params, ad.target, t.Args, posOf(t))
				}
				args := make([]types.Type, len(t.Args))
				for i, a := range t.Args {
					args[i] = c.resolveType(a)
				}
				c.checkConWF(name, args, posOf(t)) // WF-Con: enforce the imported type's own bounds
				return &types.Con{Name: name, Args: args}
			}
			// A Go-package-qualified named type (`time.Duration`): resolve to the
			// foreign type's Go-qualified name — the key it was registered under in
			// loadImports — so method calls and codegen resolve it. Without this the
			// package selector is dropped and the type reads as a bare local Con.
			if pkg := c.imports[t.Module]; pkg != nil {
				args := make([]types.Type, len(t.Args))
				for i, a := range t.Args {
					args[i] = c.resolveType(a)
				}
				return &types.Con{Name: pkg.Name + "." + t.Name, Args: args}
			}
			// A sibling file in the same package that is not yet surfaced (the
			// interface pass, MODULES.md §4): resolve to a nominal Con under its file
			// stem. Its well-formedness is validated in the body-check pass, once every
			// sibling's interface is surfaced.
			if c.siblings[t.Module] {
				args := make([]types.Type, len(t.Args))
				for i, a := range t.Args {
					args[i] = c.resolveType(a)
				}
				return &types.Con{Name: t.Module + "." + t.Name, Args: args}
			}
			// The qualifier names a module that is not imported here. The type may be
			// reachable transitively (its value is usable), but naming it requires its
			// own import — mirroring Go's "undefined: <pkg>".
			c.bag.Errorf(posOf(t), "module %q is not imported; add `import` to name %s::%s", t.Module, t.Module, t.Name)
			return c.fresh()
		}
		if t.Module == "" {
			if len(t.Args) == 0 {
				if base, ok := types.LookupBase(t.Name); ok {
					return base
				}
			}
			// A transparent alias resolves to its target (with type arguments
			// substituted), so unification sees the underlying type rather than a
			// fresh nominal Con.
			if a, ok := c.aliases[t.Name]; ok {
				target := c.resolveAlias(t.Name, a, posOf(t))
				return c.instantiateAlias(t.Name, a.params, target, t.Args, posOf(t))
			}
		}
		// An unqualified UpperIdent must name a declared or built-in type. During
		// collect a forward/recursive reference may not be registered yet, so defer
		// the check; once collect has finished every type is known, so check now.
		if !c.knownTypeName(t.Name) {
			if c.collected {
				c.bag.Errorf(posOf(t), "unknown type %q", t.Name)
				return c.fresh()
			}
			c.pendingTypeRefs = append(c.pendingTypeRefs, pendingTypeRef{name: t.Name, pos: posOf(t)})
		}
		args := make([]types.Type, len(t.Args))
		for i, a := range t.Args {
			args[i] = c.resolveType(a)
		}
		c.checkConWF(t.Name, args, posOf(t)) // WF-Con: discharge declared bounds
		return &types.Con{Name: t.Name, Args: args}
	case *surface.VarType:
		if v, ok := c.tvars[t.Name]; ok {
			return v
		}
		// Type variables are introduced only by function signatures (and held in
		// c.tvars); they cannot be invented out of thin air in a `let`/ascription
		// annotation. Inventing a fresh rigid Var here would give two textual
		// occurrences of `a` distinct identities ("expected a, found a"). Emit a
		// real diagnostic and return a Meta so checking continues, mirroring
		// resolveAlias's handling of free vars in alias bodies.
		c.bag.Errorf(posOf(t), "undefined type variable %q", t.Name)
		return c.fresh()
	case *surface.RefType:
		return &types.Ref{Mut: t.Mut, Elem: c.resolveType(t.Elem)}
	case *surface.FnType:
		params := make([]types.Type, len(t.Params))
		for i, p := range t.Params {
			params[i] = c.resolveType(p)
		}
		return &types.Fn{Params: params, Result: c.resolveType(t.Result)}
	case *surface.TupleType:
		elems := make([]types.Type, len(t.Elems))
		for i, e := range t.Elems {
			elems[i] = c.resolveType(e)
		}
		return &types.Tuple{Elems: elems}
	default:
		return c.fresh()
	}
}
