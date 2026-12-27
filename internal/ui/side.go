package ui

import (
	"fmt"
	"path"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/aholstenson/quickreview/internal/diff"
	"github.com/aholstenson/quickreview/internal/git"
)

// sideRow is one row of a list. item is -1 for a row that cannot be selected.
type sideRow struct {
	item int
	draw func(c *canvas, area rect, selected bool)
	// heading is true for the name of a folder or a file above its items.
	heading bool
}

// reservedComments is the height that the other lists do not take from the
// comments, so that the first comments do not move the other lists.
const reservedComments = 6

// listHeights divides the column between the lists. The files get the height
// for all files of the branch, also when the diff shows one commit. The lists
// then stay in place when the user goes through the commits or writes a filter.
func (m *Model) listHeights(area rect) []int {
	needs := []int{m.branchFileRows, m.commitHeight(), max(len(m.commentRows(true, nil)), reservedComments)}
	// Each list has a heading, and there is a gap between the lists.
	return borrow(needs, columnParts(max(area.h-2*len(needs)+1, 0)))
}

func (m *Model) commitHeight() int {
	n := 1 + len(m.snap.Commits)
	if len(m.snap.Work) > 0 {
		n++
	}
	if hasPoint(m.snap) {
		n++
	}
	return n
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
	lists := [][]sideRow{m.listRows(panelFiles, true), m.listRows(panelCommits, true), m.listRows(panelComments, true)}
	heights := m.listHeights(area)
	y := area.y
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
		if m.doc.partial {
			if m.snap.Detail == git.DetailCommits {
				return "Files", ""
			}
			return "Files", fmt.Sprint(len(m.doc.files))
		}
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
	bg, soft := t.heading, t.soft
	if m.focus == p {
		bg, soft = t.active, t.text
	}
	c.fill(area, bg)
	x := c.put(area.x+2, area.y, area.x+area.w, title, t.text, true)
	end := area.x + area.w - 2
	if m.finding(p) || m.filtered(p) {
		m.drawFind(c, rect{x + 2, area.y, end - keycapRoom - x - 2, 1}, p)
	} else if x+2+len(detail) <= end-keycapRoom {
		c.right(end-keycapRoom, area.y, detail, soft, false)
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
	cursor := l.cursor
	if m.finding(p) {
		cursor = m.listCursor(p, m.visible(p))
	}
	if key := (listState{cursor, visible, len(rows)}); m.listStates[p] != key {
		m.listStates[p] = key
		l.top = followItem(rows, cursor, l.top, visible)
	}
	l.top = max(0, min(l.top, len(rows)-visible))
	pinned := pinnedHeading(rows, l.top, visible)
	width := area.w / columns
	for i := 0; i < visible && l.top+i < len(rows); i++ {
		r := rows[l.top+i]
		if i == 0 && pinned != nil {
			r = *pinned
		}
		m.drawSideRow(c, rect{area.x + i/area.h*width, area.y + i%area.h, width, 1}, p, r, cursor)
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

func (m *Model) drawSideRow(c *canvas, line rect, p panel, r sideRow, cursor int) {
	selected := r.item >= 0 && r.item == cursor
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

func (m *Model) heading(text string, p panel) sideRow {
	return sideRow{item: -1, heading: true, draw: func(c *canvas, a rect, _ bool) {
		text := truncateLeft(text, a.w-3)
		end := c.put(a.x+2, a.y, a.x+a.w-1, text, m.theme.faint, false)
		m.markItem(c, a.x+2, a.y, end, text, p)
	}}
}

func (m *Model) message(text string) []sideRow {
	return []sideRow{{item: -1, draw: func(c *canvas, a rect, _ bool) {
		c.put(a.x+2, a.y, a.x+a.w-1, truncate(text, a.w-3), m.theme.faint, false)
	}}}
}

// listRows returns the rows of a list for the items that its filter keeps. In a
// tree, headings show the folder or the file of the items below them.
func (m *Model) listRows(p panel, tree bool) []sideRow {
	visible := m.visible(p)
	if m.filtered(p) && len(visible) == 0 {
		return m.message("No match")
	}
	switch p {
	case panelFiles:
		return m.fileRows(tree, visible)
	case panelCommits:
		return m.commitRows(visible)
	}
	return m.commentRows(tree, visible)
}

func (m *Model) fileRows(tree bool, visible []int) []sideRow {
	if len(m.doc.files) == 0 {
		if m.doc.partial && (m.doc.since || m.snap.Detail == git.DetailCommits) {
			return m.message("Reading the files…")
		}
		return m.message("No changed files")
	}
	var rows []sideRow
	last := "."
	for _, i := range visible {
		f := m.doc.files[i]
		name := clean(f.Path)
		if tree {
			dir := path.Dir(f.Path)
			if dir != last {
				if dir != "." {
					rows = append(rows, m.heading(clean(dir)+"/", panelFiles))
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
	name = truncate(name, nameEnd-a.x-6)
	c.put(a.x+6, a.y, nameEnd, name, color, selected)
	m.markItem(c, a.x+6, a.y, nameEnd, name, panelFiles)
}

func (m *Model) commitRows(visible []int) []sideRow {
	t := m.theme
	row := func(item int, mark, text string, color, markColor rgb) sideRow {
		return sideRow{item: item, draw: func(c *canvas, a rect, selected bool) {
			x := c.put(a.x+2, a.y, a.x+a.w-1, mark, markColor, false)
			x = max(x+1, a.x+10)
			text := truncate(text, a.x+a.w-1-x)
			c.put(x, a.y, a.x+a.w-1, text, color, selected)
			m.markItem(c, x, a.y, a.x+a.w-1, text, panelCommits)
		}}
	}
	items := m.commitItems()
	offset := len(items) - len(m.snap.Commits)
	var rows []sideRow
	for _, i := range visible {
		switch {
		case i >= offset:
			k := &m.snap.Commits[i-offset]
			rows = append(rows, row(i, k.Short, clean(k.Subject), t.text, t.faint))
		case items[i].since:
			color := t.blue
			if len(m.snap.Since) == 0 {
				color = t.soft
			}
			rows = append(rows, row(i, "New", m.sinceText(), color, color))
		case items[i].work:
			rows = append(rows, row(i, "●", "Uncommitted, "+plural(len(m.snap.Work), "file"), t.amber, t.amber))
		default:
			rows = append(rows, row(i, "All", "Every change on the branch", t.text, t.text))
			if len(m.snap.Work) > 0 && m.hideUncommitted {
				rows = append(rows, row(-1, "○", "Uncommitted, hidden", t.faint, t.faint))
			}
		}
	}
	return rows
}

// commentRows returns the rows for some comments, or for all when visible is
// nil.
func (m *Model) commentRows(tree bool, visible []int) []sideRow {
	t := m.theme
	items := m.commentItems()
	if len(items) == 0 {
		return m.message("c adds a comment, f adds a flag")
	}
	var rows []sideRow
	last := ""
	if visible == nil {
		for i := range items {
			visible = append(visible, i)
		}
	}
	for _, i := range visible {
		k := items[i]
		mark, color, textColor := "▪", t.pink, t.text
		switch {
		case k.Resolved:
			mark, color, textColor = "✓", t.green, t.soft
		case k.Outdated:
			mark, textColor = "!", t.soft
		case k.IsFlag() && k.IsSent():
			mark, color = "⚐", t.soft
		case k.IsFlag():
			mark = "⚑"
		case k.IsSent():
			mark, color = "▫", t.soft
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
			rows = append(rows, m.heading(clean(path.Base(k.Path)), panelComments))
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
					body := truncate(body, a.w-6)
					c.put(a.x+4, a.y, a.x+a.w-1, body, textColor, false)
					m.markItem(c, a.x+4, a.y, a.x+a.w-1, body, panelComments)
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
			body := truncate(body, a.x+a.w-2-x)
			c.put(x, a.y, a.x+a.w-1, body, textColor, false)
			m.markItem(c, x, a.y, a.x+a.w-1, body, panelComments)
		}})
	}
	return rows
}

// drawTopPanel draws one list with tabs above it.
func (m *Model) drawTopPanel(c *canvas, area rect) {
	t := m.theme
	x, y := area.x+2, area.y
	c.fill(rect{area.x, y, area.w, 1}, t.heading)
	counts := []int{len(m.doc.files), len(m.snap.Commits), m.store.Data.Open()}
	titles, long := make([]string, len(counts)), make([]string, len(counts))
	width, gap := 0, 4
	for i, n := range counts {
		titles[i], _ = m.panelTitle(panel(i))
		long[i] = fmt.Sprintf("%s %d", titles[i], n)
		if panel(i) == panelFiles && m.snap.Detail == git.DetailCommits {
			long[i] = titles[i]
		}
		width += len(long[i]) + keycapRoom + gap
	}
	if x+width-gap > area.w-2 {
		// All keys fit in a narrow window when the counts are not there.
		gap = 2
	} else {
		titles = long
	}
	active := m.finding(m.sideTab) || m.filtered(m.sideTab)
	for p := panelFiles; p <= panelComments; p++ {
		if active && area.w < 80 && p != m.sideTab {
			// The text of the filter needs the space.
			continue
		}
		color := t.soft
		if p == m.sideTab {
			// The tab of the list on the screen has the background of the list.
			color = t.text
			bg := t.bg
			if m.focus == p {
				bg = t.active
			}
			c.fill(rect{x - 2, y, len(titles[p]) + keycapRoom + 4, 1}, bg)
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
	case m.scope.since:
		status, color = "Since your last review", t.blue
	case m.doc.commit != nil:
		status, color = m.doc.commit.Short+"  "+clean(m.doc.commit.Subject), t.blue
	}
	if active {
		m.drawFind(c, rect{x, y, min(area.w-2-x, 60), 1}, m.sideTab)
	} else if room := area.w - 2 - x; room > 10 {
		status = truncate(status, room)
		c.put(area.w-2-ansi.StringWidth(status), y, area.w-2, status, color, false)
	}
	list := rect{area.x, y + 1, area.w, area.h - 2}
	switch m.sideTab {
	case panelCommits, panelComments:
		m.drawList(c, list, m.sideTab, m.listRows(m.sideTab, false), 1)
	default:
		rows := m.listRows(panelFiles, false)
		columns := max(1, min(list.w/60, (len(rows)+list.h-1)/max(list.h, 1), 3))
		m.drawList(c, list, panelFiles, rows, columns)
	}
}

// listState is the state of a list when it was drawn. The list scrolls to its
// cursor only when this changes, so that the mouse wheel can move it away.
type listState struct{ cursor, visible, rows int }
