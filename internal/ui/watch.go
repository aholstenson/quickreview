package ui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/aholstenson/quickreview/internal/git"
)

const (
	// checkEvery is the time between two checks for changes.
	checkEvery = 2 * time.Second
	// checkIdle is the time between two checks when a different window has the
	// focus.
	checkIdle = 10 * time.Second
	// longestWait is the time after which the changes show, also when files
	// still change.
	longestWait = 10 * time.Second
	// checkShare limits the checks in a slow repository. The program waits this
	// many times longer than a check needs.
	checkShare = 20
)

// watchState has the results of the checks for changes.
type watchState struct {
	// tick is the ID of the next check. Older messages have no effect.
	tick    int
	blurred bool
	// took is the time that the last check needed.
	took time.Duration
	// seen is the state from the last check, and since is the time when a check
	// first found changes that are not on the screen.
	seen  git.State
	since time.Time
	// failed is the state for which the last load failed.
	failed git.State
}

type tickMsg struct{ id int }

// checkedMsg tells if the repository changed after the last load.
type checkedMsg struct {
	scheduled bool
	// changed is true when a load is necessary to be sure.
	changed bool
	// reviewChanged is true when a different program saved the review.
	reviewChanged bool
	state         git.State
	took          time.Duration
}

// nextTick plans the next check, and cancels the check that was planned before.
func (m *Model) nextTick() tea.Cmd {
	w := &m.watch
	w.tick++
	d := checkEvery
	if w.blurred && w.since.IsZero() {
		d = checkIdle
	}
	return m.after(max(d, checkShare*w.took), tickMsg{w.tick})
}

func (m *Model) tick(msg tickMsg) tea.Cmd {
	if msg.id != m.watch.tick {
		return nil
	}
	if m.busy() {
		return m.nextTick()
	}
	return tea.Batch(m.nextTick(), m.check(true))
}

// busy is true while a change of the diff can disturb the user.
func (m *Model) busy() bool {
	return m.mode != modeNormal || m.selection != nil || m.mouse.drag || m.mouse.scroll != nil
}

// check looks for changes in the repository. This is much faster than a load of
// a large branch.
func (m *Model) check(scheduled bool) tea.Cmd {
	if m.loading {
		// The next check finds the changes that this load does not have.
		return nil
	}
	if m.snap == nil {
		if scheduled {
			return nil
		}
		return m.load()
	}
	m.loading = true
	ctx, repo, old, base, same := m.ctx, m.repo, m.snap.State, m.snap.Base, m.store.Unchanged()
	return func() tea.Msg {
		start := time.Now()
		state := repo.State(ctx, base)
		return checkedMsg{
			scheduled: scheduled, changed: !state.SameAs(old), reviewChanged: !same(),
			state: state, took: time.Since(start),
		}
	}
}

func (m *Model) checked(msg checkedMsg) tea.Cmd {
	w := &m.watch
	m.loading = false
	before := w.seen
	w.seen, w.took = msg.state, msg.took
	switch {
	case m.reload:
		// The user asked for a load during the check.
		m.reload, msg.scheduled = false, false
	case !msg.scheduled:
		if !msg.changed && !msg.reviewChanged {
			w.since = time.Time{}
			return nil
		}
	case !m.loadNow(msg, before):
		return nil
	}
	w.since = time.Time{}
	load := m.load()
	if !msg.scheduled {
		return load
	}
	return func() tea.Msg {
		out := load()
		if l, ok := out.(loadedMsg); ok {
			l.scheduled = true
			return l
		}
		return out
	}
}

// loadNow decides if a scheduled check starts a load. It waits until the files
// stay the same, because an agent often changes many files.
func (m *Model) loadNow(msg checkedMsg, before git.State) bool {
	w := &m.watch
	old := m.snap.State
	if msg.state.Looks(old) && old.Settled() && !msg.reviewChanged {
		w.since = time.Time{}
		return false
	}
	same := msg.state.Looks(before)
	if !msg.state.Known() || msg.state.Looks(w.failed) {
		// A second try gives the same error.
		return false
	}
	if w.since.IsZero() {
		w.since = m.now()
	}
	quiet := same && msg.state.Settled()
	return !m.busy() && (quiet || m.now().Sub(w.since) >= longestWait)
}
