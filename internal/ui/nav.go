package ui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/aholstenson/quickreview/internal/diff"
	"github.com/aholstenson/quickreview/internal/review"
)

// position describes the item under the cursor, to find it again when the rows
// change.
type position struct {
	valid bool
	row   row
	path  string
	line  diff.Line
	// gap has the hidden lines when the cursor is on a gap.
	gap     diff.Range
	screenY int
}

func (m *Model) position() position {
	if m.cursor >= len(m.rows.rows) {
		return position{}
	}
	p := position{valid: true, row: m.rows.rows[m.cursor], screenY: m.cursor - m.top}
	if f := m.fileOf(p.row); f != nil {
		p.path = f.Path
		if p.row.hunk >= 0 && p.row.line >= 0 && int(p.row.hunk) < len(f.Hunks) && int(p.row.line) < len(f.Hunks[p.row.hunk].Lines) {
			p.line = f.Hunks[p.row.hunk].Lines[p.row.line]
		}
		if p.row.isGap() {
			p.gap = f.gapAt(&p.row)
		}
	}
	return p
}

func (m *Model) fileOf(r row) *docFile {
	if r.file < 0 || int(r.file) >= len(m.doc.files) {
		return nil
	}
	return m.doc.files[r.file]
}

// restore puts the cursor on the item of p, or on the nearest item.
func (m *Model) restore(p position) {
	m.top = 0
	m.cursor = m.nextStop(-1, 1)
	if !p.valid {
		m.syncFile()
		return
	}
	best, bestScore := -1, 0
	consider := func(i, score int) {
		if best < 0 || score > bestScore {
			best, bestScore = i, score
		}
	}
	for i := range m.rows.rows {
		r := &m.rows.rows[i]
		if r.sub != 0 {
			continue
		}
		if p.row.note() != "" && r.note() == p.row.note() && r.kind == rowNote {
			consider(i, 1<<30)
			continue
		}
		f := m.fileOf(*r)
		if f == nil || f.Path != p.path {
			continue
		}
		switch r.kind {
		case rowFile:
			consider(i, 1)
		case rowHunk, rowRest:
			if p.row.isGap() && r.isGap() && p.gap.Overlaps(f.gapAt(r)) {
				consider(i, 1<<30)
			}
		case rowLine:
			l := &f.Hunks[r.hunk].Lines[r.line]
			if p.row.isGap() && l.Old > 0 {
				// The gap is open now. Its first line is the best place.
				score := 1<<20 - min(abs(int(l.Old)-p.gap.From), 1<<18)
				if p.gap.Overlaps(diff.Range{From: int(l.Old), To: int(l.Old)}) {
					score += 1 << 21
				}
				consider(i, score)
			}
			if p.line.Kind == 0 {
				continue
			}
			dist := abs(int(l.New - p.line.New))
			if p.line.Kind == diff.Removed || l.Kind == diff.Removed {
				dist = abs(int(l.Old - p.line.Old))
			}
			score := 1<<20 - min(dist, 1<<18)
			if l.Kind == p.line.Kind && l.Text == p.line.Text {
				score += 1 << 21
			}
			consider(i, score)
		}
	}
	if best >= 0 {
		m.cursor = best
	}
	m.top = m.cursor - p.screenY
	m.ensureVisible()
	m.syncFile()
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// nextStop returns the next row from i where the cursor can stay, or i when
// there is none.
func (m *Model) nextStop(i, dir int) int {
	for j := i + dir; j >= 0 && j < len(m.rows.rows); j += dir {
		if m.rows.rows[j].stop() {
			return j
		}
	}
	return max(i, 0)
}

// itemStart returns the first row of the item at row i.
func (m *Model) itemStart(i int) int {
	for i > 0 && m.rows.rows[i].sub > 0 {
		i--
	}
	return i
}

// itemEnd returns the last row of the item at row i.
func (m *Model) itemEnd(i int) int {
	for i+1 < len(m.rows.rows) && m.rows.rows[i+1].sub > 0 && m.rows.rows[i+1].sameItem(&m.rows.rows[i]) {
		i++
	}
	return i
}

func (m *Model) moveTo(i int) {
	m.cursor = min(max(i, 0), max(len(m.rows.rows)-1, 0))
	m.ensureVisible()
	m.syncFile()
}

func (m *Model) clampTop() {
	m.top = max(0, min(m.top, len(m.rows.rows)-m.layout().diff.h))
}

func (m *Model) ensureVisible() {
	if len(m.rows.rows) == 0 {
		m.top = 0
		return
	}
	h := m.layout().diff.h
	margin := min(3, h/6)
	start, end := m.cursor, m.itemEnd(m.cursor)
	if m.draft != nil {
		// The editor must be on the screen while the user writes.
		for i := range m.rows.rows {
			if m.rows.rows[i].kind == rowEditor {
				start, end = i, m.itemEnd(i)
				break
			}
		}
	}
	m.top = max(m.top, end-h+1+margin)
	// The first row of the screen can be under the file header.
	m.top = min(m.top, start-1-margin)
	m.clampTop()
}

// currentFile returns the index of the file under the cursor.
func (m *Model) currentFile() int {
	if m.cursor < len(m.rows.rows) {
		return max(0, int(m.rows.rows[m.cursor].file))
	}
	return 0
}

func (m *Model) syncFile() {
	m.lists[panelFiles].cursor = m.currentFile()
}

func (m *Model) showFile(i int) {
	if i < 0 || i >= len(m.rows.fileRow) {
		return
	}
	m.selection = nil
	m.moveTo(m.rows.fileRow[i])
	m.top = m.cursor
	m.clampTop()
}

func (m *Model) scroll(n int) {
	m.top += n
	m.clampTop()
	h := m.layout().diff.h
	if m.cursor <= m.top && m.top > 0 {
		m.cursor = m.nextStop(m.top, 1)
	} else if m.cursor >= m.top+h {
		m.cursor = m.nextStop(m.top+h, -1)
	}
	if m.selection != nil && !m.inSelectionHunk(m.cursor) {
		m.selection = nil
	}
	m.syncFile()
}

func (m *Model) inSelectionHunk(i int) bool {
	r := &m.rows.rows[i]
	at := r.pos()
	return r.kind == rowLine && at.file == m.selection.file && at.hunk == m.selection.hunk
}

// moveLines moves the cursor to the next or the previous item. A selection
// stays in one hunk, because a comment needs lines that belong together.
func (m *Model) moveLines(dir int) {
	i := m.nextStop(m.cursor, dir)
	if m.selection != nil {
		for m.rows.rows[i].kind == rowNote {
			j := m.nextStop(i, dir)
			if j == i {
				return
			}
			i = j
		}
		if !m.inSelectionHunk(i) {
			return
		}
	}
	m.moveTo(i)
}

func (m *Model) movePage(rows int) {
	target := min(max(m.cursor+rows, 0), len(m.rows.rows)-1)
	if target < 0 {
		return
	}
	target = m.itemStart(target)
	if !m.rows.rows[target].stop() {
		dir := 1
		if rows < 0 {
			dir = -1
		}
		next := m.nextStop(target, dir)
		if next == target {
			next = m.nextStop(target, -dir)
		}
		target = next
	}
	if m.selection != nil {
		if !m.inSelectionHunk(target) {
			return
		}
	} else {
		m.top += target - m.cursor
	}
	m.moveTo(target)
}

// moveChange moves to the first line of the next or the previous block of
// changed lines.
func (m *Model) moveChange(dir int) {
	m.selection = nil
	changed := func(i int) bool {
		r := &m.rows.rows[i]
		return r.kind == rowLine && m.doc.files[r.file].Hunks[r.hunk].Lines[r.line].Kind != diff.Context
	}
	// starts is true for the first line of a block. Comments do not end a
	// block.
	starts := func(i int) bool {
		if !changed(i) || m.rows.rows[i].sub > 0 {
			return false
		}
		for j := i - 1; j >= 0; j-- {
			if k := m.rows.rows[j].kind; k == rowNote || k == rowEditor {
				continue
			}
			return !changed(j)
		}
		return true
	}
	for i := m.cursor + dir; i >= 0 && i < len(m.rows.rows); i += dir {
		if starts(i) {
			m.moveTo(i)
			return
		}
	}
}

// moveNote moves to the next or the previous comment. After the last comment
// it continues at the first.
func (m *Model) moveNote(dir int) {
	n := len(m.rows.rows)
	for step := 1; step <= n; step++ {
		i := ((m.cursor+dir*step)%n + n) % n
		if r := &m.rows.rows[i]; r.kind == rowNote && r.sub == 0 {
			m.selection = nil
			m.moveTo(i)
			m.syncNote(r.note())
			return
		}
	}
}

func (m *Model) syncNote(id string) {
	for i, c := range m.commentItems() {
		if c.ID == id {
			m.lists[panelComments].cursor = i
		}
	}
}

// showNote moves to a comment in the current document. It returns false when
// the comment is not there.
func (m *Model) showNote(id string) bool {
	for i := range m.rows.rows {
		if r := &m.rows.rows[i]; r.kind == rowNote && r.note() == id {
			m.selection = nil
			m.moveTo(i)
			m.syncNote(id)
			return true
		}
	}
	return false
}

// openNote moves to a comment, and changes the scope when this is necessary.
func (m *Model) openNote(id string) tea.Cmd {
	c := m.store.Data.Get(id)
	if c == nil || m.partial() || m.showNote(id) {
		return nil
	}
	want := scope{}
	if c.Commit != "" && !c.Outdated {
		want.commit = c.Commit
	}
	if m.scope != want || c.Commit == "" && m.hideUncommitted {
		m.scope = want
		m.hideUncommitted = m.hideUncommitted && want.commit != ""
		m.pendingNote = id
		return m.showScope()
	}
	if m.display.hideSpace {
		m.toggleSpace()
		if m.showNote(id) {
			return m.say("Whitespace changes", "They show again, because the comment is on one of them.")
		}
	}
	return m.say("Not in the changes", clean(c.Path)+" has no changes on this branch now.")
}

// commentItems returns the comments in the order of the side panel. Resolved
// comments are after the open comments of the same file.
func (m *Model) commentItems() []*review.Comment {
	if m.store == nil {
		return nil
	}
	var out []*review.Comment
	for i := range m.store.Data.Comments {
		if c := &m.store.Data.Comments[i]; !c.Resolved || !m.hideResolved {
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(a, b *review.Comment) int {
		if n := strings.Compare(a.Path, b.Path); n != 0 {
			return n
		}
		if a.Resolved != b.Resolved {
			if a.Resolved {
				return 1
			}
			return -1
		}
		return review.Less(a, b)
	})
	return out
}

// selectedLines returns the hunk and the lines under the cursor or in the
// selection.
func (m *Model) selectedLines() (file, hunk, first, last int, ok bool) {
	if m.cursor >= len(m.rows.rows) {
		return 0, 0, 0, 0, false
	}
	r := m.rows.rows[m.cursor]
	if r.kind != rowLine {
		return 0, 0, 0, 0, false
	}
	at := r.pos()
	first, last = at.line, at.line
	if s := m.selection; s != nil && s.file == at.file && s.hunk == at.hunk {
		first, last = min(s.line, at.line), max(s.line, at.line)
	}
	return at.file, at.hunk, first, last, true
}

// noteAtCursor returns the comment that a key such as "resolve" applies to:
// the comment under the cursor, or a comment on the line under the cursor.
func (m *Model) noteAtCursor() *review.Comment {
	if m.focus == panelComments || m.mode == modePreview {
		items := m.commentItems()
		i := m.lists[panelComments].cursor
		if m.mode != modePreview && !slices.Contains(m.visible(panelComments), i) {
			return nil
		}
		if i < len(items) {
			return items[i]
		}
		return nil
	}
	if m.cursor >= len(m.rows.rows) {
		return nil
	}
	r := m.rows.rows[m.cursor]
	if r.kind == rowNote {
		return m.store.Data.Get(r.note())
	}
	if r.kind != rowLine {
		return nil
	}
	f := m.doc.files[r.file]
	l := f.Hunks[r.hunk].Lines[r.line]
	for i := range m.store.Data.Comments {
		c := &m.store.Data.Comments[i]
		if c.Resolved || c.Path != f.Path || !c.OnLines() || c.Commit != "" && c.Commit != m.doc.at {
			continue
		}
		start, end, exact := c.Place(f.File)
		n := int(l.New)
		if c.Side == review.Old {
			n = int(l.Old)
		}
		if exact && n >= start && n <= end {
			return c
		}
	}
	return nil
}
