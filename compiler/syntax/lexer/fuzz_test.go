package lexer

import (
	"testing"

	"rei.dev/compiler/syntax/token"
)

// FuzzLex asserts the lexer never panics, always terminates with an EOF, and
// produces tokens whose spans stay within the input — on any byte string.
func FuzzLex(f *testing.F) {
	seeds := []string{
		"",
		"fn add(a: Int) -> Int { a }",
		"Map<k, List<v>>",
		`let s = "a\"b" ; let r = r#"raw"#`,
		"1..5  t.0  0xFF  6.02e23",
		"|x| x |> f |> g",
		"/* nested /* comment */ */ 'a'",
		"\n\n\t  \r\n",
		"`",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		toks, _ := Tokenize(src)
		if len(toks) == 0 || toks[len(toks)-1].Kind != token.EOF {
			t.Fatalf("token stream must end in EOF: %v", toks)
		}
		for _, tk := range toks {
			if tk.Pos.Offset < 0 || tk.End.Offset > len(src) || tk.End.Offset < tk.Pos.Offset {
				t.Fatalf("token span out of range: %+v (len=%d)", tk, len(src))
			}
		}
	})
}
