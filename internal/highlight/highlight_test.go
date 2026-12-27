package highlight

import (
	"strings"
	"testing"
)

func TestLinesKeepText(t *testing.T) {
	src := "package a\n\n/* a\nb */\nfunc f() string { return `x\ny` }\n"
	lines := Lines("dir/a.go", src)
	want := strings.Split(src, "\n")
	for i, w := range want[:len(want)-1] {
		got := ""
		for _, s := range lines[i] {
			got += s.Text
		}
		if got != w {
			t.Errorf("line %d: got %q, want %q", i+1, got, w)
		}
	}
	if s := lines[3][0]; s.Class != Comment {
		t.Errorf("the second line of a block comment has class %d", s.Class)
	}
	if s := lines[0][0]; s.Text != "package" || s.Class != Keyword {
		t.Errorf("got %+v", s)
	}
}

func TestUnknownLanguage(t *testing.T) {
	if Lines("file.unknown-type", "x") != nil || Language("file.unknown-type") != "" {
		t.Error("want no result for an unknown language")
	}
	if got := Language("x/a.go"); got != "go" {
		t.Errorf("got %q", got)
	}
}
