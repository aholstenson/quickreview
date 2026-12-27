package ui

import (
	"fmt"
	"path"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/aholstenson/quickreview/internal/diff"
)

// sideRow is one row of a list. item is -1 for a row that cannot be selected.
type sideRow struct {
	item int
	draw func(c *canvas, area rect, selected bool)
	// heading is true for the name of a folder or a file above its items.
	heading bool
}

// reservedComments is the height that the comments get before there are any,
// so that the first comments do not move the other lists.
const reservedComments = 6

// listHeights divides the column between the lists. The files get the height
// for all files of the branch, also when the diff shows one commit. The lists
// then stay in place when the user goes through the commits.
func (m *Model) listHeights(area rect) []int {
	needs := []int{m.branchFileRows, len(m.commitRows()), max(len(m.commentRows(true)), reservedComments)}
	// Each list has a heading, and an empty row above it.
	return share(needs, max(area.h-2*len(needs), 0))
}

// treeHeight returns the number of rows for the files with their folders.
func treeHeight(files []diff.File) int {
	n, last := len(files), "."
	for i := range files {
		if dir := path.Dir(files[i].Path); dir != last {
			last = dir
			if dir != "." {
				n++
			}
		}
	}
	return max(n, 1)
}

// drawColumn draws the three lists in a column.
func (m *Model) drawColumn(c *canvas, area rect) {
	c.fill(area, m.theme.panel)
	lists := [][]sideRow{m.fileRows(true), m.commitRows(), m.commentRows(true)}
	heights := m.listHeights(area)
	y := area.y + 1
	for i, rows := range lists {
		p := panel(i)
		m.drawHeading(c, rect{area.x, y, area.w, 1}, p)
		m.drawList(c, rect{area.x, y + 1, area.w, heights[i]}, p, rows, 1)
		y += heights[i] + 2
	}
}

func (m *Model) panelTitle(p panel) (title, detail string) {
	switch p {
	case panelFiles:
		viewed := 0
		for _, f := range m.doc.files {
			if m.isViewed(f) {
				viewed++
			}
		}
		if m.doc.commit != nil {
			return "Files", fmt.Sprintf("%d in commit", len(m.doc.files))
		}
		return "Files", fmt.Sprintf("%d of %d viewed", viewed, len(m.doc.files))
	case panelCommits:
		return "Commits", fmt.Sprintf("%d ahead", len(m.snap.Commits))
	}
	open := m.store.Data.Open()
	detail = fmt.Sprintf("%d open", open)
	if n := len(m.store.Data.Comments) - open; n > 0 {
		detail += fmt.Sprintf(", %d resolved", n)
	}
	return "Comments", detail
}

func (m *Model) drawHeading(c *canvas, area rect, p panel) {
	t := m.theme
	title, detail := m.panelTitle(p)
	color := t.text
	if m.focus == p {
		color = t.blue
	}
	x := c.put(area.x+2, area.y, area.x+area.w, title, color, true)
	end := area.x + area.w - 2
	if x+2+len(detail) <= end-keycapRoom {
		c.right(end-keycapRoom, area.y, detail, t.soft, false)
	}
	m.onClick(area, func() tea.Cmd { m.setFocus(p); return nil })
	m.drawKeycap(c, end-keycapWidth, area.y, p)
}

// drawList draws the part of a list that fits, and keeps the selected item in
// view after it changes. With more than one column, the list continues at the
// top of the next column.
func (m *Model) drawList(c *canvas, area rect, p panel, rows []sideRow, columns int) {
	if area.h <= 0 {
		return
	}
	l := &m.lists[p]
	visible := area.h * columns
	if key := (listState{l.cursor, visible, len(rows)}); m.listStates[p] != key {
		m.listStates[p] = key
		l.top = followItem(rows, l.cursor, l.top, visible)
	}
	l.top = max(0, min(l.top, len(rows)-visible))
	pinned := pinnedHeading(rows, l.top, visible)
	width := area.w / columns
	for i := 0; i < visible && l.top+i < len(rows); i++ {
		r := rows[l.top+i]
		if i == 0 && pinned != nil {
			r = *pinned
		}
		m.drawSideRow(c, rect{area.x + i/area.h*width, area.y + i%area.h, width, 1}, p, r)
	}
	m.drawScrollbar(c, area, len(rows), visible, l.top, func(top int) { l.top = top })
}

// followItem returns the scroll position that shows an item with some rows
// around it.
func followItem(rows []sideRow, item, top, visible int) int {
	first, last := -1, -1
	for i, r := range rows {
		if r.item == item {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return top
	}
	margin := min(2, (visible-1)/3)
	top = max(top, last+margin-visible+1)
	// Show the heading together with the first item below it.
	if visible > 1 && first > 0 && rows[first-1].heading {
		first--
	}
	return min(top, first-margin)
}

// pinnedHeading returns the heading of the first row on the screen when the
// heading itself is above the screen.
func pinnedHeading(rows []sideRow, top, visible int) *sideRow {
	if visible < 4 || top <= 0 || top >= len(rows) || rows[top].heading {
		return nil
	}
	for i := top - 1; i >= 0; i-- {
		if rows[i].heading {
			return &rows[i]
		}
	}
	return nil
}

func (m *Model) drawSideRow(c *canvas, line rect, p panel, r sideRow) {
	selected := r.item >= 0 && r.item == m.lists[p].cursor
	if p == panelComments && m.focus != panelComments && m.mode != modePreview {
		// The list follows the diff only when the cursor is on a comment.
		selected = selected && m.cursor < len(m.rows.rows) && m.rows.rows[m.cursor].kind == rowNote
	}
	if selected {
		bg := m.theme.cursor
		if m.focus == p {
			bg = m.theme.focus
		}
		c.fill(line, bg)
	}
	r.draw(c, line, selected)
	if r.item >= 0 {
		m.onClick(line, func() tea.Cmd { return m.clickItem(p, r.item) })
	}
}

func (m *Model) clickItem(p panel, i int) tea.Cmd {
	m.setFocus(p)
	cmd := m.selectItem(p, i)
	if items := m.commentItems(); p == panelComments && i < len(items) {
		return m.openNote(items[i].ID)
	}
	return cmd
}

func (m *Model) heading(text string) sideRow {
	return sideRow{item: -1, heading: true, draw: func(c *canvas, a rect, _ bool) {
		c.put(a.x+2, a.y, a.x+a.w-1, truncateLeft(text, a.w-3), m.theme.faint, false)
	}}
}

func (m *Model) message(text string) []sideRow {
	return []sideRow{{item: -1, draw: func(c *canvas, a rect, _ bool) {
		c.put(a.x+2, a.y, a.x+a.w-1, truncate(text, a.w-3), m.theme.faint, false)
	}}}
}

func (m *Model) fileRows(tree bool) []sideRow {
	if len(m.doc.files) == 0 {
		return m.message("No changed files")
	}
	var rows []sideRow
	last := "."
	for i, f := range m.doc.files {
		name := clean(f.Path)
		if tree {
			dir := path.Dir(f.Path)
			if dir != last {
				if dir != "." {
					rows = append(rows, m.heading(clean(dir)+"/"))
				}
				last = dir
			}
			name = clean(path.Base(f.Path))
		}
		rows = append(rows, sideRow{item: i, draw: func(c *canvas, a rect, selected bool) { m.drawFileRow(c, a, i, f, name, selected) }})
	}
	return rows
}

func (m *Model) drawFileRow(c *canvas, a rect, i int, f *docFile, name string, selected bool) {
	t := m.theme
	viewed := m.isViewed(f)
	color := t.text
	if viewed {
		c.put(a.x+2, a.y, c.w, "✓", t.green, false)
		color = t.soft
	}
	c.put(a.x+4, a.y, c.w, string(rune(f.Status)), t.status(f.Status), false)
	end := a.x + a.w - 2
	if f.removed > 0 {
		c.right(end, a.y, fmt.Sprintf("−%d", f.removed), t.red, false)
	}
	left := end - 4
	if f.removed > 999 {
		left = end - len(fmt.Sprint(f.removed)) - 2
	}
	if f.added > 0 {
		left = c.right(left, a.y, fmt.Sprintf("+%d", f.added), t.green, false)
	}
	left = min(left, end-8)
	nameEnd := left - 1
	if f.Uncommitted {
		c.put(left-2, a.y, c.w, "●", t.amber, false)
		nameEnd = left - 3
	}
	if n := m.rows.noteFile[i]; n > 0 {
		nameEnd = c.right(left-3, a.y, fmt.Sprint(n), t.pink, true) - 1
	}
	c.put(a.x+6, a.y, nameEnd, truncate(name, nameEnd-a.x-6), color, selected)
}

func (m *Model) commitRows() []sideRow {
	t := m.theme
	row := func(item int, mark, text string, color, markColor rgb) sideRow {
		return sideRow{item: item, draw: func(c *canvas, a rect, selected bool) {
			x := c.put(a.x+2, a.y, a.x+a.w-1, mark, markColor, false)
			x = max(x+1, a.x+10)
			c.put(x, a.y, a.x+a.w-1, truncate(text, a.x+a.w-1-x), color, selected)
		}}
	}
	rows := []sideRow{row(0, "All", "Every change on the branch", t.text, t.text)}
	if len(m.snap.Work) > 0 {
		if m.hideUncommitted {
			hidden := row(-1, "○", "Uncommitted, hidden", t.faint, t.faint)
			rows = append(rows, hidden)
		} else {
			rows = append(rows, row(1, "●", "Uncommitted, "+plural(len(m.snap.Work), "file"), t.amber, t.amber))
		}
	}
	offset := len(m.commitItems()) - len(m.snap.Commits)
	for i, k := range m.snap.Commits {
		rows = append(rows, row(offset+i, k.Short, clean(k.Subject), t.text, t.faint))
	}
	return rows
}

func (m *Model) commentRows(tree bool) []sideRow {
	t := m.theme
	items := m.commentItems()
	if len(items) == 0 {
		return m.message("c adds a comment, f adds a flag")
	}
	var rows []sideRow
	last := ""
	for i, k := range items {
		mark, color, textColor := "▪", t.pink, t.text
		switch {
		case k.Resolved:
			mark, color, textColor = "✓", t.green, t.soft
		case k.Outdated:
			mark, textColor = "!", t.soft
		case k.IsFlag():
			mark = "⚑"
		}
		body := clean(strings.Join(strings.Fields(k.Body), " "))
		where := k.Range()
		if k.IsFlag() {
			body = "Flag"
		}
		if !k.OnLines() {
			where = "File"
		}
		if k.OnReview() {
			where = "Whole review"
		} else if tree && k.Path != last {
			last = k.Path
			rows = append(rows, m.heading(clean(path.Base(k.Path))))
		} else if !tree {
			where = clean(path.Base(k.Path)) + ":" + where
		}
		if tree && k.OnReview() {
			rows = append(rows,
				sideRow{item: i, draw: func(c *canvas, a rect, _ bool) {
					c.put(a.x+2, a.y, c.w, mark, color, false)
					c.put(a.x+4, a.y, a.x+a.w-1, where, t.soft, false)
				}},
				sideRow{item: i, draw: func(c *canvas, a rect, _ bool) {
					c.put(a.x+4, a.y, a.x+a.w-1, truncate(body, a.w-6), textColor, false)
				}})
			continue
		}
		rows = append(rows, sideRow{item: i, draw: func(c *canvas, a rect, _ bool) {
			c.put(a.x+2, a.y, c.w, mark, color, false)
			column := a.x + 11
			if !tree {
				column = a.x + 36
				where = truncateLeft(where, 30)
			}
			x := c.put(a.x+4, a.y, a.x+a.w-1, where, t.soft, false)
			x = max(x+2, column)
			c.put(x, a.y, a.x+a.w-1, truncate(body, a.x+a.w-2-x), textColor, false)
		}})
	}
	return rows
}

// drawTopPanel draws one list with tabs above it.
func (m *Model) drawTopPanel(c *canvas, area rect) {
	t := m.theme
	c.fill(area, t.panel)
	x, y := area.x+2, area.y+1
	counts := []int{len(m.doc.files), len(m.snap.Commits), m.store.Data.Open()}
	titles, long := make([]string, len(counts)), make([]string, len(counts))
	width, gap := 0, 4
	for i, n := range counts {
		titles[i], _ = m.panelTitle(panel(i))
		long[i] = fmt.Sprintf("%s %d", titles[i], n)
		width += len(long[i]) + keycapRoom + gap
	}
	if x+width-gap > area.w-2 {
		// All keys fit in a narrow window when the counts are not there.
		gap = 2
	} else {
		titles = long
	}
	for p := panelFiles; p <= panelComments; p++ {
		color := t.soft
		if p == m.sideTab {
			color = t.text
			if m.focus == p {
				color = t.blue
			}
		}
		start := x
		x = c.put(x, y, area.w, titles[p], color, p == m.sideTab) + 1
		m.onClick(rect{start, y, x - start, 1}, func() tea.Cmd { m.setFocus(p); return nil })
		x = m.drawKeycap(c, x, y, p) + gap
	}
	status := "All commits"
	color := t.soft
	switch {
	case m.scope.work:
		status, color = "Uncommitted only", t.amber
	case m.doc.commit != nil:
		status, color = m.doc.commit.Short+"  "+clean(m.doc.commit.Subject), t.blue
	}
	if room := area.w - 2 - x; room > 10 {
		status = truncate(status, room)
		c.put(area.w-2-ansi.StringWidth(status), y, area.w-2, status, color, false)
	}
	list := rect{area.x, y + 1, area.w, area.h - 3}
	switch m.sideTab {
	case panelCommits:
		m.drawList(c, list, m.sideTab, m.commitRows(), 1)
	case panelComments:
		m.drawList(c, list, m.sideTab, m.commentRows(false), 1)
	default:
		rows := m.fileRows(false)
		columns := max(1, min(list.w/60, (len(rows)+list.h-1)/max(list.h, 1), 3))
		m.drawList(c, list, panelFiles, rows, columns)
	}
}

// listState is the state of a list when it was drawn. The list scrolls to its
// cursor only when this changes, so that the mouse wheel can move it away.
type listState struct{ cursor, visible, rows int }
