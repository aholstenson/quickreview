package ui

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/aholstenson/quickreview/internal/diff"
	"github.com/aholstenson/quickreview/internal/git"
	"github.com/aholstenson/quickreview/internal/review"
)

// View draws the screen.
func (m *Model) View() tea.View {
	v := tea.NewView("")
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.ReportFocus = true
	v.WindowTitle = "quickreview"
	if m.width > 0 && m.height > 0 {
		v.SetContent(m.draw().String())
	}
	if m.themeKnown {
		// Set this only after the terminal reported its own background.
		v.BackgroundColor = m.theme.bg.color()
	}
	return v
}

func (m *Model) draw() *canvas {
	t := m.theme
	c := newCanvas(m.width, m.height, t.text, t.bg)
	m.hits = m.hits[:0]
	switch {
	case m.width < 40 || m.height < 10:
		c.put(1, 0, m.width, "The window is too small.", t.text, false)
		return c
	case m.loadErr != nil:
		c.put(2, 1, m.width-2, "Cannot show the changes", t.red, true)
		for i, l := range wrapText(m.loadErr.Error(), m.width-4) {
			c.put(2, 3+i, m.width-2, l, t.text, false)
		}
		m.drawHints(c, []hint{{"ctrl+r", "try again"}, {"q", "quit"}})
		return c
	case m.snap == nil:
		c.put(2, 1, m.width-2, "Reading the changes…", t.soft, false)
		return c
	case m.doc == nil:
		return c
	}
	l := m.layout()
	m.drawTitle(c)
	if l.top {
		m.drawTopPanel(c, l.side)
	} else {
		m.drawColumn(c, l.side)
	}
	if m.mode == modePreview {
		m.drawPreview(c, l.diff)
	} else {
		m.drawDiff(c, l.diff)
	}
	m.drawToast(c, l.diff)
	m.drawFooter(c)
	switch m.mode {
	case modeHelp:
		m.drawHelp(c)
	case modePicker:
		m.drawPicker(c)
	}
	return c
}

// button makes an area that does the same as a key.
func (m *Model) button(area rect, key string) {
	m.onClick(area, func() tea.Cmd { return m.press(key) })
}

func (m *Model) onClick(area rect, action func() tea.Cmd) {
	m.hits = append(m.hits, hit{area, action})
}

func (m *Model) drawTitle(c *canvas) {
	t := m.theme
	c.fill(rect{0, 0, c.w, 1}, t.bg)
	right := c.w - 2
	switch {
	case m.snap.Detail == git.DetailCommits:
	case !m.repo.OnDisk():
		right = c.right(right, 0, "not checked out", t.faint, false)
	case len(m.snap.Work) == 0:
		right = c.right(right, 0, "nothing uncommitted", t.faint, false)
	case m.hideUncommitted:
		right = m.drawToggle(c, right, "u", "○ uncommitted hidden", t.soft)
	default:
		right = m.drawToggle(c, right, "u", "● uncommitted shown", t.amber)
	}
	right -= 2
	if m.display.hideSpace {
		right = m.drawToggle(c, right, "w", "○ whitespace hidden", t.soft) - 2
	}
	x := c.put(2, 0, right, truncate(clean(m.snap.Branch), c.w/3), t.text, true)
	m.button(rect{2, 0, x - 2, 1}, "B")
	x = c.put(x, 0, right, "  compared with  ", t.soft, false)
	base := x
	x = c.put(x, 0, right, truncate(clean(m.snap.Base), c.w/4), t.text, true)
	m.button(rect{base, 0, x - base, 1}, "b")
	x += 4
	switch {
	case m.scope.work && m.doc.commit == nil:
		x = c.put(x, 0, right, "uncommitted   ", t.amber, false)
	case m.scope.since && m.doc.commit == nil:
		text := "since your review"
		if r := m.store.Data.Reviewed; r != nil {
			text += ", " + ago(r.Time, m.now())
		}
		x = c.put(x, 0, right, text+"   ", t.blue, false)
	case m.doc.commit != nil:
		text := "commit " + m.doc.commit.Short
		if i := slices.IndexFunc(m.snap.Commits, func(k git.Commit) bool { return k.Hash == m.doc.commit.Hash }); i >= 0 {
			text += fmt.Sprintf(", %d of %d", i+1, len(m.snap.Commits))
		}
		x = c.put(x, 0, right, text+"   ", t.blue, false)
	}
	if m.doc.partial {
		if m.snap.Detail != git.DetailCommits && !m.doc.since {
			x = c.put(x, 0, right, plural(len(m.doc.files), "file")+"  ", t.soft, false)
		}
		c.put(x, 0, right, "reading the changes…", t.faint, false)
		return
	}
	added, removed, viewed := 0, 0, 0
	for _, f := range m.doc.files {
		added += f.added
		removed += f.removed
		if m.isViewed(f) {
			viewed++
		}
	}
	x = c.put(x, 0, right, plural(len(m.doc.files), "file")+"  ", t.soft, false)
	x = m.putStats(c, x, 0, right, added, removed)
	if viewed > 0 {
		c.put(x+3, 0, right, fmt.Sprintf("%d viewed", viewed), t.soft, false)
	}
}

// drawToggle draws the state of a view setting in the title, with the key that
// changes it. The text ends before x. It returns the x where the key starts.
func (m *Model) drawToggle(c *canvas, x int, key, text string, color rgb) int {
	start := c.right(x, 0, text, color, false)
	start = c.right(start-1, 0, key, m.theme.blue, true)
	m.button(rect{start, 0, x - start, 1}, key)
	return start
}

func (m *Model) putStats(c *canvas, x, y, maxX, added, removed int) int {
	if added > 0 {
		x = c.put(x, y, maxX, fmt.Sprintf("+%d", added), m.theme.green, false)
		if removed > 0 {
			x++
		}
	}
	if removed > 0 {
		x = c.put(x, y, maxX, fmt.Sprintf("−%d", removed), m.theme.red, false)
	}
	return x
}

func (m *Model) drawDiff(c *canvas, area rect) {
	t := m.theme
	if m.doc.partial {
		// The header is where it stays when the lines arrive.
		if len(m.doc.files) > 0 {
			m.drawFileHeader(c, rect{area.x, area.y, area.w, 1}, m.currentFile(), m.focus == panelDiff)
		}
		if len(m.doc.files) > 0 || m.doc.since || m.snap.Detail == git.DetailCommits {
			c.put(area.x+gutter, area.y+2, area.x+area.w, "Reading the changes…", t.faint, false)
		}
		m.drawKeycap(c, area.x+area.w-2-keycapWidth, area.y, panelDiff)
		return
	}
	if len(m.doc.files) == 0 {
		title := "No changes between " + clean(m.snap.Branch) + " and " + clean(m.snap.Base)
		if m.scope != (scope{}) {
			title = "No changes here"
		}
		text := "b selects a different base branch. ctrl+r reads the changes again."
		if m.doc.since {
			title = "No changes since your last review"
			text = "New changes show here when the files change. S shows all changes."
		}
		x := area.x + 2
		c.put(x, area.y+1, area.x+area.w, title, t.text, true)
		c.put(x, area.y+2, area.x+area.w, text, t.soft, false)
		if m.hideUncommitted {
			c.put(x, area.y+3, area.x+area.w, "Uncommitted changes are hidden. u shows them.", t.amber, false)
		}
	}
	var selFile, selHunk, selFirst, selLast = -1, -1, 0, 0
	if f, h, a, b, ok := m.selectedLines(); ok {
		selFile, selHunk, selFirst, selLast = f, h, a, b
	}
	var editor []string
	for y := 0; y < area.h && m.top+y < len(m.rows.rows); y++ {
		i := m.top + y
		r := &m.rows.rows[i]
		line := rect{area.x, area.y + y, area.w, 1}
		current := m.focus == panelDiff && m.mode != modeEdit && m.itemStart(i) == m.cursor
		if y == 0 && int(r.file) < len(m.rows.fileRow) && r.file >= 0 && i > m.rows.fileRow[r.file] {
			// The header of the file stays at the top of the screen.
			m.drawFileHeader(c, line, int(r.file), false)
			continue
		}
		switch r.kind {
		case rowTitle:
			c.put(line.x+2, line.y, line.x+line.w, r.text(), t.text, true)
		case rowText:
			text := r.text()
			if r.sub == 1 {
				k := m.doc.commit
				text = k.Short + "   " + clean(k.Author) + "   " + ago(k.Time, m.now())
			}
			c.put(line.x+2, line.y, line.x+line.w, text, t.soft, false)
		case rowFile:
			m.drawFileHeader(c, line, int(r.file), current)
		case rowNotice:
			c.put(line.x+gutter, line.y, line.x+line.w-1, r.text(), t.faint, false)
		case rowHunk, rowRest:
			m.drawGap(c, line, r, current)
		case rowLine:
			at := r.pos()
			selected := at.file == selFile && at.hunk == selHunk && at.line >= selFirst && at.line <= selLast &&
				(m.focus == panelDiff || m.mode == modeEdit)
			m.drawLine(c, line, r, selected)
		case rowNote:
			m.drawNote(c, line, r, current)
		case rowEditor:
			if editor == nil {
				editor = strings.Split(m.editor.View(), "\n")
			}
			m.drawEditor(c, line, r, editor)
		}
	}
	// The rows that can be at the top of the diff keep this place empty.
	if w := m.searchWidth(area); w > 0 {
		field := rect{area.x + area.w - 2 - keycapRoom - w, area.y, w, 1}
		c.fill(rect{field.x - 2, field.y, w + 4 + keycapRoom, 1}, t.bar)
		m.drawFind(c, field, panelDiff)
	}
	m.drawKeycap(c, area.x+area.w-2-keycapWidth, area.y, panelDiff)
	m.drawScrollbar(c, area, len(m.rows.rows), area.h, m.top, func(top int) { m.scroll(top - m.top) })
}

// searchWidth returns the width of the search text in the first row of the diff,
// or 0 when there is no search.
func (m *Model) searchWidth(area rect) int {
	if m.find.text[panelDiff] == "" && !m.finding(panelDiff) {
		return 0
	}
	return min(40, area.w*3/5)
}

func (m *Model) drawFileHeader(c *canvas, line rect, file int, current bool) {
	t := m.theme
	f := m.doc.files[file]
	bg := t.bar
	if current {
		bg = t.focus
	}
	c.fill(line, bg)
	end := line.x + line.w - 2 - keycapRoom
	if area := m.layout().diff; line.y == area.y {
		if w := m.searchWidth(area); w > 0 {
			end -= w + 2
		}
	}
	start := end
	if m.isViewed(f) {
		color := t.green
		if current {
			color = t.text
		}
		start = c.right(end, line.y, "✓ viewed", color, false)
		m.onClick(rect{start, line.y, end - start, 1}, func() tea.Cmd { return m.toggleViewed(file) })
	}
	tail := ansi.StringWidth(fmt.Sprintf("+%d −%d", f.added, f.removed)) + 4
	x := c.put(line.x+2, line.y, start-1, truncateLeft(clean(f.Path), start-line.x-tail-4), t.text, true)
	x = m.putStats(c, x+2, line.y, start-1, f.added, f.removed)
	if f.Uncommitted {
		text := "● uncommitted"
		if f.uncommitted > 0 && f.uncommitted < f.added+f.removed {
			text = "● " + plural(f.uncommitted, "line") + " uncommitted"
		}
		if x+2+ansi.StringWidth(text) < start-1 {
			c.put(x+2, line.y, start-1, text, t.amber, false)
		}
	}
}

func (m *Model) drawLine(c *canvas, line rect, r *row, selected bool) {
	t := m.theme
	pos, first, last := r.pos(), int(r.from), int(r.to)
	f := m.doc.files[pos.file]
	l := &f.Hunks[pos.hunk].Lines[pos.line]
	c.fill(line, t.line(l.Kind, selected))
	if m.rows.marked[pos] {
		c.put(line.x, line.y, c.w, "▎", t.pink, false)
	}
	uncommitted := l.Uncommitted
	if uncommitted {
		c.put(line.x+1, line.y, c.w, "▎", t.amber, false)
	}
	if r.sub == 0 {
		if l.Old > 0 {
			c.right(line.x+6, line.y, fmt.Sprint(l.Old), t.soft, false)
		}
		if l.New > 0 {
			c.right(line.x+11, line.y, fmt.Sprint(l.New), t.soft, false)
		}
		switch l.Kind {
		case diff.Added:
			c.put(line.x+12, line.y, c.w, "+", t.green, false)
		case diff.Removed:
			c.put(line.x+12, line.y, c.w, "−", t.red, false)
		}
	}
	x, end := line.x+gutter, line.x+line.w-1
	if spans := f.lineSpans(pos.hunk, pos.line); spans != nil {
		at := 0
		for _, s := range spans {
			if at >= last {
				break
			}
			from, to := max(first-at, 0), min(last-at, len(s.Text))
			at += len(s.Text)
			if from < to {
				x = c.put(x, line.y, end, s.Text[from:to], t.class(s.Class), false)
			}
		}
	} else {
		text := f.shown(pos.hunk, pos.line, min(last, first+maxLineBytes*line.w))
		x = c.put(x, line.y, end, text[min(first, len(text)):min(last, len(text))], t.text, false)
	}
	m.markWords(c, rect{line.x + gutter, line.y, x - line.x - gutter, 1}, r, selected)
	if find := m.find.text[panelDiff]; find != "" {
		here := m.mode != modeEdit && m.cursorPos() == pos
		text := f.shown(pos.hunk, pos.line, min(last, first+maxLineBytes*line.w)+len(find)*utf8.UTFMax)
		m.markText(c, line.x+gutter, line.y, x, text, min(first, len(text)), min(last, len(text)), newFinder(find), here)
	}
	if l.NoNewline && r.sub == m.rows.rows[m.itemEnd(m.rowIndex(line.y))].sub {
		x = c.put(x+1, line.y, end, "no newline at end of file", t.faint, false)
	}
	const label = "uncommitted"
	if uncommitted && r.sub == 0 && !f.uncommittedBefore(pos.hunk, pos.line) && x+1 < end-len(label) {
		c.right(end, line.y, label, t.amber, false)
	}
}

func (m *Model) rowIndex(y int) int { return m.top + y - m.layout().diff.y }

func (m *Model) drawNote(c *canvas, line rect, r *row, current bool) {
	t := m.theme
	note := m.store.Data.Get(r.note())
	if note == nil {
		return
	}
	area := rect{line.x + gutter - 2, line.y, line.w - gutter + 2, 1}
	x, end := area.x+2, area.x+area.w-2
	if r.file < 0 {
		end -= keycapRoom
	}
	if r.sub > 0 {
		c.fill(area, t.bar)
		color := t.text
		if r.extra != nil && r.extra.soft {
			color = t.soft
		}
		c.put(x, line.y, end, r.text(), color, false)
		return
	}
	bg := t.bar
	if current {
		bg = t.focus
	}
	c.fill(area, bg)
	if current {
		hints := []hint{{"x", "delete"}, {"e", "edit"}, {"r", "resolve"}}
		if note.Resolved {
			hints = []hint{{"x", "delete"}, {"r", "reopen"}}
		}
		for _, h := range hints {
			text := h.key + " " + h.text
			end = c.right(end, line.y, text, t.soft, false)
			m.button(rect{end, line.y, len(text), 1}, h.key)
			end -= 3
		}
	}
	label, color := noteLabel(note, t)
	x = c.put(x, line.y, end, label, color, true)
	c.put(x+2, line.y, end, truncate(r.text(), end-x-2), t.soft, false)
}

func noteLabel(c *review.Comment, t *theme) (string, rgb) {
	switch {
	case c.Resolved:
		return "✓ Resolved", t.soft
	case c.Outdated && c.IsFlag():
		return "! Outdated flag", t.pink
	case c.Outdated:
		return "! Outdated comment", t.pink
	case c.IsFlag():
		return "⚑ Flag", t.pink
	}
	return "Comment", t.pink
}

func (m *Model) drawEditor(c *canvas, line rect, r *row, lines []string) {
	t := m.theme
	area := rect{line.x + gutter - 2, line.y, line.w - gutter + 2, 1}
	x, end := area.x+2, area.x+area.w-2
	switch {
	case r.sub == 0:
		c.fill(area, t.focus)
		title := "New comment"
		if m.store.Data.Get(m.draft.ID) != nil {
			title = "Edit comment"
		}
		x = c.put(x, line.y, end, title, t.pink, true)
		c.put(x+2, line.y, end, m.draft.Where(), t.soft, false)
	case int(r.sub) == m.editorRows()-1:
		c.fill(area, t.bar)
		if m.discardNext {
			c.put(x, line.y, end, "Press esc again to discard the text.", t.amber, true)
			return
		}
		for _, h := range []hint{{"enter", "save"}, {m.newLineKey(), "new line"}, {"esc", "cancel"}, {"ctrl+o", "open $EDITOR"}} {
			start := x
			x = c.put(x, line.y, end, h.key+" "+h.text, t.soft, false)
			key := h.key
			m.onClick(rect{start, line.y, x - start, 1}, func() tea.Cmd { return m.editorPress(key) })
			x += 3
		}
	default:
		c.fill(area, t.field)
		if i := int(r.sub) - 1; i < len(lines) {
			w := m.editor.Width()
			text := ansi.Truncate(lines[i], w, "")
			if pad := w - ansi.StringWidth(text); pad > 0 {
				text += m.editor.Styles().Focused.Text.Render(strings.Repeat(" ", pad))
			}
			c.block(x, line.y, w, text)
		}
	}
}

func (m *Model) editorPress(key string) tea.Cmd {
	switch key {
	case "enter":
		return m.saveDraft()
	case m.newLineKey():
		return m.newLine()
	case "ctrl+o":
		return m.openExternalEditor()
	}
	return m.editorKey(tea.KeyPressMsg{Code: tea.KeyEscape})
}

func (m *Model) drawToast(c *canvas, area rect) {
	if m.toast.id == 0 {
		return
	}
	t := m.theme
	w := area.w - 4
	lines := wrapText(m.toast.text, w-4)
	inline := ansi.StringWidth(m.toast.title)+3+ansi.StringWidth(m.toast.text) <= w-4
	h := 3
	if !inline {
		h = 3 + len(lines)
	}
	box := rect{area.x + 2, area.y + area.h - h - 1, w, h}
	c.fill(box, t.focus)
	color := t.text
	if m.toast.isError {
		color = t.red
	}
	x := c.put(box.x+2, box.y+1, box.x+box.w-2, m.toast.title, color, true)
	if inline {
		c.put(x+3, box.y+1, box.x+box.w-2, m.toast.text, t.text, false)
	} else {
		for i, l := range lines {
			c.put(box.x+2, box.y+2+i, box.x+box.w-2, l, t.text, false)
		}
	}
	id := m.toast.id
	m.onClick(box, func() tea.Cmd {
		if m.toast.id == id {
			m.toast = toast{}
		}
		return nil
	})
}

type hint struct{ key, text string }

func (m *Model) drawFooter(c *canvas) {
	t := m.theme
	if m.mode == modeDelete {
		c.fill(rect{0, c.h - 1, c.w, 1}, t.bar)
		x := c.put(2, c.h-1, c.w, "Delete this comment?", t.pink, true) + 3
		for _, h := range []hint{{"y", "delete"}, {"esc", "keep"}} {
			start := x
			x = c.put(x, c.h-1, c.w, h.key, t.blue, true)
			x = c.put(x+1, c.h-1, c.w, h.text, t.soft, false)
			m.button(rect{start, c.h - 1, x - start, 1}, h.key)
			x += 3
		}
		return
	}
	m.drawHints(c, m.hints())
}

// hints returns the keys for the item at the cursor, with the most important
// key first, because a narrow window drops the last ones. The help has all
// other keys. The title shows the keys for the view settings.
func (m *Model) hints() []hint {
	switch {
	case m.mode == modeEdit:
		return nil
	case m.mode == modePreview:
		return []hint{{"y", "copy"}, {"Y", "copy all"}, {"R", "review comment"}, {"j", "next comment"}, {"enter", "go to code"}, {"esc", "back to diff"}}
	case m.mode == modeFind && m.find.panel == panelDiff:
		return []hint{{"enter", "keep"}, {"down", "next match"}, {"up", "previous match"}, {"esc", "cancel"}}
	case m.mode == modeFind:
		return []hint{{"enter", "select"}, {"down", "next"}, {"up", "previous"}, {"esc", "clear"}}
	}
	var hints []hint
	if m.scope != (scope{}) && m.selection == nil && m.find.text[m.focus] == "" {
		hints = append(hints, hint{"esc", "all changes"})
	}
	hints = append(hints, m.itemHints()...)
	return append(hints, hint{"?", "help"})
}

func (m *Model) itemHints() []hint {
	switch {
	case m.filtered(m.focus):
		return []hint{{"enter", "go to diff"}, {"/", "change filter"}, {"esc", "clear filter"}}
	case m.focus == panelFiles:
		return []hint{{"enter", "go to diff"}, {"space", "viewed"}, {"C", "comment on file"}, {"/", "filter"}}
	case m.focus == panelCommits:
		return []hint{{"enter", "go to diff"}, {"/", "filter"}}
	case m.focus == panelComments:
		return []hint{{"enter", "go to code"}, {"r", "resolve"}, {"e", "edit"}, {"x", "delete"}, {"/", "filter"}}
	case m.selection != nil:
		return []hint{{"c", "comment"}, {"f", "flag"}, {"esc", "clear selection"}}
	}
	// The keys for a line also show while the lines load.
	r := &row{kind: rowLine}
	if m.cursor < len(m.rows.rows) {
		r = &m.rows.rows[m.cursor]
	} else if !m.partial() {
		return nil
	}
	switch {
	case r.kind == rowNote:
		// The heading of the comment shows the keys that change it.
		return []hint{{"n", "next comment"}, {"p", "preview"}}
	case m.find.text[panelDiff] != "":
		return []hint{{"n", "next match"}, {"N", "previous match"}, {"esc", "clear search"}, {"c", "comment"}}
	case r.isGap():
		return []hint{{"enter", "show more lines"}, {"space", "viewed"}, {"→", "next file"}}
	case r.kind == rowFile:
		return []hint{{"enter", "fold"}, {"space", "viewed"}, {"C", "comment on file"}, {"→", "next file"}}
	}
	return []hint{{"c", "comment"}, {"f", "flag"}, {"v", "select"}, {"space", "viewed"}, {"→", "next file"}, {"/", "search"}}
}

// nextStep returns the key that continues the review, and its text. The key is
// empty when there is nothing to do. strong is true for new work.
func (m *Model) nextStep() (key, text string, color rgb, strong bool) {
	t := m.theme
	open, unsent := m.store.Data.Open(), m.store.Data.Unsent()
	switch {
	case unsent > 0 && unsent < open:
		return "y", "y copies " + plural(unsent, "new comment"), t.pink, true
	case unsent > 0:
		return "y", "y copies " + plural(unsent, "comment"), t.pink, true
	case m.snap != nil && !m.partial() && !m.scope.since && m.hasSince() && len(m.snap.Since) > 0:
		return "S", "S shows " + plural(len(m.snap.Since), "changed file"), t.blue, true
	case open > 0:
		return "Y", "Y copies " + plural(open, "comment") + " again", t.soft, false
	}
	return "", "", 0, false
}

func (m *Model) drawHints(c *canvas, hints []hint) {
	t := m.theme
	y := c.h - 1
	c.fill(rect{0, y, c.w, 1}, t.bar)
	end := c.w - 2
	if m.store != nil && m.mode != modePreview && m.mode != modeEdit && m.mode != modeFind {
		if key, text, color, strong := m.nextStep(); key != "" {
			start := c.right(end, y, text, color, strong)
			m.button(rect{start, y, end - start, 1}, key)
			end = start - 2
		}
	}
	if m.mode == modeEdit {
		c.put(2, y, end, "Write the comment. enter saves it, and "+m.newLineKey()+" starts a new line.", t.soft, false)
		return
	}
	x := 2
	width := func(h hint) int { return ansi.StringWidth(h.key) + 1 + ansi.StringWidth(h.text) }
	for i, h := range hints {
		w, last := width(h), hints[len(hints)-1]
		if i < len(hints)-1 && last.key == "?" && x+w+3+width(last) > end {
			// The help has all the keys that do not fit.
			h, w = last, width(last)
			hints = nil
		}
		if x+w > end {
			return
		}
		start := x
		x = c.put(x, y, end, h.key, t.blue, true)
		x = c.put(x+1, y, end, h.text, t.soft, false)
		m.button(rect{start, y, w, 1}, h.key)
		x += 3
		if hints == nil {
			return
		}
	}
}
