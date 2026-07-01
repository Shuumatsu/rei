package codegen

// Usage is the per-file record of the runtime support a file's generated Go needs:
// which prelude types/helpers were referenced and which Go imports were pulled in.
// It is populated as a side effect at each emission site (the single source of
// truth — the flag is set exactly where the corresponding Go is produced), never by
// a separate analysis pass. The per-file Usages are merged for the package, then
// finalized by runtime() at assembly — which derives transitive flags (a used
// option./result. combinator pulls in Option/Result) and adds the imports the
// prelude itself needs — before the prelude and import block are emitted
// (DYNAMICS.md §2/§3).
//
// Fields are kept flat so a bodyCtx that embeds *Usage resolves `c.usedOption` /
// `c.imports[...]` without a qualifier.
type Usage struct {
	imports       map[string]bool
	usedOption    bool
	usedResult    bool
	usedShow      bool // the program uses debug.print/printf, so emit reiShow
	usedTuples    map[int]bool
	usedModuleF   map[string]bool // "option.then", "slice.map", …
	usedFFIOption bool            // FFI *T → Option<&T> nil-safety helper
	usedFFIOptErr bool            // FFI error → Option<Error> nil-safety helper
	usedFFITuple  map[int]bool    // FFI multi-return → tuple shim helper, by arity
	usedFFIUnopt  bool            // construction: Option<&T> → Go *T (Some→p, None→nil)
	usedFFIUnoptS bool            // construction: Slice<Option<&T>> → Go []*T
}

func newUsage() *Usage {
	return &Usage{
		imports:      map[string]bool{},
		usedTuples:   map[int]bool{},
		usedFFITuple: map[int]bool{},
		usedModuleF:  map[string]bool{},
	}
}

// merge folds another file's Usage into u (a monoid union), so the package's
// assembled prelude/imports cover every file generated independently.
func (u *Usage) merge(o *Usage) {
	for k := range o.imports {
		u.imports[k] = true
	}
	u.usedOption = u.usedOption || o.usedOption
	u.usedResult = u.usedResult || o.usedResult
	u.usedShow = u.usedShow || o.usedShow
	u.usedFFIOption = u.usedFFIOption || o.usedFFIOption
	u.usedFFIOptErr = u.usedFFIOptErr || o.usedFFIOptErr
	u.usedFFIUnopt = u.usedFFIUnopt || o.usedFFIUnopt
	u.usedFFIUnoptS = u.usedFFIUnoptS || o.usedFFIUnoptS
	for k := range o.usedTuples {
		u.usedTuples[k] = true
	}
	for k := range o.usedFFITuple {
		u.usedFFITuple[k] = true
	}
	for k := range o.usedModuleF {
		u.usedModuleF[k] = true
	}
}
