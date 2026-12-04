import "rei.bootstrap/sexpr"
import "rei.bootstrap/types"

fn encode_recv(r: model::Receiver) -> String {
    match r {
        .RecvRef -> "ref",
        .RecvRefMut -> "refmut",
        .RecvValue -> "self",
        .RecvNone -> "none"
    }
}

fn decode_recv(s: String) -> model::Receiver {
    if s == "ref" {
        .RecvRef
    } else if s == "refmut" {
        .RecvRefMut
    } else if s == "self" {
        .RecvValue
    } else {
        .RecvNone
    }
}

fn encode_param_list(ps: Slice<model::Param>) -> sexpr::Sexpr {
    sexpr::list(slice::map(ps, |p| sexpr::atom(p.name)))
}

fn decode_param_list(items: Slice<sexpr::Sexpr>, idx: Int) -> Result<Slice<model::Param>, String> {
    use list_items <- result::try(sexpr::list_at(items, idx));
    sexpr::map_result(list_items, |it| {
        use name <- result::try(sexpr::as_atom(it));
        Ok(model::Param { name, bounds: slice::empty() })
    })
}

fn encode_param_bounds(ps: Slice<model::Param>) -> sexpr::Sexpr {
    let entries = slice::map(ps, |p| sexpr::list(slice::map(p.bounds, |b| types::encode(b))));
    sexpr::list(slice::concat([sexpr::atom("parambounds")], entries))
}

fn apply_param_bounds(ps: Slice<model::Param>, entries: Slice<sexpr::Sexpr>, idx: Int, acc: Slice<model::Param>) -> Result<Slice<model::Param>, String> {
    if idx >= slice::len(ps) {
        Ok(acc)
    } else if idx >= slice::len(entries) {
        apply_param_bounds(ps, entries, idx + 1, slice::append(acc, ps[idx]))
    } else {
        use cap_items <- result::try(sexpr::as_list(entries[idx]));
        use caps <- result::try(sexpr::map_result(cap_items, |c| types::decode(c)));
        let updated = model::Param { name: ps[idx].name, bounds: caps };
        apply_param_bounds(ps, entries, idx + 1, slice::append(acc, updated))
    }
}

fn decode_param_bounds(pb_items: Slice<sexpr::Sexpr>, ps: Slice<model::Param>) -> Result<Slice<model::Param>, String> {
    if slice::len(pb_items) == 0 {
        Err("expected parambounds form")
    } else {
        apply_param_bounds(ps, pb_items[1..], 0, slice::empty())
    }
}

fn encode_derives(ds: Slice<String>) -> sexpr::Sexpr {
    let atoms = slice::map(ds, |d| sexpr::atom(d));
    sexpr::list(slice::concat([sexpr::atom("derives")], atoms))
}

fn decode_derives(items: Slice<sexpr::Sexpr>) -> Result<Slice<String>, String> {
    if slice::len(items) == 0 {
        Err("expected derives form")
    } else {
        sexpr::map_result(items[1..], |it| sexpr::as_atom(it))
    }
}

fn encode_variant(v: model::Variant) -> sexpr::Sexpr {
    let prefix = [sexpr::atom("variant"), sexpr::atom(v.name)];
    if v.is_record {
        let fields = slice::fold(v.fields, (0, (slice::empty() : Slice<sexpr::Sexpr>)), |(i, acc), f| {
            let entry = sexpr::list([sexpr::atom(v.field_names[i]), types::encode(f)]);
            (i + 1, slice::append(acc, entry))
        });
        let rec = sexpr::list(slice::concat([sexpr::atom("record")], fields.1));
        sexpr::list(slice::append(prefix, rec))
    } else {
        let fs = slice::map(v.fields, |f| types::encode(f));
        sexpr::list(slice::concat(prefix, fs))
    }
}

fn is_record_payload(rest: Slice<sexpr::Sexpr>) -> Option<Slice<sexpr::Sexpr>> {
    if slice::len(rest) != 1 {
        None
    } else {
        match rest[0] {
            .List(items) -> if slice::len(items) > 0 {
                match items[0] {
                    .Atom(t) -> if t == "record" { Some(items[1..]) } else { None },
                    _ -> None
                }
            } else {
                None
            },
            _ -> None
        }
    }
}

fn decode_variant(s: sexpr::Sexpr) -> Result<model::Variant, String> {
    use items <- result::try(sexpr::as_list(s));
    use name <- result::try(sexpr::atom_at(items, 1));
    let rest = items[2..];
    match is_record_payload(rest) {
        .Some(rec_items) -> {
            use pairs <- result::try(sexpr::map_result(rec_items, |it| {
                use fl <- result::try(sexpr::as_list(it));
                use fname <- result::try(sexpr::atom_at(fl, 0));
                use fform <- result::try(sexpr::at(fl, 1));
                use fty <- result::try(types::decode(fform));
                Ok((fname, fty))
            }));
            let fnames = slice::map(pairs, |p| p.0);
            let ftypes = slice::map(pairs, |p| p.1);
            Ok(model::Variant { name, fields: ftypes, field_names: fnames, is_record: true })
        },
        .None -> {
            use ftypes <- result::try(sexpr::map_result(rest, |it| types::decode(it)));
            let fnames = slice::map(ftypes, |_| "");
            Ok(model::Variant { name, fields: ftypes, field_names: fnames, is_record: false })
        }
    }
}

fn decode_type_header(items: Slice<sexpr::Sexpr>) -> Result<(String, Slice<model::Param>, Slice<String>), String> {
    use name <- result::try(sexpr::atom_at(items, 1));
    use raw_params <- result::try(decode_param_list(items, 2));
    use pb_items <- result::try(sexpr::list_at(items, 3));
    use params <- result::try(decode_param_bounds(pb_items, raw_params));
    use drv_items <- result::try(sexpr::list_at(items, 4));
    use derives <- result::try(decode_derives(drv_items));
    Ok((name, params, derives))
}

fn encode_adt(a: model::ADT) -> sexpr::Sexpr {
    let header = [
        sexpr::atom("adt"),
        sexpr::atom(a.name),
        encode_param_list(a.params),
        encode_param_bounds(a.params),
        encode_derives(a.derives)
    ];
    let vs = slice::map(a.variants, |v| encode_variant(v));
    sexpr::list(slice::concat(header, vs))
}

fn decode_adt(items: Slice<sexpr::Sexpr>) -> Result<model::ADT, String> {
    use (name, params, derives) <- result::try(decode_type_header(items));
    use variants <- result::try(sexpr::map_result(items[5..], |vs| decode_variant(vs)));
    Ok(model::ADT { name, params, derives, variants })
}

fn encode_record(r: model::Record) -> sexpr::Sexpr {
    let header = [
        sexpr::atom("record"),
        sexpr::atom(r.name),
        encode_param_list(r.params),
        encode_param_bounds(r.params),
        encode_derives(r.derives)
    ];
    let fs = slice::map(r.fields, |f| sexpr::list([sexpr::atom("field"), sexpr::atom(f.name), types::encode(f.ty)]));
    sexpr::list(slice::concat(header, fs))
}

fn decode_record(items: Slice<sexpr::Sexpr>) -> Result<model::Record, String> {
    use (name, params, derives) <- result::try(decode_type_header(items));
    use fields <- result::try(sexpr::map_result(items[5..], |fs| {
        use fl <- result::try(sexpr::as_list(fs));
        use fname <- result::try(sexpr::atom_at(fl, 1));
        use fform <- result::try(sexpr::at(fl, 2));
        use ty <- result::try(types::decode(fform));
        Ok(model::Field { name: fname, ty })
    }));
    Ok(model::Record { name, params, derives, fields })
}

fn encode_method(m: model::Method) -> sexpr::Sexpr {
    let ps = slice::map(m.params, |p| types::encode(p));
    sexpr::list([
        sexpr::atom("method"),
        sexpr::atom(m.name),
        sexpr::atom(encode_recv(m.recv)),
        sexpr::list(ps),
        types::encode(m.result)
    ])
}

fn decode_method(s: sexpr::Sexpr) -> Result<model::Method, String> {
    use items <- result::try(sexpr::as_list(s));
    use name <- result::try(sexpr::atom_at(items, 1));
    use recv_s <- result::try(sexpr::atom_at(items, 2));
    use ps_items <- result::try(sexpr::list_at(items, 3));
    use params <- result::try(sexpr::map_result(ps_items, |p| types::decode(p)));
    use res_form <- result::try(sexpr::at(items, 4));
    use result <- result::try(types::decode(res_form));
    Ok(model::Method { name, recv: decode_recv(recv_s), params, result })
}

fn encode_interface(d: model::Interface) -> sexpr::Sexpr {
    let embeds = sexpr::list(slice::concat([sexpr::atom("embeds")], slice::map(d.embeds, |e| types::encode(e))));
    let header = [sexpr::atom("interface"), sexpr::atom(d.name), encode_param_list(d.params), embeds];
    let ms = slice::map(d.methods, |m| encode_method(m));
    sexpr::list(slice::concat(header, ms))
}

fn decode_interface(items: Slice<sexpr::Sexpr>) -> Result<model::Interface, String> {
    use name <- result::try(sexpr::atom_at(items, 1));
    use params <- result::try(decode_param_list(items, 2));
    use emb_items <- result::try(sexpr::list_at(items, 3));
    let raw_embs = if slice::len(emb_items) > 0 { emb_items[1..] } else { slice::empty() };
    use embeds <- result::try(sexpr::map_result(raw_embs, |e| types::decode(e)));
    use methods <- result::try(sexpr::map_result(items[4..], |m| decode_method(m)));
    Ok(model::Interface { name, params, embeds, methods })
}

fn encode_bounds_opt(ps: Slice<model::Param>) -> Option<sexpr::Sexpr> {
    let bounded = slice::filter(ps, |p| slice::len(p.bounds) > 0);
    if slice::len(bounded) == 0 {
        None
    } else {
        let entries = slice::map(bounded, |p| {
            let cs = slice::map(p.bounds, |b| types::encode(b));
            sexpr::list(slice::concat([sexpr::atom(p.name)], cs))
        });
        Some(sexpr::list(slice::concat([sexpr::atom("bounds")], entries)))
    }
}

fn attach_scheme_bounds(ps: Slice<model::Param>, entries: Slice<sexpr::Sexpr>) -> Result<Slice<model::Param>, String> {
    use pairs <- result::try(sexpr::map_result(entries, |e| {
        use el <- result::try(sexpr::as_list(e));
        use vname <- result::try(sexpr::atom_at(el, 0));
        use caps <- result::try(sexpr::map_result(el[1..], |c| types::decode(c)));
        Ok((vname, caps))
    }));
    Ok(slice::map(ps, |p| {
        let matched = slice::filter(pairs, |pair| pair.0 == p.name);
        if slice::len(matched) > 0 {
            model::Param { name: p.name, bounds: matched[0].1 }
        } else {
            p
        }
    }))
}

fn encode_scheme(ns: model::NamedScheme) -> sexpr::Sexpr {
    let base = [
        sexpr::atom("fn"),
        sexpr::atom(ns.name),
        encode_param_list(ns.scheme.params),
        types::encode(ns.scheme.ty)
    ];
    match encode_bounds_opt(ns.scheme.params) {
        .Some(b) -> sexpr::list(slice::append(base, b)),
        .None -> sexpr::list(base)
    }
}

fn decode_scheme(items: Slice<sexpr::Sexpr>) -> Result<model::NamedScheme, String> {
    use name <- result::try(sexpr::atom_at(items, 1));
    use raw_params <- result::try(decode_param_list(items, 2));
    use ty_form <- result::try(sexpr::at(items, 3));
    use ty <- result::try(types::decode(ty_form));
    let params_res = if slice::len(items) > 4 {
        use b_items <- result::try(sexpr::list_at(items, 4));
        let entries = if slice::len(b_items) > 0 { b_items[1..] } else { slice::empty() };
        attach_scheme_bounds(raw_params, entries)
    } else {
        Ok(raw_params)
    };
    use params <- result::try(params_res);
    Ok(model::NamedScheme { name, scheme: model::Scheme { params, ty } })
}

fn encode_alias(a: model::Alias) -> sexpr::Sexpr {
    sexpr::list([
        sexpr::atom("alias"),
        sexpr::atom(a.name),
        encode_param_list(a.params),
        types::encode(a.target)
    ])
}

fn decode_alias(items: Slice<sexpr::Sexpr>) -> Result<model::Alias, String> {
    use name <- result::try(sexpr::atom_at(items, 1));
    use params <- result::try(decode_param_list(items, 2));
    use target_form <- result::try(sexpr::at(items, 3));
    use target <- result::try(types::decode(target_form));
    Ok(model::Alias { name, params, target })
}

fn encode_impl(im: model::Impl) -> sexpr::Sexpr {
    let ms = slice::map(im.methods, |m| encode_method(m));
    sexpr::list(slice::concat([sexpr::atom("impl"), sexpr::atom(im.owner)], ms))
}

fn decode_impl(items: Slice<sexpr::Sexpr>) -> Result<model::Impl, String> {
    use owner <- result::try(sexpr::atom_at(items, 1));
    use methods <- result::try(sexpr::map_result(items[2..], |m| decode_method(m)));
    Ok(model::Impl { owner, methods })
}

pub fn emit(m: model::Module) -> String {
    let header = [sexpr::list([sexpr::atom("module"), sexpr::str(m.go_import_path), sexpr::str(m.go_pkg_name)])];
    let deps = slice::map(m.deps, |d| sexpr::list([sexpr::atom("dep"), sexpr::str(d)]));
    let adts = slice::map(m.adts, |a| encode_adt(a));
    let recs = slice::map(m.records, |r| encode_record(r));
    let ifcs = slice::map(m.interfaces, |i| encode_interface(i));
    let als = slice::map(m.aliases, |a| encode_alias(a));
    let fns = slice::map(m.funcs, |f| encode_scheme(f));
    let ims = slice::map(m.impls, |im| encode_impl(im));
    let all = slice::fold([deps, adts, recs, ifcs, als, fns, ims], header, |acc, group| slice::concat(acc, group));
    sexpr::render_lines(all)
}

pub fn load(text: String) -> Result<model::Module, String> {
    use forms <- result::try(result::map_err(sexpr::parse_forms(text), |e| e.message));
    slice::fold(forms, Ok(model::empty_module()), |acc_res, form| {
        use m <- result::try(acc_res);
        use items <- result::try(sexpr::as_list(form));
        use tag <- result::try(sexpr::head(items));
        if tag == "module" {
            use ip <- result::try(sexpr::str_at(items, 1));
            use pk <- result::try(sexpr::str_at(items, 2));
            Ok({ ..m, go_import_path: ip, go_pkg_name: pk })
        } else if tag == "dep" {
            use d <- result::try(sexpr::str_at(items, 1));
            Ok({ ..m, deps: slice::append(m.deps, d) })
        } else if tag == "adt" {
            use a <- result::try(decode_adt(items));
            Ok({ ..m, adts: slice::append(m.adts, a) })
        } else if tag == "record" {
            use r <- result::try(decode_record(items));
            Ok({ ..m, records: slice::append(m.records, r) })
        } else if tag == "interface" {
            use d <- result::try(decode_interface(items));
            Ok({ ..m, interfaces: slice::append(m.interfaces, d) })
        } else if tag == "alias" {
            use a <- result::try(decode_alias(items));
            Ok({ ..m, aliases: slice::append(m.aliases, a) })
        } else if tag == "fn" {
            use f <- result::try(decode_scheme(items));
            Ok({ ..m, funcs: slice::append(m.funcs, f) })
        } else if tag == "impl" {
            use im <- result::try(decode_impl(items));
            Ok({ ..m, impls: slice::append(m.impls, im) })
        } else {
            Err(string::concat("unknown .d.rei form: ", tag))
        }
    })
}
