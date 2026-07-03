package server

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"go.lsp.dev/protocol"

	"rei.dev/lsp/internal/workspace"
)

// repoReiFiles returns every .rei source under the repo's example/stdlib/bootstrap
// trees, located relative to this test file. It skips the test if none are found
// (e.g. a trimmed checkout) so the suite stays portable.
func repoReiFiles(t *testing.T) []string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Skip("no caller info")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
	var out []string
	for _, sub := range []string{"examples", "stdlib", "bootstrap"} {
		_ = filepath.WalkDir(filepath.Join(root, sub), func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(p, ".rei") {
				out = append(out, p)
			}
			return nil
		})
	}
	if len(out) == 0 {
		t.Skip("no .rei files found under repo root")
	}
	return out
}

type absTok struct {
	line, char, length uint32
	typ, mods          uint32
}

func decodeStream(data []uint32) []absTok {
	var out []absTok
	var line, char uint32
	for i := 0; i+5 <= len(data); i += 5 {
		dl, dc := data[i], data[i+1]
		if dl == 0 {
			char += dc
		} else {
			line += dl
			char = dc
		}
		out = append(out, absTok{line, char, data[i+2], data[i+3], data[i+4]})
	}
	return out
}

// TestAudit_AllFilesValidTokenStream asserts every repo .rei file yields a
// spec-valid semantic-token stream: a multiple of 5, strictly increasing,
// non-overlapping, in-range, and never extending past the end of its line.
func TestAudit_AllFilesValidTokenStream(t *testing.T) {
	maxMods := uint32(1) << len(semanticTokenModifiers)
	for _, path := range repoReiFiles(t) {
		t.Run(filepath.Base(path), func(t *testing.T) {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			doc := workspace.New().Update("file://"+path, string(src), 1)
			res, err := (&Server{}).semanticTokens(context.Background(), doc)
			if err != nil {
				t.Fatalf("semanticTokens error: %v", err)
			}
			if len(res.Data)%5 != 0 {
				t.Fatalf("data length %d not a multiple of 5", len(res.Data))
			}
			lines := strings.Split(string(src), "\n")
			lineU16 := make([]uint32, len(lines))
			for i, l := range lines {
				lineU16[i] = utf16Len(strings.TrimSuffix(l, "\r"))
			}
			toks := decodeStream(res.Data)
			for i, tk := range toks {
				if tk.length == 0 {
					t.Errorf("tok %d: zero length at %d:%d", i, tk.line, tk.char)
				}
				if int(tk.typ) >= len(semanticTokenTypes) {
					t.Errorf("tok %d: type index %d out of range", i, tk.typ)
				}
				if tk.mods >= maxMods {
					t.Errorf("tok %d: modifier bits %d out of range", i, tk.mods)
				}
				if int(tk.line) < len(lineU16) && tk.char+tk.length > lineU16[tk.line] {
					t.Errorf("tok %d at %d:%d len %d extends past line end (%d)", i, tk.line, tk.char, tk.length, lineU16[tk.line])
				}
				if i > 0 {
					p := toks[i-1]
					if tk.line < p.line || (tk.line == p.line && tk.char < p.char) {
						t.Errorf("tok %d not sorted: (%d:%d) after (%d:%d)", i, tk.line, tk.char, p.line, p.char)
					}
					if tk.line == p.line && tk.char < p.char+p.length {
						t.Errorf("tok %d overlaps previous: (%d:%d) starts before prev end %d", i, tk.line, tk.char, p.char+p.length)
					}
				}
			}
		})
	}
}

// TestAudit_NoPanicHoverAndSymbols hovers at the start of every token and runs
// documentSymbol for every repo file, asserting nothing panics.
func TestAudit_NoPanicHoverAndSymbols(t *testing.T) {
	srv := &Server{}
	for _, path := range repoReiFiles(t) {
		t.Run(filepath.Base(path), func(t *testing.T) {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			doc := workspace.New().Update("file://"+path, string(src), 1)
			if _, err := srv.documentSymbol(context.Background(), doc); err != nil {
				t.Errorf("documentSymbol error: %v", err)
			}
			for _, tk := range doc.Tokens {
				line := uint32(0)
				if tk.Pos.Line > 0 {
					line = uint32(tk.Pos.Line - 1)
				}
				ch := utf16Col(string(src), tk.Pos)
				if _, err := srv.hover(context.Background(), doc, protocol.Position{Line: line, Character: ch}); err != nil {
					t.Errorf("hover error at %d:%d: %v", line, ch, err)
				}
			}
		})
	}
}

// FuzzSemanticTokens asserts the builder never panics and always emits a
// spec-valid stream on arbitrary input (matches the lexer/parser/typecheck fuzzers).
func FuzzSemanticTokens(f *testing.F) {
	seeds := []string{
		"", "   ", "\n\n\n", "// only a comment\n", "/* unclosed", `"unterminated`,
		"fn f() -> Int { 1 }\n", "type T<a> = MkT(a)\n", "é日本\nfn f() {}\n",
		"r#\"raw\"#\n", "let mut x = 0\nx = x + 1\n", "match", "impl T { fn m(&self) {} }",
		"fn f<a, b>(x: Slice<Map<a, b>>) -> Int { 0 }\n",
	}
	seeds = append(seeds, repoSeedSources()...)
	for _, s := range seeds {
		f.Add(s)
	}
	maxMods := uint32(1) << len(semanticTokenModifiers)
	f.Fuzz(func(t *testing.T, src string) {
		doc := workspace.New().Update("file:///fuzz.rei", src, 1)
		res, err := (&Server{}).semanticTokens(context.Background(), doc)
		if err != nil {
			t.Fatalf("semanticTokens returned error: %v", err)
		}
		if len(res.Data)%5 != 0 {
			t.Fatalf("data length %d not a multiple of 5", len(res.Data))
		}
		lines := strings.Split(src, "\n")
		lineU16 := make([]uint32, len(lines))
		for i, l := range lines {
			lineU16[i] = utf16Len(strings.TrimSuffix(l, "\r"))
		}
		toks := decodeStream(res.Data)
		for i, tk := range toks {
			if tk.length == 0 || int(tk.typ) >= len(semanticTokenTypes) || tk.mods >= maxMods {
				t.Fatalf("tok %d invalid: len=%d typ=%d mods=%d", i, tk.length, tk.typ, tk.mods)
			}
			if int(tk.line) < len(lineU16) && tk.char+tk.length > lineU16[tk.line] {
				t.Fatalf("tok %d past line end at %d:%d len %d (line len %d)", i, tk.line, tk.char, tk.length, lineU16[tk.line])
			}
			if i > 0 {
				p := toks[i-1]
				if tk.line < p.line || (tk.line == p.line && tk.char < p.char+p.length) {
					t.Fatalf("tok %d out of order/overlapping with %d", i, i-1)
				}
			}
		}
	})
}

func repoSeedSources() []string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return nil
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
	var out []string
	for _, sub := range []string{"examples", "stdlib"} {
		_ = filepath.WalkDir(filepath.Join(root, sub), func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(p, ".rei") {
				if b, e := os.ReadFile(p); e == nil {
					out = append(out, string(b))
				}
			}
			return nil
		})
	}
	return out
}

// TestAudit_ConcurrentAccess exercises concurrent Update + reads on one workspace
// to surface data races (run with -race).
func TestAudit_ConcurrentAccess(t *testing.T) {
	files := repoReiFiles(t)
	if len(files) > 6 {
		files = files[:6]
	}
	srcs := make([]string, len(files))
	for i, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		srcs[i] = string(b)
	}
	ws := workspace.New()
	srv := &Server{}
	const uri = "file:///race.rei"
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := range 40 {
				ws.Update(uri, srcs[(g+i)%len(srcs)], int32(i+1))
				if doc, ok := ws.Get(uri); ok {
					_, _ = srv.semanticTokens(context.Background(), doc)
					_, _ = srv.documentSymbol(context.Background(), doc)
					_, _ = srv.hover(context.Background(), doc, protocol.Position{Line: 1, Character: 2})
				}
			}
		}(g)
	}
	wg.Wait()
}
