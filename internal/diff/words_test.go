package diff

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// marked puts brackets around the changed parts of the lines.
func marked(lines []string, spans [][]Span) []string {
	var out []string
	for i, l := range lines {
		var b strings.Builder
		at := 0
		for _, s := range spans[i] {
			b.WriteString(l[at:s.From] + "[" + l[s.From:s.To] + "]")
			at = s.To
		}
		out = append(out, b.String()+l[at:])
	}
	return out
}

func TestChangedWords(t *testing.T) {
	t.Parallel()
	tests := map[string]struct{ removed, added, wantOld, wantNew []string }{
		"one word": {
			[]string{"if throttle.Exceeded(addr) {"}, []string{"if limiter.Exceeded(addr) {"},
			[]string{"if [throttle].Exceeded(addr) {"}, []string{"if [limiter].Exceeded(addr) {"},
		},
		"only new text": {
			[]string{"call(a)"}, []string{"call(a, b)"},
			[]string{"call(a)"}, []string{"call(a[, b])"},
		},
		"words beside each other are one part": {
			[]string{"// the old long name of this thing"}, []string{"// the new short name of this thing"},
			[]string{"// the [old long] name of this thing"}, []string{"// the [new short] name of this thing"},
		},
		"indent": {
			[]string{"\treturn nil"}, []string{"\t\treturn nil"},
			[]string{"[\t]return nil"}, []string{"[\t\t]return nil"},
		},
		"different lines": {
			[]string{"return nil"}, []string{"for i := range items {"},
			[]string{"return nil"}, []string{"for i := range items {"},
		},
		"a new line before the changed line": {
			[]string{"total := count(items)"}, []string{"// Count first.", "total := count(all)"},
			[]string{"total := count([items])"}, []string{"// Count first.", "total := count([all])"},
		},
		"a removed line between": {
			[]string{"first := open(a)", "log.Print(message)", "second := open(b)"}, []string{"first := open(x)", "second := open(y)"},
			[]string{"first := open([a])", "log.Print(message)", "second := open([b])"}, []string{"first := open([x])", "second := open([y])"},
		},
		"letters with accents": {
			[]string{"namn = cafe\u0301 1"}, []string{"namn = cafe 1"},
			[]string{"namn = [cafe\u0301] 1"}, []string{"namn = [cafe] 1"},
		},
		"nothing added": {[]string{"a"}, nil, []string{"a"}, nil},
	}
	for name, tt := range tests {
		old, new := ChangedWords(tt.removed, tt.added)
		if got := marked(tt.removed, old); !slices.Equal(got, tt.wantOld) {
			t.Errorf("%s: removed lines: got %q, want %q", name, got, tt.wantOld)
		}
		if got := marked(tt.added, new); !slices.Equal(got, tt.wantNew) {
			t.Errorf("%s: added lines: got %q, want %q", name, got, tt.wantNew)
		}
	}
}

// TestMatch compares the length of the result with a slow and simple method.
func TestMatch(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewPCG(1, 2))
	list := func() []int32 {
		out := make([]int32, random.IntN(12))
		for i := range out {
			out[i] = random.Int32N(4)
		}
		return out
	}
	for range 5000 {
		a, b := list(), list()
		pairs, ok := match(a, b, 100)
		if !ok {
			t.Fatalf("%v %v: no result", a, b)
		}
		last := [2]int{-1, -1}
		for _, p := range pairs {
			if p[0] <= last[0] || p[1] <= last[1] || a[p[0]] != b[p[1]] {
				t.Fatalf("%v %v: bad pairs %v", a, b, pairs)
			}
			last = p
		}
		best := make([][]int, len(a)+1)
		best[len(a)] = make([]int, len(b)+1)
		for i := len(a) - 1; i >= 0; i-- {
			best[i] = make([]int, len(b)+1)
			for j := len(b) - 1; j >= 0; j-- {
				best[i][j] = max(best[i+1][j], best[i][j+1])
				if a[i] == b[j] {
					best[i][j] = max(best[i][j], 1+best[i+1][j+1])
				}
			}
		}
		if len(pairs) != best[0][0] {
			t.Fatalf("%v %v: got %d pairs, want %d", a, b, len(pairs), best[0][0])
		}
		edits := len(a) + len(b) - 2*len(pairs)
		if _, ok := match(a, b, edits); !ok {
			t.Fatalf("%v %v: no result with the limit %d", a, b, edits)
		}
		if _, ok := match(a, b, edits-1); ok && edits > 0 {
			t.Fatalf("%v %v: a result with the limit %d", a, b, edits-1)
		}
	}
}
