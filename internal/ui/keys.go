package ui

import (
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/aholstenson/quickreview/internal/review"
)

func (m *Model) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	switch m.mode {
	case modeEdit:
		return m.editorKey(msg)
	case modePicker:
		return m.pickerKey(msg)
	case modeFind:
		return m.findKey(msg)
	}
	return m.press(msg.String())
}

// press handles a key by name. A click on a key hint also comes here.
func (m *Model) press(key string) tea.Cmd {
	switch key {
	case "ctrl+c":
		return tea.Quit
	case "ctrl+z":
		return tea.Suspend
	}
	if m.mode == modeHelp {
		return m.helpKey(key)
	}
	if m.snap == nil {
		switch key {
		case "q", "esc":
			return tea.Quit
		case "ctrl+r":
			return m.refresh()
		}
		return nil
	}
	switch m.mode {
	case modeDelete:
		return m.deleteKey(key)
	case modePreview:
		return m.previewKey(key)
	case modeFind:
		return m.findPress(key)
	}
	if m.partial() && !m.outlineKey(key) {
		return nil
	}
	if cmd, ok := m.commonKey(key); ok {
		return cmd
	}
	if m.focus == panelDiff {
		return m.diffKey(key)
	}
	return m.listKey(key)
}

// outlineKey is true for the keys that work before the diff is there. They move
// in the lists. The other keys need the lines of the files.
func (m *Model) outlineKey(key string) bool {
	switch key {
	case "/", "s":
		return m.focus != panelDiff
	case "q", "?", "tab", "shift+tab", "1", "2", "3", "4", "L", "+", "=", "-", "_", "esc", "enter",
		"left", "h", "[", "right", "→", "l", "]", "shift+left", ",", "shift+right", ".",
		"j", "down", "k", "up", "ctrl+d", "ctrl+u", "pgdown", "ctrl+f", "pgup", "ctrl+b", "g", "home", "G", "end":
		return m.focus != panelDiff || key != "enter"
	}
	return false
}

func (m *Model) commonKey(key string) (tea.Cmd, bool) {
	switch key {
	case "q":
		return tea.Quit, true
	case "?":
		m.mode, m.helpTop = modeHelp, 0
	case "/", "s":
		m.openFind()
	case "tab":
		m.setFocus((m.focus + 1) % 4)
	case "shift+tab":
		m.setFocus((m.focus + 3) % 4)
	case "1", "2", "3", "4":
		m.setFocus(panel(key[0] - '1'))
	case "L":
		m.settings.TopPanel = !m.settings.TopPanel
		m.settings.save()
		m.rebuild()
	case "+", "=":
		m.resizePanel(1)
	case "-", "_":
		m.resizePanel(-1)
	case "u":
		return m.toggleUncommitted(), true
	case "S":
		return m.toggleSince(), true
	case "w":
		m.toggleSpace()
	case "H":
		m.hideResolved = !m.hideResolved
		m.rebuild()
		text := "Resolved comments show."
		if m.hideResolved {
			text = "Resolved comments are hidden."
		}
		return m.say("Comments", text), true
	case "b":
		return m.loadBranches(false), true
	case "B":
		return m.loadBranches(true), true
	case "ctrl+r":
		return tea.Batch(m.refresh(), m.say("Reload", "Reading the changes again.")), true
	case "y":
		return m.copyReview(false), true
	case "Y":
		return m.copyReview(true), true
	case "p":
		m.openPreview()
	case "o":
		return m.openFile(), true
	case "R":
		return m.commentOnReview(), true
	case "space":
		return m.toggleViewed(m.currentFile()), true
	case "C":
		return m.commentOnFile(m.currentFile()), true
	case "left", "h", "[":
		if f := m.currentFile(); len(m.rows.fileRow) > 0 && m.cursor > m.rows.fileRow[f] {
			m.showFile(f)
		} else {
			m.showFile(m.fileBeside(f, -1))
		}
	case "right", "→", "l", "]":
		m.showFile(m.fileBeside(m.currentFile(), 1))
	case "shift+left", ",":
		return m.moveItem(panelCommits, -1), true
	case "shift+right", ".":
		return m.moveItem(panelCommits, 1), true
	case "D", "{":
		m.moveChange(-1)
	case "d", "}":
		m.moveChange(1)
	case "n", "N":
		dir := 1
		if key == "N" {
			dir = -1
		}
		if m.find.text[panelDiff] != "" {
			m.moveMatch(dir)
		} else {
			m.moveNote(dir)
		}
	case "e", "r", "x":
		c := m.noteAtCursor()
		if c == nil {
			return m.say("No comment here", "Move to a comment first. n goes to the next comment."), true
		}
		switch key {
		case "e":
			return m.edit(*c), true
		case "r":
			return m.toggleResolved(c.ID), true
		default:
			if c.IsFlag() {
				return m.deleteNote(c.ID), true
			}
			m.mode, m.deleteID = modeDelete, c.ID
		}
	case "esc":
		switch {
		case m.selection != nil:
			m.selection = nil
		case m.find.text[m.focus] != "":
			m.clearFind(m.focus)
		case m.scope != scope{}:
			m.scope = scope{}
			m.lists[panelCommits].cursor = 0
			return m.showScope(), true
		default:
			m.focus = panelDiff
		}
	default:
		return nil, false
	}
	return nil, true
}

func (m *Model) setFocus(p panel) {
	m.focus = p
	if p != panelDiff {
		m.sideTab = p
		m.selection = nil
	}
}

func (m *Model) diffKey(key string) tea.Cmd {
	if len(m.rows.rows) == 0 {
		return nil
	}
	half := max(1, m.layout().diff.h/2)
	switch key {
	case "j", "down":
		m.moveLines(1)
	case "k", "up":
		m.moveLines(-1)
	case "ctrl+d":
		m.movePage(half)
	case "ctrl+u":
		m.movePage(-half)
	case "pgdown", "ctrl+f":
		m.movePage(2 * half)
	case "pgup", "ctrl+b":
		m.movePage(-2 * half)
	case "g", "home":
		m.selection = nil
		m.moveTo(m.nextStop(-1, 1))
		m.top = 0
	case "G", "end":
		m.selection = nil
		m.moveTo(m.nextStop(len(m.rows.rows), -1))
		m.top = len(m.rows.rows)
		m.clampTop()
	case "v", "V":
		if m.selection != nil {
			m.selection = nil
		} else {
			m.startSelection()
		}
	case "shift+down", "J":
		m.startSelection()
		m.moveLines(1)
	case "shift+up", "K":
		m.startSelection()
		m.moveLines(-1)
	case "c":
		return m.commentOnLines()
	case "f":
		return m.flagLines()
	case "enter":
		r := m.rows.rows[m.cursor]
		switch r.kind {
		case rowFile:
			m.toggleFold(int(r.file))
		case rowNote:
			return m.edit(*m.store.Data.Get(r.note()))
		case rowLine:
			return m.commentOnLines()
		case rowHunk, rowRest:
			m.openGap(&r)
		}
	}
	return nil
}

func (m *Model) startSelection() {
	if r := m.rows.rows[m.cursor]; m.selection == nil && r.kind == rowLine {
		at := r.pos()
		m.selection = &at
	}
}

func (m *Model) listKey(key string) tea.Cmd {
	l := &m.lists[m.focus]
	page := max(1, m.listStates[m.focus].visible-1)
	switch key {
	case "j", "down":
		return m.moveItem(m.focus, 1)
	case "k", "up":
		return m.moveItem(m.focus, -1)
	case "ctrl+d":
		return m.moveItem(m.focus, (page+1)/2)
	case "ctrl+u":
		return m.moveItem(m.focus, -(page+1)/2)
	case "pgdown", "ctrl+f":
		return m.moveItem(m.focus, page)
	case "pgup", "ctrl+b":
		return m.moveItem(m.focus, -page)
	case "g", "home":
		return m.moveItem(m.focus, -m.listLen(m.focus))
	case "G", "end":
		return m.moveItem(m.focus, m.listLen(m.focus))
	case "c":
		if m.focus == panelFiles {
			return m.commentOnFile(m.currentFile())
		}
	case "enter":
		var cmd tea.Cmd
		if items := m.commentItems(); m.focus == panelComments && l.cursor < len(items) {
			cmd = m.openNote(items[l.cursor].ID)
		}
		m.focus = panelDiff
		return cmd
	}
	return nil
}

func (m *Model) listLen(p panel) int {
	switch p {
	case panelFiles:
		return len(m.doc.files)
	case panelCommits:
		return len(m.commitItems())
	case panelComments:
		return len(m.commentItems())
	}
	return 0
}

// selectItem moves the cursor of a side panel and shows the item in the diff.
func (m *Model) selectItem(p panel, i int) tea.Cmd {
	if i < 0 || i >= m.listLen(p) {
		return nil
	}
	m.lists[p].cursor = i
	switch p {
	case panelFiles:
		m.showFile(i)
	case panelCommits:
		if s := m.commitItems()[i]; s != m.scope {
			m.scope = s
			return m.showScope()
		}
	case panelComments:
		m.showNote(m.commentItems()[i].ID)
	}
	return nil
}

// commitItems returns the scope of each row in the commits panel.
func (m *Model) commitItems() []scope {
	out := []scope{{}}
	if m.hasSince() {
		out = append(out, scope{since: true})
	}
	if len(m.snap.Work) > 0 && !m.hideUncommitted {
		out = append(out, scope{work: true})
	}
	for _, c := range m.snap.Commits {
		out = append(out, scope{commit: c.Hash})
	}
	return out
}

func (m *Model) toggleUncommitted() tea.Cmd {
	if len(m.snap.Work) == 0 {
		return m.say("Uncommitted changes", "There are none.")
	}
	m.hideUncommitted = !m.hideUncommitted
	if m.scope.work || m.scope.since {
		m.scope = scope{}
	}
	m.syncCommit()
	return m.showScope()
}

func (m *Model) syncCommit() {
	m.lists[panelCommits].cursor = max(0, slices.Index(m.commitItems(), m.scope))
}

func (m *Model) toggleFold(file int) {
	if file < len(m.doc.files) {
		f := m.doc.files[file]
		m.folded[f.fingerprint] = !m.isFolded(f)
		if m.isFolded(f) && len(f.opened) > 0 {
			m.setOpened(f, nil)
		}
		m.selection = nil
		m.rebuild()
	}
}

// toggleViewed marks a file as viewed, folds it and goes to the next file.
func (m *Model) toggleViewed(file int) tea.Cmd {
	if file >= len(m.doc.files) {
		return nil
	}
	f := m.doc.files[file]
	viewed := !m.isViewed(f)
	delete(m.folded, f.fingerprint)
	m.selection = nil
	cmd := m.change(func(d *review.Data) {
		d.Viewed = slices.DeleteFunc(d.Viewed, func(s string) bool { return s == f.fingerprint })
		if viewed {
			d.Viewed = append(d.Viewed, f.fingerprint)
		}
	})
	if next := m.fileBeside(file, 1); viewed && next >= 0 {
		m.moveTo(m.rows.fileRow[next])
	} else {
		m.moveTo(m.rows.fileRow[file])
	}
	return cmd
}

func (m *Model) commentOnLines() tea.Cmd {
	fi, hunk, first, last, ok := m.selectedLines()
	if !ok {
		if m.cursor < len(m.rows.rows) {
			switch r := m.rows.rows[m.cursor]; r.kind {
			case rowFile:
				return m.commentOnFile(int(r.file))
			case rowNote:
				return m.edit(*m.store.Data.Get(r.note()))
			case rowHunk, rowRest:
				return m.say("No line here", "enter shows the hidden lines.")
			}
		}
		return nil
	}
	// Text for a flag replaces the flag.
	if c := m.noteAtCursor(); c != nil && c.IsFlag() && m.selection == nil {
		return m.edit(*c)
	}
	c := review.OnDiffLines(m.doc.files[fi].File, hunk, first, last)
	return m.edit(c)
}

func (m *Model) flagLines() tea.Cmd {
	fi, hunk, first, last, ok := m.selectedLines()
	if !ok {
		return m.say("No line here", "Move to a line to flag it.")
	}
	if c := m.noteAtCursor(); c != nil && c.IsFlag() && m.selection == nil {
		return m.deleteNote(c.ID)
	}
	c := m.anchor(review.OnDiffLines(m.doc.files[fi].File, hunk, first, last))
	m.selection = nil
	return m.change(func(d *review.Data) { d.Put(c) })
}

func (m *Model) commentOnFile(file int) tea.Cmd {
	if file >= len(m.doc.files) {
		return nil
	}
	return m.edit(review.Comment{ID: review.NewID(), Path: m.doc.files[file].Path, Created: m.now()})
}

// commentOnReview edits the comment on the whole review. There is only one.
func (m *Model) commentOnReview() tea.Cmd {
	for _, c := range m.store.Data.Comments {
		if c.OnReview() && !c.Resolved {
			return m.edit(c)
		}
	}
	return m.edit(review.Comment{ID: review.NewID(), Created: m.now()})
}

// anchor connects a new comment to the working tree. When the working tree
// does not have the lines, the comment stays on the commit.
func (m *Model) anchor(c review.Comment) review.Comment {
	if !c.OnLines() {
		return c
	}
	if c.Side == review.Old && m.doc.whole {
		// The lines are already from the merge base.
		return c
	}
	moved := review.Reanchor([]review.Comment{c}, source(m.ctx, m.repo, m.snap, nil))[0]
	commit := m.doc.at
	if !moved.Outdated || commit == "" {
		moved.Unanchored = moved.Outdated && m.doc.since && c.Side == review.Old
		return moved
	}
	c.Commit = commit
	return c
}

// toggleResolved resolves or reopens a comment. The agent must look at a
// reopened comment again, so the next copy includes it.
func (m *Model) toggleResolved(id string) tea.Cmd {
	return m.change(func(d *review.Data) {
		if c := d.Get(id); c != nil {
			c.Resolved = !c.Resolved
			if !c.Resolved {
				c.Sent = nil
			}
		}
	})
}

func (m *Model) deleteNote(id string) tea.Cmd {
	cmd := m.change(func(d *review.Data) { d.Delete(id) })
	l := &m.lists[panelComments]
	l.cursor = max(0, min(l.cursor, len(m.commentItems())-1))
	return cmd
}

func (m *Model) deleteKey(key string) tea.Cmd {
	m.mode = modeNormal
	if key == "y" || key == "x" {
		return m.deleteNote(m.deleteID)
	}
	return nil
}

// copyReview copies the new and edited comments, or all open comments. This is
// the end of a review, and the program then also saves the files.
func (m *Model) copyReview(all bool) tea.Cmd {
	comments := m.store.Data.ToCopy(all)
	seen := reviewState{m.repo, m.store, m.snap}
	if len(comments) == 0 {
		return m.saveReviewed(seen, true)
	}
	return copyText(m.markdown(comments).Text, comments, seen)
}

// copied marks the comments as sent and saves the files.
func (m *Model) copied(msg copiedMsg) tea.Cmd {
	save := m.saveReviewed(msg.seen, false)
	markSent := func(d *review.Data) { d.MarkSent(msg.comments) }
	store := m.store
	if m.shows(msg.seen) {
		if cmd := m.change(markSent); cmd != nil {
			return tea.Batch(cmd, save)
		}
	} else {
		// The user went to a different branch during the copy.
		store = msg.seen.store
		if err := store.Update(markSent); err != nil {
			return tea.Batch(m.fail(err), save)
		}
	}
	n := len(msg.comments)
	title, text := "✓ Copied "+plural(n, "comment"), "Paste them into your agent."
	open := plural(store.Data.Open(), "open comment")
	switch {
	case !msg.direct:
		title = "✓ Sent " + plural(n, "comment") + " to the terminal"
		text = "If the paste is empty, permit clipboard access in the terminal settings. Then press Y to copy all " + open + "."
	case store.Data.Open() > n:
		text += " Y copies all " + open + "."
	}
	return tea.Batch(m.say(title, text), save)
}
