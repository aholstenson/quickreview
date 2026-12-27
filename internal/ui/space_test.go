package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/aholstenson/quickreview/internal/review"
)

// indented changes the indent of the code, and one line in it.
var indented = strings.NewReplacer("\t", "\t\t", "RemoteAddr", "Host").Replace(middlewareCommitted)

func newSpaceApp(t *testing.T) *app {
	t.Helper()
	a := newApp(t, 144, 60)
	a.git("add", "-A")
	a.git("commit", "-q", "-m", "All")
	a.write("internal/server/middleware.go", middlewareCommitted)
	a.write("a.txt", "one\ntwo\n")
	a.git("add", "-A")
	a.git("commit", "-q", "-m", "Before the indent")
	a.git("branch", "-f", "main")
	a.write("internal/server/middleware.go", indented)
	a.write("a.txt", "one\n  two\n")
	a.start(144, 60)
	return a
}

func TestHideWhitespace(t *testing.T) {
	t.Parallel()
	a := newSpaceApp(t)
	a.wantNot("whitespace hidden", "Only whitespace changes")
	a.goTo("return r.Host")
	print := a.doc.files[a.currentFile()].fingerprint
	a.keys("w")
	a.want("○ whitespace hidden", "internal/server/middleware.go  +1 −1", "a.txt", "Only whitespace changes, w shows them")
	if l := a.lineAtCursor(); strings.TrimSpace(l) != "return r.Host" {
		t.Errorf("the cursor is on %q", l)
	}
	if a.doc.files[a.currentFile()].fingerprint != print {
		t.Error("the fingerprint changed")
	}
	// Only the word has a mark, and not the indent.
	if got := a.colored(darkTheme.addedWordCursor); len(got) != 1 || got[0] != "Host" {
		t.Errorf("got the marks %q", got)
	}

	// The hidden lines can open, and stay without their changes after a load.
	a.goToGap(0)
	a.keys("enter", "enter")
	a.want("internal/server/middleware.go  +1 −1", "package server")
	a.write("b.txt", "new\n")
	a.send(tea.FocusMsg{})
	a.want("b.txt", "internal/server/middleware.go  +1 −1", "package server", "Only whitespace changes")

	a.click("○ whitespace hidden")
	a.wantNot("whitespace hidden", "Only whitespace changes", "+1 −1  ● 2 lines")
	a.want("package server")
}

// TestColorsHaveTheTextOfTheLine is important because the screen shows the text
// of the colored parts.
func TestColorsHaveTheTextOfTheLine(t *testing.T) {
	t.Parallel()
	a := newSpaceApp(t)
	f := a.doc.files[a.doc.byPath["internal/server/middleware.go"]]
	for _, hide := range []bool{true, false, true} {
		f = f.arranged(hide, nil)
		colored := 0
		for h := range f.Hunks {
			for i, l := range f.Hunks[h].Lines {
				spans := f.lineSpans(h, i)
				if spans == nil {
					continue
				}
				colored++
				text := ""
				for _, s := range spans {
					text += s.Text
				}
				if want := clean(l.Text); text != want {
					t.Errorf("hide %t: the line %c%q has the text %q", hide, l.Kind, want, text)
				}
			}
		}
		if colored == 0 {
			t.Errorf("hide %t: there are no colors", hide)
		}
	}
}

func TestHideWhitespaceInOtherScopes(t *testing.T) {
	t.Parallel()
	a := newSpaceApp(t)
	a.git("commit", "-q", "-a", "-m", "Indent")
	a.send(tea.FocusMsg{})
	a.keys("w", ".")
	if a.doc.commit == nil {
		t.Fatal("no commit is on the screen")
	}
	a.want("internal/server/middleware.go  +1 −1", "Only whitespace changes")
	a.keys("w")
	a.wantNot("Only whitespace changes")
	// This document was on the screen with hidden changes.
	a.keys("esc")
	a.wantNot("Only whitespace changes")
}

func TestCommentsWithHiddenWhitespace(t *testing.T) {
	t.Parallel()
	a := newSpaceApp(t)
	a.goTo("\t\tkey := clientKey(r)")
	a.comment("Why this indent?")
	a.goTo("two")
	a.comment("Undo this")
	a.keys("w")
	a.want("Undo this")
	a.write("b.txt", "new\n")
	a.send(tea.FocusMsg{})
	for _, c := range a.store.Data.Comments {
		if c.Outdated {
			t.Errorf("the comment %q is outdated", c.Body)
		}
	}
	a.want("Undo this")

	// A comment on a context line gets the text of the new version.
	a.goTo("return k")
	a.comment("Explain this")
	if c := a.store.Data.Comments[2]; c.Outdated || c.Side != review.New || c.Excerpt[0].Text != "\t\t\t\treturn k" {
		t.Errorf("got the comment %+v", c)
	}
}

func TestWhitespaceShowsForItsComment(t *testing.T) {
	t.Parallel()
	a := newSpaceApp(t)
	a.git("commit", "-q", "-a", "-m", "Indent")
	a.write("a.txt", "three\n")
	a.send(tea.FocusMsg{})
	a.keys(".", ".")
	if a.doc.commit == nil {
		t.Fatal("no commit is on the screen")
	}
	a.goTo("  two")
	a.comment("Only in this commit")
	id := a.store.Data.Comments[0].ID
	a.keys("w")
	if a.showNote(id) {
		t.Error("the comment shows, but its line is hidden")
	}
	a.run(a.openNote(id))
	a.want("They show again")
	if a.display.hideSpace {
		t.Error("the whitespace changes are hidden")
	}
}
