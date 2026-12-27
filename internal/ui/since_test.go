package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/aholstenson/quickreview/internal/git"
)

const secondsLine = `w.Header().Set("Retry-After", seconds(wait))`

// fix does the work of an agent after a review: it changes one line.
func (a *app) fix() {
	a.t.Helper()
	a.write("internal/server/middleware.go", strings.Replace(middlewareWork, retryLine, secondsLine, 1))
	a.send(tea.FocusMsg{})
}

func TestSinceReview(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.wantNot("Since review")
	a.keys("S")
	a.want("No review to compare with")

	a.goTo("Retry-After")
	a.comment("Move this to a function")
	a.keys("y")
	a.want("Sent 1 comment", "New     Since review, no changes")
	a.keys("S")
	a.want("since your review, now", "No changes since your last review")

	// The view fills while the agent works.
	a.fix()
	a.want("Since review, 1 file", "internal/server/middleware.go  +1 −1", retryLine, secondsLine, "0 of 1 viewed")
	// The comment is beside the code that it was about.
	a.want("the code changed", "Move this to a function")
	a.wantNot("limits.md", "clientKey(r *http.Request) string")
	a.git("add", "-A")
	a.git("commit", "-q", "-m", "Fix the review")
	a.send(tea.FocusMsg{})
	a.want("Since review, 1 file", secondsLine, "nothing uncommitted")

	// The point is still there after a restart.
	b := a.again()
	b.run(b.Init())
	b.want("Since review, 1 file", "4 files", "S shows 1 changed file")
	b.keys("S")
	b.want("+1 −1", secondsLine, "esc all changes", "Y copies 1 comment again")
	b.keys("esc")
	b.want("4 files")

	// The next review starts again, also without open comments.
	b.keys("S", "n", "r", "y")
	b.want("Saved the review", "Since review, no changes", "No changes since your last review")
}

func TestReviewIsNotSavedAfterUnseenChanges(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.keys("y")
	a.want("Saved the review")
	tree := a.store.Data.Reviewed.Tree
	a.write("docs/limits.md", "# Limits\n\nUnseen.\n")
	a.keys("y")
	a.want("The files changed during your review", "S still compares with your earlier review", "Since review, 1 file", "Unseen.")
	if a.store.Data.Reviewed.Tree != tree {
		t.Error("the review hides a change that was not on the screen")
	}
	a.keys("y")
	a.want("Saved the review", "Since review, no changes")
}

func TestCommentsOnChangesSinceReview(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.keys("y")
	a.fix()
	a.keys("S")
	a.goTo("strconv.Itoa")
	a.comment("Keep this line")
	a.want("Keep this line")
	a.goTo("seconds(wait)")
	a.comment("Where is this function?")
	a.want("Keep this line", "Where is this function?")
	text := a.markdown(a.store.Data.Comments).Text
	for _, want := range []string{
		"around line 15, on removed code: Keep this line\n```diff\n-" + retryLine + "\n```",
		"around line 15: Where is this function?",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the copied text does not have %q:\n%s", want, text)
		}
	}
	a.keys("esc")
	a.want("Keep this line", "Where is this function?")
}

func TestSinceReviewAndUncommitted(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.keys("y")
	a.fix()
	a.keys("S", "u")
	a.want("3 files", "○ uncommitted hidden", "Uncommitted, hidden")
	a.wantNot("Since review", secondsLine)
	a.keys("S")
	a.want("● uncommitted shown", "Since review, 1 file", secondsLine)
	a.keys("esc", "2", "g", "j")
	if !a.scope.since {
		t.Errorf("got %+v", a.scope)
	}
	a.keys("j")
	a.want("uncommitted   2 files")
	a.keys("/")
	a.typed("since")
	a.keys("enter")
	if !a.scope.since {
		t.Errorf("the filter does not find the row: %+v", a.scope)
	}
}

func TestLargeSinceLoadsOnDemand(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.keys("y")
	a.smallPart = 0
	a.fix()
	if a.docs.since != nil || a.snap.Since[0].Hunks != nil {
		t.Fatal("the changes are in memory")
	}
	a.keys("S")
	a.want("Since review, 1 file", secondsLine)
	a.fix()
	a.send(a.load()())
	if a.docs.since == nil || a.partLoading {
		t.Error("the changes on the screen need a second load")
	}
	a.keys("esc")
	a.partLoading, a.docs.since = false, nil
	a.scope.since = true
	a.send(partMsg{snap: a.snap, part: partSince, err: os.ErrNotExist})
	a.want(os.ErrNotExist.Error(), "4 files")
}

func TestSinceReviewWithoutTheSavedFiles(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.keys("y", "S")
	a.git("update-ref", "-d", "refs/quickreview/"+a.store.Name())
	tree := a.store.Data.Reviewed.Tree
	if err := os.Remove(filepath.Join(a.dir, ".git", "objects", tree[:2], tree[2:])); err != nil {
		t.Fatal(err)
	}
	a.send(a.load()())
	a.want("4 files")
	a.wantNot("Since review")
	a.keys("S")
	a.want("The files of your last review are gone")
	a.keys("y")
	a.want("Since review, no changes")
}

func TestSinceReviewInOutline(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.keys("y")
	a.fix()
	b := a.again()
	for _, detail := range []git.Detail{git.DetailCommits, git.DetailFiles} {
		b.send(a.outline(detail))
		b.want("Since your review")
		b.keys("2", "g", "j")
		b.want("since your review", "Reading the changes…", "Reading the files…")
		b.wantNot("No change", "no change")
	}
	_, y := b.locate("Use limiter")
	b.run(b.load())
	b.want("Since review, 1 file", secondsLine)
	if _, now := b.locate("Use limiter"); now != y {
		t.Errorf("the commits moved from row %d to %d", y, now)
	}
}
