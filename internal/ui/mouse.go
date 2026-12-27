package ui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

const (
	doubleClick = 400 * time.Millisecond
	wheelRows   = 3
)

// mouseState remembers the last click, for drags and double clicks.
type mouseState struct {
	// drag is true while the button is down on a line of the diff.
	drag bool
	from linePos
	// scroll moves the content while the button is down on a scrollbar.
	scroll func(y int)
	time   time.Time
	x, y   int
	count  int
}

func (m *Model) handleMouse(msg tea.MouseMsg) tea.Cmd {
	at := msg.Mouse()
	switch msg.(type) {
	case tea.MouseWheelMsg:
		dir := 0
		switch at.Button {
		case tea.MouseWheelUp:
			dir = -1
		case tea.MouseWheelDown:
			dir = 1
		}
		m.wheel(at.X, at.Y, dir)
	case tea.MouseClickMsg:
		if at.Button == tea.MouseLeft {
			return m.click(at.X, at.Y)
		}
	case tea.MouseMotionMsg:
		if m.mouse.scroll != nil {
			m.mouse.scroll(at.Y)
		} else if m.mouse.drag {
			m.dragTo(at.Y)
		}
	case tea.MouseReleaseMsg:
		m.mouse.drag, m.mouse.scroll = false, nil
	}
	return nil
}

func (m *Model) wheel(x, y, dir int) {
	switch m.mode {
	case modeHelp:
		m.helpTop = max(0, m.helpTop+dir)
		return
	case modePicker:
		m.picker.cursor = max(0, min(m.picker.cursor+dir, len(m.picker.choices())-1))
		return
	}
	if m.doc == nil || m.rows == nil {
		return
	}
	l := m.layout()
	switch {
	case l.diff.contains(x, y) && m.mode == modePreview:
		m.scrollPreview(dir * wheelRows)
	case l.diff.contains(x, y) && m.doc.partial:
	case l.diff.contains(x, y):
		m.scroll(dir * wheelRows)
	case l.side.contains(x, y):
		m.lists[m.panelAt(y)].top += dir * wheelRows
	}
}

// panelAt returns the list at a row of the side area.
func (m *Model) panelAt(y int) panel {
	l := m.layout()
	if l.top {
		return m.sideTab
	}
	end := l.side.y
	for i, h := range m.listHeights(l.side) {
		end += h + 2
		if y < end {
			return panel(i)
		}
	}
	return panelComments
}

func (m *Model) click(x, y int) tea.Cmd {
	now := m.now()
	if now.Sub(m.mouse.time) < doubleClick && m.mouse.x == x && m.mouse.y == y {
		m.mouse.count++
	} else {
		m.mouse.count = 1
	}
	m.mouse.time, m.mouse.x, m.mouse.y, m.mouse.drag = now, x, y, false
	m.mouse.scroll = nil
	if m.mode == modeEdit {
		// A click must not close the editor. Only its own hints react.
		for i := len(m.hits) - 1; i >= 0; i-- {
			if h := m.hits[i]; h.area.contains(x, y) && m.rowKindAt(y) == rowEditor && m.layout().diff.contains(x, y) {
				return h.action()
			}
		}
		return nil
	}
	if m.mode == modeFind && y != m.height-1 {
		// A click outside the key hints keeps the text.
		m.mode = modeNormal
	}
	if m.partial() && m.mode == modeNormal && m.layout().diff.contains(x, y) {
		// The lines are not there yet.
		m.setFocus(panelDiff)
		return nil
	}
	// The last area is on top.
	for i := len(m.hits) - 1; i >= 0; i-- {
		if m.hits[i].area.contains(x, y) {
			return m.hits[i].action()
		}
	}
	if m.mode != modeNormal || m.doc == nil || !m.layout().diff.contains(x, y) {
		return nil
	}
	return m.clickDiff(y)
}

func (m *Model) rowKindAt(y int) rowKind {
	if i := m.rowIndex(y); i >= 0 && i < len(m.rows.rows) {
		return m.rows.rows[i].kind
	}
	return rowGap
}

func (m *Model) clickDiff(y int) tea.Cmd {
	m.focus = panelDiff
	i := m.rowIndex(y)
	if i < 0 || i >= len(m.rows.rows) {
		return nil
	}
	r := m.rows.rows[i]
	if y == m.layout().diff.y && r.file >= 0 && int(r.file) < len(m.rows.fileRow) && i > m.rows.fileRow[r.file] {
		// This row shows the file header, not the line below it.
		m.showFile(int(r.file))
		return nil
	}
	i = m.itemStart(i)
	r = m.rows.rows[i]
	if !r.stop() {
		return nil
	}
	m.selection = nil
	m.cursor = i
	m.syncFile()
	if r.kind == rowNote {
		m.syncNote(r.note())
	}
	if m.mouse.count == 2 {
		return m.diffKey("enter")
	}
	if r.kind == rowLine {
		m.mouse.drag, m.mouse.from = true, r.pos()
	}
	return nil
}

// dragTo extends the selection to the line at y. Above or below the diff, the
// diff scrolls.
func (m *Model) dragTo(y int) {
	area := m.layout().diff
	if y <= area.y {
		m.top--
	} else if y >= area.y+area.h {
		m.top++
	}
	m.clampTop()
	y = max(area.y+1, min(y, area.y+area.h-1))
	i := m.rowIndex(y)
	if i < 0 || i >= len(m.rows.rows) {
		return
	}
	i = m.itemStart(i)
	r := m.rows.rows[i]
	at := r.pos()
	if r.kind != rowLine || at.file != m.mouse.from.file || at.hunk != m.mouse.from.hunk {
		return
	}
	if m.selection == nil && at.line == m.mouse.from.line {
		return
	}
	from := m.mouse.from
	m.selection = &from
	m.cursor = i
}
