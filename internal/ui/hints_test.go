package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// footer returns the last row of the screen.
func (a *app) footer() string {
	lines := strings.Split(strings.TrimSuffix(a.screen(), "\n"), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func (a *app) wantFooter(left, right string) {
	a.t.Helper()
	got := a.footer()
	if !strings.HasPrefix(got, left) || strings.TrimSpace(strings.TrimPrefix(got, left)) != right {
		a.t.Errorf("got the hints %q, want %q and %q", got, left, right)
	}
}

func TestHintsForTheItemAtTheCursor(t *testing.T) {
	t.Parallel()
	const line = "c comment   f flag   v select   space viewed   → next file   / search   ? help"
	a := newApp(t, 144, 60)
	a.wantFooter("enter fold   space viewed   C comment on file   → next file   ? help", "")
	a.goTo("Retry-After")
	a.wantFooter(line, "")
	a.keys("v")
	a.wantFooter("c comment   f flag   esc clear selection   ? help", "")
	a.keys("esc", "/")
	a.typed("limit")
	a.keys("enter")
	a.wantFooter("n next match   N previous match   esc clear search   c comment   ? help", "")
	a.keys("esc", "1")
	a.wantFooter("enter go to diff   space viewed   C comment on file   / filter   ? help", "")
	a.keys("2")
	a.wantFooter("enter go to diff   / filter   ? help", "")
	a.keys("j")
	a.wantFooter("esc all changes   enter go to diff   / filter   ? help", "")
	a.click("esc all changes")
	a.want("4 files")
	a.goTo("Retry-After")
	a.comment("Explain this line")
	a.keys("n")
	a.wantFooter("n next comment   p preview   ? help", "y copies 1 comment")
	a.keys("3")
	a.wantFooter("enter go to code   r resolve   e edit   x delete   / filter   ? help", "y copies 1 comment")

	// A narrow window keeps the most important keys.
	a.goTo("Retry-After")
	a.send(tea.WindowSizeMsg{Width: 60, Height: 30})
	a.wantFooter("c comment   f flag   ? help", "y copies 1 comment")
}

func TestHintForTheNextStep(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.goTo("X-API-Key")
	a.comment("One")
	a.keys("y")
	if got := a.footer(); !strings.HasSuffix(got, "Y copies 1 comment again") {
		t.Errorf("after a copy: %q", got)
	}
	a.fix()
	if got := a.footer(); !strings.HasSuffix(got, "S shows 1 changed file") {
		t.Errorf("after a fix: %q", got)
	}
	// A new comment is the next step before the changes.
	a.goTo("clientKey")
	a.comment("Two")
	if got := a.footer(); !strings.HasSuffix(got, "y copies 1 new comment") {
		t.Errorf("after a new comment: %q", got)
	}
	a.keys("y")
	a.fix()
	a.write("docs/limits.md", "# Limits\n\nMore.\n")
	a.send(tea.FocusMsg{})
	a.click("S shows 1 changed file")
	a.want("since your review")
	if got := a.footer(); !strings.HasPrefix(got, "esc all changes") || strings.Contains(got, "S shows") {
		t.Errorf("in the changes since the review: %q", got)
	}
}

func TestTitleShowsTheKeysOfTheView(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.click("u ● uncommitted shown")
	a.want("u ○ uncommitted hidden")
	a.keys("w")
	a.click("w ○ whitespace hidden")
	a.wantNot("whitespace hidden")
	a.click("○ uncommitted hidden")
	a.want("u ● uncommitted shown")
}

func TestNoLineHintsWithoutChanges(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.keys("y", "S")
	a.keys("4")
	a.wantFooter("esc all changes   ? help", "")
}
