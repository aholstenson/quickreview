package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/aholstenson/quickreview/internal/review"
)

// copies presses a key and returns the text that goes to the clipboard.
func (a *app) copies(key string) string {
	a.t.Helper()
	batch, ok := a.press(key)().(tea.BatchMsg)
	if !ok {
		a.t.Fatalf("%s does not copy", key)
	}
	text := fmt.Sprint(batch[0]())
	a.run(batch[1])
	return text
}

func TestCopyOnlyNewComments(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.goTo("Retry-After")
	a.comment("Round up.")
	a.goTo("return r.RemoteAddr")
	a.keys("f")
	a.want("y copies 2 comments")
	a.wantNot("   sent")
	a.keys("y")
	a.want("Sent 2 comments", "Comment  line 15   sent", "line 28, no comment   sent", "Y copies 2 comments again", "2 open")

	// Nothing is new, and y only saves the files.
	a.keys("y")
	a.want("Saved the review", "no new comments to copy. Y copies 2 comments again")
	a.keys("p")
	a.want("There are no new comments. Y copies 2 comments again.")
	a.keys("esc")

	a.goTo("X-API-Key")
	a.comment("Trim the key.")
	a.want("y copies 1 new comment")
	a.keys("p")
	a.want("1 new comment, sent and resolved ones are left out", "Trim the key.")
	if n := a.preview.count; n != 1 || len(a.preview.start) != 1 {
		t.Errorf("the preview has %d comments", n)
	}
	if text := a.copies("y"); strings.Count(text, "At `") != 1 || !strings.Contains(text, "Trim the key.") {
		t.Errorf("y does not copy only the new comment:\n%s", text)
	}
	a.want("Sent 1 comment", "Y copies 3 comments again")
	a.keys("esc")

	// The state is in the saved review.
	a.start(144, 60)
	a.want("Y copies 3 comments again")
	if text := a.copies("Y"); strings.Count(text, "At `") != 3 {
		t.Errorf("Y does not copy all comments:\n%s", text)
	}
	a.want("Sent 3 comments")
}

func TestEditedAndReopenedCommentsAreNew(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.goTo("Retry-After")
	a.comment("Round up.")
	a.goTo("return r.RemoteAddr")
	a.keys("f", "y")
	a.want("Y copies 2 comments again")

	// Only a different text makes a comment new.
	a.showNote(a.store.Data.Comments[0].ID)
	a.keys("e", "enter")
	a.want("Y copies 2 comments again")
	a.keys("e")
	a.send(tea.PasteMsg{Content: " Always."})
	a.keys("enter")
	a.want("y copies 1 new comment")
	a.keys("y")

	// Text for a sent flag makes it new.
	a.showNote(a.store.Data.Comments[1].ID)
	a.keys("e")
	a.send(tea.PasteMsg{Content: "Is this safe?"})
	a.keys("enter")
	a.want("y copies 1 new comment")
	a.keys("y")

	a.keys("r")
	a.want("Y copies 1 comment again")
	a.keys("r")
	a.want("y copies 1 new comment")
	a.keys("y")

	// A change of the code by the agent does not make a comment new.
	a.fix()
	a.want("the code changed   sent", "S shows 1 changed file")
	a.keys("S")
	a.want("Y copies 2 comments again")
}

func TestEditDuringCopyStaysNew(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.goTo("Retry-After")
	a.comment("Round up.")
	copied := copiedMsg{comments: slices.Clone(a.store.Data.Comments), direct: true, seen: reviewState{a.repo, a.store, a.snap}}
	a.change(func(d *review.Data) { d.Comments[0].Body = "Round down." })
	a.send(copied)
	a.want("Copied 1 comment", "y copies 1 comment")
	a.goTo("X-API-Key")
	a.comment("Second")
	a.send(copiedMsg{comments: a.store.Data.Comments[:1], direct: true, seen: reviewState{a.repo, a.store, a.snap}})
	a.want("Copied 1 comment", "Y copies all 2 open comments")
}
