import "bytes"
import "fmt"
import "go/ast"
import "go/format"
import "go/token"
import "strconv"
import "strings"

pub fn render_decl(d: ast::Decl) -> String {
    let fset = match token::newFileSet() {
        .Some(f) -> f,
        .None -> debug::abort("token.NewFileSet returned nil")
    };
    let buf = match bytes::newBufferString("") {
        .Some(b) -> b,
        .None -> debug::abort("bytes.NewBufferString returned nil")
    };
    let _ = format::node(buf, fset, d);
    buf.string()
}

pub fn gofmt_source(src: String) -> String {
    let (formatted, err) = format::source(string::as_bytes(src));
    match err {
        .Some(_) -> src,
        .None -> string::from_bytes(formatted)
    }
}

pub fn tuple_runtime(n: Int) -> String {
    let indices = make_range(0, n, slice::empty());
    if n >= 1 && n <= 16 {
        let tps = slice::map(indices, |i| string::concat("T", string::concat(strconv::itoa(i), " any")));
        let targs = slice::map(indices, |i| string::concat("T", strconv::itoa(i)));
        let ns = strconv::itoa(n);
        string::join([
            "type Tuple", ns, "[", string::join(tps, ", "), "] = tuple.Tuple", ns, "[", string::join(targs, ", "), "]\n\n"
        ], "")
    } else {
        let tps = slice::map(indices, |i| string::concat("T", string::concat(strconv::itoa(i), " any")));
        let fields = slice::map(indices, |i| {
            let s = strconv::itoa(i);
            string::join(["F", s, " T", s], "")
        });
        string::join([
            "type Tuple", strconv::itoa(n), "[", string::join(tps, ", "), "] struct { ",
            string::join(fields, "; "), " }\n\n"
        ], "")
    }
}

pub fn rei_tuple_runtime(n: Int) -> String {
    let indices = make_range(0, n, slice::empty());
    let tps = slice::map(indices, |i| string::concat("T", strconv::itoa(i)));
    let params = slice::map(indices, |i| {
        let s = strconv::itoa(i);
        string::join(["v", s, " T", s], "")
    });
    let vals = slice::map(indices, |i| string::concat("v", strconv::itoa(i)));
    let tn = string::concat("Tuple", strconv::itoa(n));
    let targs = string::join(tps, ", ");
    fmt::sprintf(
        "func reiTuple%d[%s any](%s) %s[%s] { return %s[%s]{%s} }\n\n",
        n, targs, string::join(params, ", "), tn, targs, tn, targs, string::join(vals, ", ")
    )
}

fn make_range(i: Int, n: Int, acc: Slice<Int>) -> Slice<Int> {
    if i >= n { acc } else { make_range(i + 1, n, slice::append(acc, i)) }
}

pub fn option_aliases() -> String {
    "type Option[A any] = option.Option[A]\ntype OptionSome[A any] = option.OptionSome[A]\ntype OptionNone[A any] = option.OptionNone[A]\n\n"
}

pub fn result_aliases() -> String {
    "type Result[A any, E any] = result.Result[A, E]\ntype ResultOk[A any, E any] = result.ResultOk[A, E]\ntype ResultErr[A any, E any] = result.ResultErr[A, E]\n\n"
}

pub fn rei_option_runtime() -> String {
    "func reiOption[T any](p *T) Option[*T] {\n\tif p == nil {\n\t\treturn OptionNone[*T]{}\n\t}\n\treturn OptionSome[*T]{p}\n}\n\n"
}

pub fn rei_option_slice_runtime() -> String {
    "func reiOptionSlice[T any](ps []*T) []Option[*T] {\n\tout := make([]Option[*T], len(ps))\n\tfor i, p := range ps {\n\t\tout[i] = reiOption[T](p)\n\t}\n\treturn out\n}\n\n"
}

pub fn rei_opt_err_runtime() -> String {
    "func reiOptErr(e error) Option[error] {\n\tif e == nil {\n\t\treturn OptionNone[error]{}\n\t}\n\treturn OptionSome[error]{e}\n}\n\n"
}

pub fn rei_opt_iface_runtime() -> String {
    "func reiOptIface[T any](v T) Option[T] {\n\tif any(v) == nil {\n\t\treturn OptionNone[T]{}\n\t}\n\treturn OptionSome[T]{v}\n}\n\n"
}

pub fn rei_unopt_runtime() -> String {
    "func reiUnopt[T any](o Option[*T]) *T {\n\tif s, ok := o.(OptionSome[*T]); ok {\n\t\treturn s.F0\n\t}\n\treturn nil\n}\n\n"
}

pub fn rei_unopt_slice_runtime() -> String {
    "func reiUnoptSlice[T any](os []Option[*T]) []*T {\n\tout := make([]*T, len(os))\n\tfor i, o := range os {\n\t\tout[i] = reiUnopt[T](o)\n\t}\n\treturn out\n}\n\n"
}

pub fn rei_unopt_val_runtime() -> String {
    "func reiUnoptVal[T any](o Option[T]) T {\n\tif s, ok := o.(OptionSome[T]); ok {\n\t\treturn s.F0\n\t}\n\tvar zero T\n\treturn zero\n}\n\n"
}

pub fn combinator_impl(name: String) -> String {
    if name == "slice.map" {
        "func reilib_slice_map[A any, B any](xs []A, f func(A) B) []B {\n\tout := make([]B, len(xs))\n\tfor i, x := range xs { out[i] = f(x) }\n\treturn out\n}\n\n"
    } else if name == "slice.filter" {
        "func reilib_slice_filter[A any](xs []A, f func(A) bool) []A {\n\tvar out []A\n\tfor _, x := range xs { if f(x) { out = append(out, x) } }\n\treturn out\n}\n\n"
    } else if name == "slice.len" {
        "func reilib_slice_len[A any](xs []A) int { return len(xs) }\n\n"
    } else if name == "slice.empty" {
        "func reilib_slice_empty[A any]() []A { return nil }\n\n"
    } else if name == "slice.append" {
        "func reilib_slice_append[A any](xs []A, x A) []A { return append(xs, x) }\n\n"
    } else if name == "slice.concat" {
        "func reilib_slice_concat[A any](xs []A, ys []A) []A { return append(xs[:len(xs):len(xs)], ys...) }\n\n"
    } else if name == "slice.fold" {
        "func reilib_slice_fold[A any, B any](xs []A, acc B, f func(B, A) B) B {\n\tfor _, x := range xs { acc = f(acc, x) }\n\treturn acc\n}\n\n"
    } else if name == "string.len" {
        "func reilib_string_len(s string) int { return len(s) }\n\n"
    } else if name == "string.as_bytes" {
        "func reilib_string_as_bytes(s string) []byte { return []byte(s) }\n\n"
    } else if name == "string.from_bytes" {
        "func reilib_string_from_bytes(b []byte) string { return string(b) }\n\n"
    } else if name == "string.concat" {
        "func reilib_string_concat(a string, b string) string { return a + b }\n\n"
    } else if name == "string.join" {
        "func reilib_string_join(xs []string, sep string) string { return strings.Join(xs, sep) }\n\n"
    } else if name == "string.byte_to_int" {
        "func reilib_string_byte_to_int(b byte) int { return int(b) }\n\n"
    } else if name == "string.int_to_byte" {
        "func reilib_string_int_to_byte(n int) byte { return byte(n) }\n\n"
    } else if name == "debug.abort" {
        "func reilib_debug_abort[A any](msg string) A { panic(msg) }\n\n"
    } else if name == "map.empty" {
        "func reilib_map_empty[K comparable, V any]() map[K]V { return map[K]V{} }\n\n"
    } else if name == "map.set" {
        "func reilib_map_set[K comparable, V any](m map[K]V, k K, v V) map[K]V { m[k] = v; return m }\n\n"
    } else if name == "map.get" {
        "func reilib_map_get[K comparable, V any](m map[K]V, k K) Option[V] {\n\tif v, ok := m[k]; ok { return OptionSome[V]{v} }\n\treturn OptionNone[V]{}\n}\n\n"
    } else if name == "map.len" {
        "func reilib_map_len[K comparable, V any](m map[K]V) int { return len(m) }\n\n"
    } else if name == "map.contains" {
        "func reilib_map_contains[K comparable, V any](m map[K]V, k K) bool { _, ok := m[k]; return ok }\n\n"
    } else if name == "result.from_go" {
        "func reilib_result_from_go[A any](pair Tuple2[A, Option[error]]) Result[A, error] {\n\tif e, ok := pair.F1.(OptionSome[error]); ok {\n\t\treturn ResultErr[A, error]{e.F0}\n\t}\n\treturn ResultOk[A, error]{pair.F0}\n}\n\n"
    } else if name == "result.from_err" {
        "func reilib_result_from_err(e Option[error]) Result[struct{}, error] {\n\tif some, ok := e.(OptionSome[error]); ok {\n\t\treturn ResultErr[struct{}, error]{some.F0}\n\t}\n\treturn ResultOk[struct{}, error]{struct{}{}}\n}\n\n"
    } else if name == "option.from_ok" {
        "func reilib_option_from_ok[A any](pair Tuple2[A, bool]) Option[A] {\n\tif pair.F1 {\n\t\treturn OptionSome[A]{pair.F0}\n\t}\n\treturn OptionNone[A]{}\n}\n\n"
    } else if name == "chan.recv" {
        "func reilib_chan_recv[A any](ch <-chan A) A { return <-ch }\n\n"
    } else if name == "chan.send" {
        "func reilib_chan_send[A any](ch chan<- A, v A) struct{} { ch <- v; return struct{}{} }\n\n"
    } else if name == "chan.try_recv" {
        "func reilib_chan_try_recv[A any](ch <-chan A) Option[A] {\n\tselect {\n\tcase v, ok := <-ch:\n\t\tif ok {\n\t\t\treturn OptionSome[A]{v}\n\t\t}\n\t\treturn OptionNone[A]{}\n\tdefault:\n\t\treturn OptionNone[A]{}\n\t}\n}\n\n"
    } else {
        ""
    }
}

pub fn rei_show_runtime() -> String {
    r#"func reiShow(v any) string {
	switch x := v.(type) {
	case nil:
		return "()"
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int:
		return strconv.Itoa(x)
	case byte:
		return strconv.Itoa(int(x))
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case string:
		return strconv.Quote(x)
	case struct{}:
		return "()"
	}
	return reiShowReflect(reflect.ValueOf(v))
}

func reiShowReflect(rv reflect.Value) string {
	if !rv.IsValid() {
		return "()"
	}
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		parts := make([]string, rv.Len())
		for i := range parts {
			parts[i] = reiShow(rv.Index(i).Interface())
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case reflect.Map:
		parts := make([]string, 0, rv.Len())
		for _, k := range rv.MapKeys() {
			parts = append(parts, reiShow(k.Interface())+": "+reiShow(rv.MapIndex(k).Interface()))
		}
		sort.Strings(parts)
		return "{" + strings.Join(parts, ", ") + "}"
	case reflect.Pointer:
		if rv.IsNil() {
			return "nil"
		}
		return "&" + reiShowReflect(rv.Elem())
	case reflect.Struct:
		return reiShowStruct(rv)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(rv.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(rv.Uint(), 10)
	case reflect.Float32:
		return strconv.FormatFloat(rv.Float(), 'g', -1, 32)
	case reflect.Float64:
		return strconv.FormatFloat(rv.Float(), 'g', -1, 64)
	case reflect.Bool:
		if rv.Bool() {
			return "true"
		}
		return "false"
	case reflect.String:
		return strconv.Quote(rv.String())
	}
	return fmt.Sprintf("%v", rv.Interface())
}

func reiShowStruct(rv reflect.Value) string {
	name := rv.Type().Name()
	switch {
	case strings.HasPrefix(name, "OptionSome"):
		return "Some(" + reiShow(rv.FieldByName("F0").Interface()) + ")"
	case strings.HasPrefix(name, "OptionNone"):
		return "None"
	case strings.HasPrefix(name, "ResultOk"):
		return "Ok(" + reiShow(rv.FieldByName("F0").Interface()) + ")"
	case strings.HasPrefix(name, "ResultErr"):
		return "Err(" + reiShow(rv.FieldByName("F0").Interface()) + ")"
	case strings.HasPrefix(name, "Tuple"):
		parts := make([]string, rv.NumField())
		for i := range parts {
			parts[i] = reiShow(rv.Field(i).Interface())
		}
		return "(" + strings.Join(parts, ", ") + ")"
	}
	t := rv.Type()
	if base, _, ok := strings.Cut(name, "["); ok {
		name = base
	}
	if rv.NumField() == 0 {
		return name
	}
	parts := make([]string, rv.NumField())
	if reiPositionalFields(t) {
		for i := range parts {
			parts[i] = reiShow(rv.Field(i).Interface())
		}
		return name + "(" + strings.Join(parts, ", ") + ")"
	}
	for i := range parts {
		parts[i] = reiLowerFirst(t.Field(i).Name) + ": " + reiShow(rv.Field(i).Interface())
	}
	return name + "{" + strings.Join(parts, ", ") + "}"
}

func reiPositionalFields(t reflect.Type) bool {
	for i := 0; i < t.NumField(); i++ {
		if t.Field(i).Name != "F"+strconv.Itoa(i) {
			return false
		}
	}
	return true
}

func reiLowerFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}
"#
}
