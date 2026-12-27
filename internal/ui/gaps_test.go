package ui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/aholstenson/quickreview/internal/diff"
)

// numbered returns a file with 200 lines and some changed lines.
func numbered(changed ...int) string {
	var b strings.Builder
	for i := 1; i <= 200; i++ {
		text := fmt.Sprintf("line %d.", i)
		for _, c := range changed {
			if c == i {
				text = fmt.Sprintf("changed %d.", i)
			}
		}
		b.WriteString(text + "\n")
	}
	return b.String()
}

// newGapApp shows a file with changes in the lines 50, 80 and 180.
func newGapApp(t *testing.T) *app {
	t.Helper()
	a := newApp(t, 144, 60)
	a.git("add", "-A")
	a.git("commit", "-q", "-m", "All")
	a.write("long.txt", numbered())
	a.git("add", "-A")
	a.git("commit", "-q", "-m", "Long file")
	a.git("branch", "-f", "main")
	a.write("long.txt", numbered(50, 80, 180))
	a.start(144, 60)
	return a
}

// goToGap moves to the gap before a hunk, or to the last gap of the file.
func (a *app) goToGap(hunk int) {
	a.t.Helper()
	for i := range a.rows.rows {
		r := &a.rows.rows[i]
		if r.isGap() && (r.kind == rowHunk && int(r.hunk) == hunk || r.kind == rowRest && hunk == len(a.doc.files[r.file].Hunks)) {
			a.focus = panelDiff
			a.moveTo(i)
			return
		}
	}
	a.t.Fatalf("there is no gap at the hunk %d", hunk)
}

// headers returns the ranges of the hunks of the first file.
func (a *app) headers() string {
	var out []string
	for _, h := range a.doc.files[0].Hunks {
		out = append(out, h.Header())
	}
	return strings.Join(out, " ")
}

func (a *app) wantHeaders(want string) {
	a.t.Helper()
	if got := a.headers(); got != want {
		a.t.Errorf("got the hunks %s, want %s", got, want)
	}
}

func TestOpenGaps(t *testing.T) {
	t.Parallel()
	a := newGapApp(t)
	a.wantHeaders("@@ -47,7 +47,7 @@ @@ -77,7 +77,7 @@ @@ -177,7 +177,7 @@")
	a.want("46 hidden lines", "23 hidden lines", "93 hidden lines", "⋯ Rest of the file")

	// The first gap opens from its end.
	a.goToGap(0)
	a.want("enter shows more", "enter show more lines")
	a.keys("enter")
	a.wantHeaders("@@ -27,27 +27,27 @@ @@ -77,7 +77,7 @@ @@ -177,7 +177,7 @@")
	a.keys("enter")
	a.want("6 hidden lines", "enter shows them")
	a.keys("enter")
	a.wantHeaders("@@ -1,53 +1,53 @@ @@ -77,7 +77,7 @@ @@ -177,7 +177,7 @@")
	if l := a.lineAtCursor(); l != "line 1." {
		t.Errorf("the cursor is on %q", l)
	}

	// A gap between two hunks opens from both ends, and the cursor stays there.
	a.goToGap(1)
	a.keys("enter")
	a.wantHeaders("@@ -1,63 +1,63 @@ @@ -67,17 +67,17 @@ @@ -177,7 +177,7 @@")
	if r := a.rows.rows[a.cursor]; !r.isGap() || r.hunk != 1 || r.to != 3 {
		t.Errorf("the cursor is on %+v", r)
	}
	a.keys("enter")
	a.wantHeaders("@@ -1,83 +1,83 @@ @@ -177,7 +177,7 @@")
	if l := a.lineAtCursor(); l != "line 64." {
		t.Errorf("the cursor is on %q", l)
	}

	a.goToGap(2)
	a.keys("enter")
	a.wantHeaders("@@ -1,83 +1,83 @@ @@ -177,24 +177,24 @@")
	if l := a.lineAtCursor(); l != "line 184." {
		t.Errorf("the cursor is on %q", l)
	}
	a.wantNot("Rest of the file")

	// Folding the file closes the opened lines.
	a.showFile(0)
	a.keys("enter", "enter")
	a.wantHeaders("@@ -47,7 +47,7 @@ @@ -77,7 +77,7 @@ @@ -177,7 +177,7 @@")
	a.want("Rest of the file", "17 hidden lines")
}

func TestGapAtTheEndCanBeEmpty(t *testing.T) {
	t.Parallel()
	a := newGapApp(t)
	a.write("long.txt", numbered(197))
	a.send(tea.FocusMsg{})
	a.wantHeaders("@@ -194,7 +194,7 @@")
	a.goToGap(1)
	a.keys("enter")
	a.want("No more lines")
	a.wantNot("Rest of the file")
	a.wantHeaders("@@ -194,7 +194,7 @@")

	a.write("long.txt", numbered(199))
	a.send(tea.FocusMsg{})
	a.wantNot("Rest of the file")
}

func TestOpenedLinesStayAfterReload(t *testing.T) {
	t.Parallel()
	a := newGapApp(t)
	a.keys("space")
	a.want("1 viewed")
	a.keys("space")
	print := a.doc.files[0].fingerprint
	a.goToGap(1)
	a.keys("enter")
	a.goTo("line 60.")
	a.comment("Explain this line")
	a.want("Explain this line")
	if a.doc.files[0].fingerprint != print {
		t.Error("the opened lines changed the fingerprint")
	}

	// The new version has more lines above the opened lines.
	a.write("long.txt", "new 1\nnew 2\n"+numbered(50, 80, 180))
	a.steps(func() {
		if a.doc != nil && !a.doc.partial && !strings.Contains(a.screen(), "line 60.") {
			t.Error("the opened lines closed during the load")
		}
	})
	a.want("line 60.", "Explain this line")
	if c := a.store.Data.Comments[0]; c.Start != 62 || c.Outdated {
		t.Errorf("the comment is on line %d, outdated %t", c.Start, c.Outdated)
	}

	// They also stay in the document of the commits.
	a.git("add", "-A")
	a.git("commit", "-q", "-m", "Change")
	a.write("other.txt", "x\n")
	a.send(tea.FocusMsg{})
	a.keys("u")
	a.want("○ uncommitted hidden", "line 60.", "Explain this line")
}

func TestOpenGapOfAChangedFile(t *testing.T) {
	t.Parallel()
	a := newGapApp(t)
	a.write("long.txt", numbered(50, 81, 180))
	a.goToGap(1)
	a.keys("enter")
	a.want("The file changed", "Then try again")
	a.wantHeaders("@@ -47,7 +47,7 @@ @@ -77,7 +77,7 @@ @@ -177,7 +177,7 @@")
	a.send(tea.FocusMsg{})
	a.wantHeaders("@@ -47,17 +47,17 @@ @@ -67,10 +67,10 @@ @@ -78,7 +78,7 @@ @@ -177,7 +177,7 @@")
}

// TestOpenedLinesHaveColors checks that the lines get the colors of the file.
func TestOpenedLinesHaveColors(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.showFile(a.doc.byPath["internal/server/middleware.go"])
	fi := a.currentFile()
	f := a.doc.files[fi]
	a.setOpened(f, []diff.Range{{From: 1, To: 100}})
	a.send(nil)
	f = a.doc.files[fi]
	if len(f.Hunks) != 1 {
		t.Fatalf("got %d hunks", len(f.Hunks))
	}
	for i, l := range f.Hunks[0].Lines {
		if l.Text != "" && f.lineSpans(0, i) == nil {
			t.Errorf("the line %q has no colors", l.Text)
		}
	}
}

func TestClickOnGap(t *testing.T) {
	t.Parallel()
	a := newGapApp(t)
	a.click("46 hidden lines")
	a.click("enter shows more")
	a.want("26 hidden lines")
	a.keys("c")
	a.want("No line here")
}
