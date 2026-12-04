import "rei.bootstrap/types"

pub type Receiver = RecvNone | RecvValue | RecvRef | RecvRefMut derive(Eq)

pub type Param = {
    name: String,
    bounds: Slice<types::Type>
} derive(Eq)

pub type Scheme = {
    params: Slice<Param>,
    ty: types::Type
} derive(Eq)

pub type Variant = {
    name: String,
    fields: Slice<types::Type>,
    field_names: Slice<String>,
    is_record: Bool
} derive(Eq)

pub type ADT = {
    name: String,
    params: Slice<Param>,
    derives: Slice<String>,
    variants: Slice<Variant>
} derive(Eq)

pub type Field = {
    name: String,
    ty: types::Type
} derive(Eq)

pub type Record = {
    name: String,
    params: Slice<Param>,
    derives: Slice<String>,
    fields: Slice<Field>
} derive(Eq)

pub type Method = {
    name: String,
    recv: Receiver,
    params: Slice<types::Type>,
    result: types::Type
} derive(Eq)

pub type Interface = {
    name: String,
    params: Slice<Param>,
    embeds: Slice<types::Type>,
    methods: Slice<Method>
} derive(Eq)

pub type Alias = {
    name: String,
    params: Slice<Param>,
    target: types::Type
} derive(Eq)

pub type NamedScheme = {
    name: String,
    scheme: Scheme
} derive(Eq)

pub type Impl = {
    owner: String,
    methods: Slice<Method>
} derive(Eq)

pub type Module = {
    go_import_path: String,
    go_pkg_name: String,
    same_package: Bool,
    deps: Slice<String>,
    adts: Slice<ADT>,
    records: Slice<Record>,
    interfaces: Slice<Interface>,
    aliases: Slice<Alias>,
    funcs: Slice<NamedScheme>,
    impls: Slice<Impl>
} derive(Eq)

pub fn empty_module() -> Module {
    Module {
        go_import_path: "",
        go_pkg_name: "",
        same_package: false,
        deps: slice::empty(),
        adts: slice::empty(),
        records: slice::empty(),
        interfaces: slice::empty(),
        aliases: slice::empty(),
        funcs: slice::empty(),
        impls: slice::empty()
    }
}
