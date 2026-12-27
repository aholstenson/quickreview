package ui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/aholstenson/quickreview/internal/git"
)

// reviewMsg has the repository for the branch that the user selected.
type reviewMsg struct {
	repo *git.Repo
	err  error
}

// switchTo starts the review of a different branch. A branch in a worktree is
// read from its folder, with the uncommitted changes. For all other branches
// only the commits are read, so that no files on disk change.
func (m *Model) switchTo(b git.Branch) tea.Cmd {
	m.mode = modeNormal
	ctx, repo := m.ctx, m.repo
	open := func() tea.Msg {
		if b.Worktree == "" {
			return reviewMsg{repo: repo.WithBranch(b.Ref)}
		}
		other, err := git.Open(ctx, b.Worktree)
		return reviewMsg{other, err}
	}
	return tea.Batch(m.say("Switch to "+clean(b.Name), "Reading the changes."), open)
}

// reviewOpened loads the selected branch. The branch on the screen stays until
// the load ends.
func (m *Model) reviewOpened(msg reviewMsg) tea.Cmd {
	if msg.err != nil {
		return m.fail(msg.err)
	}
	m.next = msg.repo
	return m.refresh()
}

// leaveBranch removes all state of the branch on the screen.
func (m *Model) leaveBranch() {
	m.mode, m.scope, m.selection = modeNormal, scope{}, nil
	m.doc, m.rows, m.docs = nil, nil, documents{}
	m.commitDocs = map[string]*document{}
	m.cursor, m.top, m.lists = 0, 0, [3]list{}
	m.find, m.picker, m.preview = findState{}, pickerState{}, previewState{}
	m.pendingNote = ""
	m.mouse.drag, m.mouse.scroll = false, nil
	m.toast = toast{}
	m.watch.seen, m.watch.since = git.State{}, time.Time{}
}
