package ui

import (
	"errors"
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/aholstenson/quickreview/internal/git"
	"github.com/aholstenson/quickreview/internal/review"
)

// reviewState is the branch at the time when the user copied its review. The
// user can go to a different branch before the copy ends.
type reviewState struct {
	repo  *git.Repo
	store *review.Store
	snap  *git.Snapshot
}

// shows is true when the branch is still on the screen.
func (m *Model) shows(s reviewState) bool { return m.snap != nil && m.store.Name() == s.store.Name() }

// reviewedMsg tells that git saved the files of a review.
type reviewedMsg struct {
	seen  reviewState
	point git.Point
	// empty is true for a review without comments to copy.
	empty bool
	err   error
}

// saveReviewed saves the files, to show later what changed after the review.
func (m *Model) saveReviewed(seen reviewState, empty bool) tea.Cmd {
	ctx, name := m.ctx, seen.store.Name()
	return func() tea.Msg {
		p, err := seen.repo.SavePoint(ctx, name, seen.snap)
		return reviewedMsg{seen: seen, point: p, empty: empty, err: err}
	}
}

func (m *Model) reviewed(msg reviewedMsg) tea.Cmd {
	save := func(d *review.Data) {
		d.Reviewed = &review.Reviewed{Tree: msg.point.Tree, MergeBase: msg.point.MergeBase, Head: msg.point.Head, Time: m.now()}
	}
	if !m.shows(msg.seen) {
		// The user went to a different branch while git was busy.
		if msg.err == nil {
			msg.err = msg.seen.store.Update(save)
		}
		if msg.err != nil {
			return m.fail(fmt.Errorf("the review of %s is not saved: %w", msg.seen.snap.Branch, msg.err))
		}
		return nil
	}
	if errors.Is(msg.err, git.ErrFilesChanged) {
		text := "Read the new changes, then press y again to save the review."
		if m.hasSince() {
			text = "S still compares with your earlier review. " + text
		}
		return tea.Batch(m.refresh(), m.say("The files changed during your review", text))
	}
	if msg.err == nil {
		msg.err = m.store.Update(save)
	}
	if msg.err != nil {
		return m.fail(msg.err)
	}
	cmd := m.refresh()
	if msg.empty {
		text := "There are no open comments to copy."
		if open := m.store.Data.Open(); open > 0 {
			text = "There are no new comments to copy. Y copies " + plural(open, "comment") + " again."
		}
		return tea.Batch(cmd, m.say("✓ Saved the review", text+" S shows what changes from now on."))
	}
	return cmd
}

// hidesWork is true when there are uncommitted changes that do not show.
func (m *Model) hidesWork() bool { return m.hideUncommitted && len(m.snap.Work) > 0 }

// hasSince is true when the changes after the last review are in the list of
// commits. They include uncommitted changes, and are hidden together with them.
func (m *Model) hasSince() bool { return hasPoint(m.snap) && !m.hidesWork() }

// toggleSince shows the changes after the last review, or all changes.
func (m *Model) toggleSince() tea.Cmd {
	switch {
	case m.scope.since:
		m.scope = scope{}
	case m.snap.SinceErr != nil:
		return m.say("The files of your last review are gone", "y saves them again.")
	case !hasPoint(m.snap):
		return m.say("No review to compare with", "y copies your comments and saves the files. S then shows what changed.")
	default:
		m.scope, m.hideUncommitted = scope{since: true}, false
	}
	return m.showScope()
}

// sinceText describes the changes after the last review for the list of
// commits.
func (m *Model) sinceText() string {
	switch {
	case m.partial():
		return "Since your review"
	case len(m.snap.Since) == 0:
		return "Since review, no changes"
	}
	return "Since review, " + plural(len(m.snap.Since), "file")
}
