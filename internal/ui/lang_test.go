package ui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"
)

// wording collects the English text of the interface from the source: what tr
// and its helpers are called with, and every other literal that reads like
// something to show. Those are stored first and translated when drawn.
func wording(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	phrase := regexp.MustCompile(`^[A-Z][A-Za-z’'-]*[ …].*|^[A-Z].*[a-z].*[.?…]$`)
	// The same in every language: the name, diagnostic codes, date layouts.
	code := regexp.MustCompile(`^(Discodle |(HTTP|REST|WS) .*|(MFA|Session) · .*|Jan 2.*)$`)
	note := func(set *token.FileSet, e ast.Expr, always bool) {
		lit, ok := e.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return
		}
		s, _ := strconv.Unquote(lit.Value)
		if out[s] == "" && (always || phrase.MatchString(s) && !code.MatchString(s)) {
			out[s] = set.Position(lit.Pos()).String()
		}
	}
	files, _ := filepath.Glob("*.go")
	theirs, _ := filepath.Glob("../client/*.go")
	if len(files) < 10 || len(theirs) < 10 {
		t.Fatal("no source files")
	}
	for _, name := range append(files, theirs...) {
		base := filepath.Base(name)
		// The live connection reports codes and never text.
		if strings.HasSuffix(name, "_test.go") || base == "zh_tw.go" || base != name && strings.HasPrefix(base, "live") {
			continue
		}
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BasicLit:
				note(set, n, false)
			case *ast.CallExpr:
				f, _ := n.Fun.(*ast.Ident)
				switch {
				case f == nil || len(n.Args) == 0:
				case f.Name == "tr", f.Name == "trf":
					note(set, n.Args[0], true)
				case f.Name == "named" && len(n.Args) == 2:
					note(set, n.Args[0], true)
					note(set, n.Args[1], true)
				}
			}
			return true
		})
	}
	for _, c := range cities {
		out[c.name] = "place.go: cities"
	}
	for d := range 7 {
		out[time.Weekday(d).String()] = "clock.go: weekdays"
	}
	return out
}

func TestTranslation(t *testing.T) {
	used := wording(t)
	for s, at := range used {
		if zhTW[s] == "" {
			t.Errorf("%s: not translated: %q", at, s)
		}
	}
	p, err := newPaper("../../assets")
	if err != nil {
		t.Fatal(err)
	}
	verb := regexp.MustCompile(`%[^%]`)
	// Beside Han characters, punctuation is full-width and words keep a space.
	halfWidth := regexp.MustCompile(`\p{Han}[,.;:?!()]|[,;:?!()]\p{Han}`)
	tight := regexp.MustCompile(`\p{Han}[A-Za-z0-9%/@]|[A-Za-z0-9]\p{Han}`)
	for s, z := range zhTW {
		if used[s] == "" {
			t.Errorf("no longer used: %q", s)
		}
		if a, b := verb.FindAllString(s, -1), verb.FindAllString(z, -1); !slices.Equal(a, b) {
			t.Errorf("%q takes %v, %q takes %v", s, a, z, b)
		}
		for _, end := range []struct{ en, zh string }{{".", "。"}, {"…", "…"}, {"?", "？"}} {
			if strings.HasSuffix(s, end.en) != strings.HasSuffix(z, end.zh) {
				t.Errorf("%q and %q end differently", s, z)
			}
		}
		if bad := halfWidth.FindString(z); bad != "" {
			t.Errorf("%q: half-width punctuation in %q", s, bad)
		}
		if bad := tight.FindString(z); bad != "" {
			t.Errorf("%q: no space in %q", s, bad)
		}
		if strings.Contains(s, "   ") != strings.Contains(z, "   ") || strings.Count(s, "·") != strings.Count(z, "·") {
			t.Errorf("%q and %q are divided differently", s, z)
		}
		for _, text := range []string{s, z} {
			for _, c := range text {
				if _, r, _ := p.glyph(c, 30); r != c && !unicode.IsSpace(c) {
					t.Errorf("%q cannot be drawn in %q", c, text)
				}
			}
		}
	}
}
