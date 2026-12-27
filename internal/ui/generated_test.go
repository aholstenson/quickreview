package ui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestGeneratedFilesStartFolded(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.write("go.sum", "first sum\n")
	a.write("gen/api.txt", "generated text\n")
	a.send(tea.FocusMsg{})
	a.want("generated text", "Generated file, 1 changed line folded, enter shows them")
	a.wantNot("first sum")

	a.write(".gitattributes", "gen/** linguist-generated\n")
	a.send(tea.FocusMsg{})
	a.wantNot("generated text", "first sum")

	// A file that the user opened stays open when it changes.
	a.showFile(a.doc.byPath["go.sum"])
	a.focus = panelDiff
	a.keys("enter")
	a.want("first sum")
	a.write("go.sum", "second sum\n")
	a.send(tea.FocusMsg{})
	a.want("second sum")
	a.wantNot("generated text")

	a.keys("enter")
	a.wantNot("second sum")
}
