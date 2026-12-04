import "rei.bootstrap/compiler/base/diag"
import "rei.bootstrap/compiler/ffi"
import "rei.bootstrap/compiler/typing/solver" as stypes
import "rei.bootstrap/iface"
import "rei.bootstrap/surface"

pub type VarRef = {
    id: Int,
    name: String
}

pub type FieldDef = {
    name: String,
    ty: stypes::Type
}

pub type VariantDef = {
    name: String,
    fields: Slice<stypes::Type>,
    field_names: Slice<String>,
    is_record: Bool
}

pub type ADTDef = {
    name: String,
    params: Slice<VarRef>,
    param_bounds: Slice<Slice<stypes::Type>>,
    derives: Slice<String>,
    variants: Slice<VariantDef>
}

pub type RecordDef = {
    name: String,
    params: Slice<VarRef>,
    param_bounds: Slice<Slice<stypes::Type>>,
    derives: Slice<String>,
    fields: Slice<FieldDef>
}

pub type MethodInfo = {
    name: String,
    recv: surface::Receiver,
    params: Slice<stypes::Type>,
    result: stypes::Type,
    tparams: Slice<VarRef>
}

pub type IfaceDef = {
    name: String,
    params: Slice<VarRef>,
    embeds: Slice<stypes::Type>,
    methods: Slice<MethodInfo>
}

pub type AliasInfo = {
    params: Slice<VarRef>,
    rhs: surface::TypeExpr,
    target: Option<stypes::Type>
}

pub type AliasDef = {
    params: Slice<VarRef>,
    target: stypes::Type
}

pub type IdentKind =
    | IdentUnknown
    | IdentLocal
    | IdentParam
    | IdentFunc
    | IdentBuiltin derive(Eq)

pub type ConRef = {
    adt: String,
    variant: String
} derive(Eq)

pub type Binding = {
    ty: stypes::Type,
    mut_: Bool,
    param: Bool
}

pub type Obligation = {
    ty: stypes::Type,
    cap: stypes::Type,
    pos: Int
}

pub type ExhaustObligation = {
    expr: surface::Expr,
    scrut_ty: stypes::Type
}

pub type PendingRef = {
    name: String,
    pos: Int
}

pub type Info = {
    expr_types: Slice<(surface::Span, stypes::Type)>,
    fn_schemes: Slice<(String, stypes::Scheme)>,
    cons: Slice<(surface::Span, ConRef)>,
    idents: Slice<(surface::Span, IdentKind)>,
    call_type_args: Slice<(surface::Span, Slice<stypes::Type>)>,
    pipes: Slice<(surface::Span, surface::Expr)>,
    apps: Slice<(surface::Span, surface::Expr)>,
    uses: Slice<(surface::Span, surface::Expr)>
}

pub type Checker = {
    solver: stypes::Solver,
    diags: Slice<diag::Diagnostic>,
    dir: String,
    sigma: Slice<(String, stypes::Scheme)>,
    records: Slice<(String, RecordDef)>,
    adts: Slice<(String, ADTDef)>,
    aliases: Slice<(String, AliasInfo)>,
    alias_resolving: Slice<String>,
    rei_aliases: Slice<(String, AliasDef)>,
    ifaces: Slice<(String, IfaceDef)>,
    methods: Slice<(String, Slice<(String, MethodInfo)>)>,
    derives: Slice<(String, Slice<String>)>,
    imports: Slice<(String, ffi::Package)>,
    foreign_types: Slice<(String, ffi::ForeignType)>,
    rei_deps: Slice<(String, iface::Module)>,
    rei_modules: Slice<(String, iface::Module)>,
    rei_type_modules: Slice<(String, iface::Module)>,
    siblings: Slice<String>,
    shadowed_spans: Slice<surface::Span>,
    scopes: Slice<Slice<(String, Binding)>>,
    in_params: Bool,
    tvars: Slice<(String, stypes::Type)>,
    xi: Slice<(Int, Slice<stypes::Type>)>,
    obligs: Slice<Obligation>,
    exhaust_obligs: Slice<ExhaustObligation>,
    pending_constr: Slice<PendingRef>,
    pending_type_refs: Slice<PendingRef>,
    collected: Bool,
    next_synth_pos: Int,
    info: Info
}

pub type CheckedFile = {
    stem: String,
    checker: Checker
}

pub type CheckedPackage = {
    stems: Slice<String>,
    files: Slice<(String, CheckedFile)>,
    diags: Slice<(String, Slice<diag::Diagnostic>)>,
    pkg_iface: iface::Module,
    external: Slice<(String, String)>
}

pub fn empty_info() -> Info {
    Info {
        expr_types: slice::empty(),
        fn_schemes: slice::empty(),
        cons: slice::empty(),
        idents: slice::empty(),
        call_type_args: slice::empty(),
        pipes: slice::empty(),
        apps: slice::empty(),
        uses: slice::empty()
    }
}

pub fn new_checker(dir: String, rei_deps: Slice<(String, iface::Module)>) -> Checker {
    Checker {
        solver: stypes::new_solver(),
        diags: slice::empty(),
        dir,
        sigma: slice::empty(),
        records: slice::empty(),
        adts: slice::empty(),
        aliases: slice::empty(),
        alias_resolving: slice::empty(),
        rei_aliases: slice::empty(),
        ifaces: slice::empty(),
        methods: slice::empty(),
        derives: slice::empty(),
        imports: slice::empty(),
        foreign_types: slice::empty(),
        rei_deps,
        rei_modules: slice::empty(),
        rei_type_modules: slice::empty(),
        siblings: slice::empty(),
        shadowed_spans: slice::empty(),
        scopes: slice::empty(),
        in_params: false,
        tvars: slice::empty(),
        xi: slice::empty(),
        obligs: slice::empty(),
        exhaust_obligs: slice::empty(),
        pending_constr: slice::empty(),
        pending_type_refs: slice::empty(),
        collected: false,
        next_synth_pos: -1,
        info: empty_info()
    }
}

pub fn fresh_synth_span(c: &mut Checker, orig: surface::Span) -> surface::Span {
    let id = c.next_synth_pos;
    c.next_synth_pos = id - 1;
    surface::make_span(id, orig.start)
}

pub fn has_str(xs: Slice<String>, s: String) -> Bool {
    slice::len(slice::filter(xs, |x| x == s)) > 0
}

pub fn add_str_unique(xs: Slice<String>, s: String) -> Slice<String> {
    if s == "" || has_str(xs, s) { xs } else { slice::append(xs, s) }
}

pub fn sort_strings(xs: Slice<String>) -> Slice<String> {
    slice::fold(xs, slice::empty(), |acc, s| {
        let lo = slice::filter(acc, |x| x <= s);
        let hi = slice::filter(acc, |x| x > s);
        slice::concat(slice::append(lo, s), hi)
    })
}

pub fn lookup_pair(pairs: Slice<(String, a)>, key: String) -> Option<a> {
    let found = slice::filter(pairs, |p| p.0 == key);
    if slice::len(found) > 0 { Some(found[slice::len(found) - 1].1) } else { None }
}

pub fn set_pair(pairs: Slice<(String, a)>, key: String, val: a) -> Slice<(String, a)> {
    let without = slice::filter(pairs, |p| p.0 != key);
    slice::append(without, (key, val))
}

pub fn lookup_int_pair(pairs: Slice<(Int, a)>, key: Int) -> Option<a> {
    let found = slice::filter(pairs, |p| p.0 == key);
    if slice::len(found) > 0 { Some(found[slice::len(found) - 1].1) } else { None }
}

pub fn lookup_span_pair(pairs: Slice<(surface::Span, a)>, span: surface::Span) -> Option<a> {
    let found = slice::filter(pairs, |p| p.0 == span);
    if slice::len(found) > 0 { Some(found[slice::len(found) - 1].1) } else { None }
}

pub fn set_span_pair(pairs: Slice<(surface::Span, a)>, span: surface::Span, val: a) -> Slice<(surface::Span, a)> {
    slice::append(pairs, (span, val))
}

pub fn fresh(c: &mut Checker) -> stypes::Type {
    stypes::fresh_meta(&mut c.solver)
}

pub fn fresh_var(c: &mut Checker, name: String) -> VarRef {
    let (id, _) = stypes::fresh_var(&mut c.solver, name);
    VarRef { id, name }
}

pub fn var_type(v: VarRef) -> stypes::Type {
    stypes::Type::Var { id: v.id, name: v.name }
}

pub fn diag_pos(sp: surface::Span) -> Int {
    if sp.start < 0 { sp.end } else { sp.start }
}

pub fn error_at(c: &mut Checker, pos: Int, msg: String) -> Unit {
    c.diags = slice::append(c.diags, diag::err(pos, msg));
}

pub fn error_span(c: &mut Checker, sp: surface::Span, msg: String) -> Unit {
    error_at(c, diag_pos(sp), msg);
}

pub fn warn_at(c: &mut Checker, pos: Int, msg: String) -> Unit {
    c.diags = slice::append(c.diags, diag::warn(pos, msg));
}

pub fn is_shadowed(c: &Checker, sp: surface::Span) -> Bool {
    slice::len(slice::filter(c.shadowed_spans, |s| s == sp)) > 0
}

pub fn mark_shadowed(c: &mut Checker, sp: surface::Span) -> Unit {
    c.shadowed_spans = slice::append(c.shadowed_spans, sp);
}

pub fn record_expr(c: &mut Checker, sp: surface::Span, ty: stypes::Type) -> stypes::Type {
    c.info.expr_types = set_span_pair(c.info.expr_types, sp, ty);
    ty
}

pub fn push_scope(c: &mut Checker) -> Unit {
    c.scopes = slice::append(c.scopes, slice::empty());
}

pub fn pop_scope(c: &mut Checker) -> Unit {
    let n = slice::len(c.scopes);
    if n > 0 {
        c.scopes = c.scopes[..n - 1];
    };
}

pub fn bind(c: &mut Checker, name: String, ty: stypes::Type, mut_: Bool) -> Unit {
    if slice::len(c.scopes) == 0 {
        push_scope(c);
    };
    let n = slice::len(c.scopes);
    let top = c.scopes[n - 1];
    let updated = set_pair(top, name, Binding { ty, mut_, param: c.in_params });
    c.scopes = slice::append(c.scopes[..n - 1], updated);
}

fn lookup_in_scopes(scopes: Slice<Slice<(String, Binding)>>, idx: Int, name: String) -> Option<Binding> {
    if idx < 0 {
        None
    } else {
        match lookup_pair(scopes[idx], name) {
            .Some(b) -> Some(b),
            .None -> lookup_in_scopes(scopes, idx - 1, name)
        }
    }
}

pub fn lookup(c: &Checker, name: String) -> Option<Binding> {
    lookup_in_scopes(c.scopes, slice::len(c.scopes) - 1, name)
}

pub fn find_variant(a: &ADTDef, name: String) -> Option<VariantDef> {
    let found = slice::filter(a.variants, |v| v.name == name);
    if slice::len(found) > 0 { Some(found[0]) } else { None }
}

pub fn find_field(r: &RecordDef, name: String) -> Option<FieldDef> {
    let found = slice::filter(r.fields, |f| f.name == name);
    if slice::len(found) > 0 { Some(found[0]) } else { None }
}

pub fn lookup_method(c: &Checker, owner: String, name: String) -> Option<MethodInfo> {
    match lookup_pair(c.methods, owner) {
        .Some(ms) -> lookup_pair(ms, name),
        .None -> None
    }
}

pub fn set_method(c: &mut Checker, owner: String, name: String, mi: MethodInfo) -> Unit {
    let prev = option::or(lookup_pair(c.methods, owner), slice::empty());
    c.methods = set_pair(c.methods, owner, set_pair(prev, name, mi));
}

pub fn param_sub_vars(params: Slice<VarRef>, args: Slice<stypes::Type>) -> Slice<(Int, stypes::Type)> {
    let (_, sub) = slice::fold(params, (0, (slice::empty() : Slice<(Int, stypes::Type)>)), |(i, acc), v| {
        if i < slice::len(args) {
            (i + 1, slice::append(acc, (v.id, args[i])))
        } else {
            (i + 1, acc)
        }
    });
    sub
}

pub fn vars_as_types(vs: Slice<VarRef>) -> Slice<stypes::Type> {
    slice::map(vs, |v| var_type(v))
}

pub fn local_type_names(m: &iface::Module) -> Slice<String> {
    let a = slice::map(m.adts, |d| d.name);
    let r = slice::map(m.records, |d| d.name);
    let i = slice::map(m.interfaces, |d| d.name);
    slice::concat(a, slice::concat(r, i))
}
