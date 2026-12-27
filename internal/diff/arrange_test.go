package diff

import (
	"fmt"
	"strings"
	"testing"
)

// show writes the hunks of a file as a diff.
func show(f *File) string {
	var b strings.Builder
	for _, h := range f.Hunks {
		fmt.Fprintf(&b, "%s %s\n", h.Header(), h.Section)
		for _, l := range h.Lines {
			mark := ""
			if l.Uncommitted {
				mark = " *"
			}
			fmt.Fprintf(&b, "%c%s%s\n", l.Kind, l.Text, mark)
		}
	}
	return b.String()
}

func parseOne(t *testing.T, text string) *File {
	t.Helper()
	files, err := Parse("diff --git a/x b/x\n--- a/x\n+++ b/x\n" + text)
	if err != nil || len(files) != 1 {
		t.Fatalf("%d files, %v", len(files), err)
	}
	return &files[0]
}

func TestHideSpace(t *testing.T) {
	t.Parallel()
	tests := map[string]struct{ diff, want string }{
		"a block in a new if": {
			"@@ -10,8 +10,10 @@ func main() {\n a\n b\n c\n-one()\n-two()\n+if ok {\n+\tone()\n+\ttwo()\n+}\n d\n e\n f\n",
			"@@ -10,8 +10,10 @@ func main() {\n a\n b\n c\n+if ok {\n \tone()\n \ttwo()\n+}\n d\n e\n f\n",
		},
		"only whitespace": {
			"@@ -1,3 +1,3 @@\n a\n-  b\n+b\n c\n@@ -20,2 +20,2 @@\n-x y\n+xy\t\r\n z\n", "",
		},
		"the context gets smaller, and one hunk becomes two": {
			"@@ -1,11 +1,11 @@ start\n-a\n+A\n-1\n-2\n-3\n-4\n-func x() {\n-6\n-7\n-8\n-9\n+ 1\n+ 2\n+ 3\n+ 4\n+func  x() {\n+ 6\n+ 7\n+ 8\n+ 9\n-b\n+B\n",
			"@@ -1,4 +1,4 @@ start\n-a\n+A\n  1\n  2\n  3\n@@ -8,4 +8,4 @@ func  x() {\n  7\n  8\n  9\n-b\n+B\n",
		},
		"a hunk without old lines keeps its numbers": {
			"@@ -4,0 +5,2 @@\n+a\n+b\n@@ -9 +11 @@\n-c\n+ c\n",
			"@@ -4,0 +5,2 @@ \n+a\n+b\n",
		},
		"nothing to hide": {
			"@@ -1,2 +1,2 @@\n-a\n+b\n c\n", "@@ -1,2 +1,2 @@ \n-a\n+b\n c\n",
		},
	}
	for name, tt := range tests {
		f := parseOne(t, tt.diff)
		before := show(f)
		if got := show(f.Arrange(Options{HideSpace: true})); got != tt.want {
			t.Errorf("%s: got\n%s\nwant\n%s", name, got, tt.want)
		}
		if show(f) != before || show(f.Arrange(Options{})) != before {
			t.Errorf("%s: the file changed", name)
		}
	}
}

func TestHideSpaceKeepsUncommittedMarks(t *testing.T) {
	t.Parallel()
	f := parseOne(t, "@@ -1,2 +1,3 @@\n-a\n-b\n+ a\n+new\n+c\n")
	MarkAll([]File{*f})
	want := "@@ -1,2 +1,3 @@ \n  a\n-b *\n+new *\n+c *\n"
	if got := show(f.Arrange(Options{HideSpace: true})); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// TestHideSpaceInLargeHunk checks that the search stops in time.
func TestHideSpaceInLargeHunk(t *testing.T) {
	t.Parallel()
	var old, new strings.Builder
	const n = 30000
	for i := range n {
		fmt.Fprintf(&old, "-old %d\n", i)
		fmt.Fprintf(&new, "+new %d\n", i)
	}
	f := parseOne(t, fmt.Sprintf("@@ -1,%d +1,%d @@\n%s%s", n, n, old.String(), new.String()))
	if got := f.Arrange(Options{HideSpace: true}); got != f {
		t.Error("the lines changed")
	}
}
