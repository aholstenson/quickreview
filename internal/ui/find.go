package ui

import (
	"cmp"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// findState has the text that the user looks for in each panel. In a list the
// text is a filter. In the diff it is a search.
type findState struct {
	text  [4]string
	input textinput.Model
	// panel is the panel that gets the text in modeFind.
	panel panel
	// replace is true until the first key. A letter then replaces the text of
	// the last time.
	replace bool
	// from is the position in the diff before the search.
	from position
	// matches has the lines of the document that contain the search text.
	matches []linePos
	// unfolded is the file that the search opened to show a match.
	unfolded string
}

// finder finds text. It ignores the case, unless the text has a capital letter.
type finder struct {
	text  string
	exact bool
}

func newFinder(text string) finder {
	return finder{text, strings.IndexFunc(text, unicode.IsUpper) >= 0}
}

// next returns the first place at or after from, or -1.
func (f finder) next(s string, from int) (start, end int) {
	if f.text == "" || from > len(s) {
		return -1, -1
	}
	if f.exact {
		i := strings.Index(s[from:], f.text)
		if i < 0 {
			return -1, -1
		}
		return from + i, from + i + len(f.text)
	}
	first := f.text[0]
	for i := from; i < len(s); i++ {
		// Bit 0x20 is the difference between a small and a capital letter.
		if first < utf8.RuneSelf && s[i]|0x20 != first|0x20 || !utf8.RuneStart(s[i]) {
			continue
		}
		if n := foldPrefix(s[i:], f.text); n > 0 {
			return i, i + n
		}
	}
	return -1, -1
}

func (f finder) in(s string) bool {
	i, _ := f.next(s, 0)
	return i >= 0
}

// foldPrefix returns the length of the start of s that is equal to text, or 0.
// text must be in small letters.
func foldPrefix(s, text string) int {
	n := 0
	for len(text) > 0 {
		want, size := utf8.DecodeRuneInString(text)
		got, length := utf8.DecodeRuneInString(s[n:])
		if length == 0 || got != want && unicode.ToLower(got) != want {
			return 0
		}
		text, n = text[size:], n+length
	}
	return n
}

// filter has the words of a list filter. An item must contain all of them.
type filter []finder

func newFilter(text string) filter {
	var f filter
	for _, word := range strings.Fields(text) {
		f = append(f, newFinder(word))
	}
	return f
}

func (f filter) match(texts ...string) bool {
	for _, w := range f {
		if !slices.ContainsFunc(texts, w.in) {
			return false
		}
	}
	return true
}

// matchCommit also accepts the start of a hash.
func (f filter) matchCommit(hash, subject, author string) bool {
	for _, w := range f {
		isHash := len(w.text) >= 4 && strings.HasPrefix(hash, strings.ToLower(w.text))
		if !isHash && !w.in(subject) && !w.in(author) {
			return false
		}
	}
	return true
}

func (m *Model) filtered(p panel) bool {
	return p != panelDiff && strings.TrimSpace(m.find.text[p]) != ""
}

// finding is true while the user writes the text for a panel.
func (m *Model) finding(p panel) bool { return m.mode == modeFind && m.find.panel == p }

// visible returns the items of a list that agree with its filter.
func (m *Model) visible(p panel) []int {
	f := newFilter(m.find.text[p])
	keep := func(int) bool { return true }
	if len(f) > 0 {
		switch p {
		case panelFiles:
			keep = func(i int) bool { return f.match(m.doc.files[i].Path, m.doc.files[i].OldPath) }
		case panelCommits:
			items := m.commitItems()
			offset := len(items) - len(m.snap.Commits)
			keep = func(i int) bool {
				if i < offset {
					return items[i].work && f.match("Uncommitted")
				}
				k := &m.snap.Commits[i-offset]
				return f.matchCommit(k.Hash, k.Subject, k.Author)
			}
		case panelComments:
			items := m.commentItems()
			keep = func(i int) bool {
				flag := ""
				if items[i].IsFlag() {
					flag = "Flag"
				}
				return f.match(items[i].Path, items[i].Body, flag)
			}
		}
	}
	out := make([]int, 0, m.listLen(p))
	for i := range m.listLen(p) {
		if keep(i) {
			out = append(out, i)
		}
	}
	return out
}

// listCursor returns the selected item of a list. While the user writes a
// filter that hides the selected item, it is the first match, because enter
// selects that one.
func (m *Model) listCursor(p panel, visible []int) int {
	at := m.lists[p].cursor
	if _, ok := slices.BinarySearch(visible, at); !ok && m.finding(p) && len(visible) > 0 {
		return visible[0]
	}
	return at
}

// moveItem moves the cursor of a list by a number of visible items.
func (m *Model) moveItem(p panel, delta int) tea.Cmd {
	visible := m.visible(p)
	if len(visible) == 0 {
		return nil
	}
	at, found := slices.BinarySearch(visible, m.listCursor(p, visible))
	if !found && delta > 0 {
		// The item at this position is the next one.
		at--
	}
	to := max(0, min(at+delta, len(visible)-1))
	if found && to == at {
		return nil
	}
	return m.selectItem(p, visible[to])
}

// fileBeside returns the next or the previous file of the file list, or -1.
func (m *Model) fileBeside(file, dir int) int {
	visible := m.visible(panelFiles)
	at, found := slices.BinarySearch(visible, file)
	if dir < 0 {
		at--
	} else if found {
		at++
	}
	if at < 0 || at >= len(visible) {
		return -1
	}
	return visible[at]
}

// openFind starts the text input for the panel with the focus.
func (m *Model) openFind() {
	p := m.focus
	input := textinput.New()
	input.SetValue(m.find.text[p])
	input.CursorEnd()
	// The model draws the text and the cursor. The input only edits.
	style := input.Styles()
	style.Cursor.Blink = false
	input.SetStyles(style)
	input.Focus()
	m.find.input, m.find.panel, m.find.replace = input, p, m.find.text[p] != ""
	if p == panelDiff {
		m.find.from = m.position()
	}
	m.selection = nil
	m.mode = modeFind
}

func (m *Model) findKey(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	switch key {
	case "enter", "esc", "ctrl+c", "up", "down", "ctrl+p", "ctrl+n":
		return m.findPress(key)
	}
	if m.find.replace && msg.Text != "" {
		m.find.input.SetValue("")
	}
	return m.updateFind(msg)
}

// findPress handles the keys that do not change the text.
func (m *Model) findPress(key string) tea.Cmd {
	p := m.find.panel
	switch key {
	case "enter":
		if p == panelDiff {
			m.mode = modeNormal
			return nil
		}
		visible := m.visible(p)
		at := m.listCursor(p, visible)
		m.mode = modeNormal
		if len(visible) > 0 && at != m.lists[p].cursor {
			return m.selectItem(p, at)
		}
	case "esc", "ctrl+c":
		m.mode = modeNormal
		m.clearFind(p)
		if p == panelDiff {
			m.foldAgain()
			m.restore(m.find.from)
		}
	case "down", "ctrl+n":
		m.find.replace = false
		if p == panelDiff {
			m.moveMatch(1)
			return nil
		}
		return m.moveItem(p, 1)
	case "up", "ctrl+p":
		m.find.replace = false
		if p == panelDiff {
			m.moveMatch(-1)
			return nil
		}
		return m.moveItem(p, -1)
	}
	return nil
}

func (m *Model) updateFind(msg tea.Msg) tea.Cmd {
	if _, ok := msg.(tea.PasteMsg); ok && m.find.replace {
		m.find.input.SetValue("")
	}
	var cmd tea.Cmd
	m.find.input, cmd = m.find.input.Update(msg)
	switch msg.(type) {
	case tea.KeyPressMsg, tea.PasteMsg:
		m.find.replace = false
	}
	p, text := m.find.panel, m.find.input.Value()
	if text == m.find.text[p] {
		return cmd
	}
	m.find.text[p] = text
	if p == panelDiff {
		m.findMatches()
		m.foldAgain()
		m.restore(m.find.from)
		if len(m.find.matches) > 0 {
			at := m.cursorPos()
			i := sort.Search(len(m.find.matches), func(i int) bool { return comparePos(m.find.matches[i], at) >= 0 })
			m.showMatch(m.find.matches[i%len(m.find.matches)])
		}
	}
	return cmd
}

func (m *Model) clearFind(p panel) {
	m.find.text[p] = ""
	if p == panelDiff {
		m.find.matches = nil
	}
}

// findMatches finds the lines with the search text, also in folded files.
func (m *Model) findMatches() {
	m.find.matches = nil
	f := newFinder(m.find.text[panelDiff])
	if f.text == "" {
		return
	}
	for fi, file := range m.doc.files {
		for hi := range file.Hunks {
			lines := file.Hunks[hi].Lines
			for li := range lines {
				if f.in(lines[li].Text) {
					m.find.matches = append(m.find.matches, linePos{fi, hi, li})
				}
			}
		}
	}
}

func comparePos(a, b linePos) int {
	return cmp.Or(cmp.Compare(a.file, b.file), cmp.Compare(a.hunk, b.hunk), cmp.Compare(a.line, b.line))
}

func (m *Model) cursorPos() linePos {
	if m.cursor >= len(m.rows.rows) {
		return linePos{-1, -1, -1}
	}
	r := &m.rows.rows[m.cursor]
	return linePos{r.file, r.hunk, r.line}
}

// moveMatch moves to the next or the previous line with the search text. After
// the last match it continues at the first.
func (m *Model) moveMatch(dir int) {
	n := len(m.find.matches)
	if n == 0 {
		return
	}
	i, found := slices.BinarySearchFunc(m.find.matches, m.cursorPos(), comparePos)
	if dir < 0 {
		i--
	} else if found {
		i++
	}
	m.showMatch(m.find.matches[(i+n)%n])
}

// showMatch moves to a line, and opens its file when it is folded.
func (m *Model) showMatch(at linePos) {
	m.selection = nil
	f := m.doc.files[at.file]
	if f.fingerprint != m.find.unfolded {
		m.foldAgain()
	}
	if m.isFolded(f) {
		m.folded[f.fingerprint] = false
		m.find.unfolded = f.fingerprint
		m.rebuild()
	}
	for i := m.rows.fileRow[at.file]; i < len(m.rows.rows); i++ {
		if r := &m.rows.rows[i]; r.kind == rowLine && r.hunk == at.hunk && r.line == at.line {
			m.moveTo(i)
			return
		}
	}
}

// foldAgain folds the file that the search opened.
func (m *Model) foldAgain() {
	id := m.find.unfolded
	if id == "" {
		return
	}
	m.find.unfolded = ""
	for _, f := range m.doc.files {
		if f.fingerprint == id && !m.isFolded(f) {
			m.folded[id] = true
			m.rebuild()
			return
		}
	}
}

// findCount describes the result: the short text is for a narrow panel.
func (m *Model) findCount(p panel) (long, short string) {
	if m.find.text[p] == "" {
		return "", ""
	}
	if p != panelDiff {
		n := len(m.visible(p))
		return fmt.Sprintf("%d of %d", n, m.listLen(p)), fmt.Sprint(n)
	}
	n := len(m.find.matches)
	if n == 0 {
		return "no match", "0"
	}
	if i, found := slices.BinarySearchFunc(m.find.matches, m.cursorPos(), comparePos); found {
		return fmt.Sprintf("%d of %d", i+1, n), fmt.Sprintf("%d/%d", i+1, n)
	}
	return plural(n, "line"), fmt.Sprint(n)
}

// drawFind draws the text of a panel at the left of an area, and the number of
// results at the right.
func (m *Model) drawFind(c *canvas, area rect, p panel) {
	t := m.theme
	text := m.find.text[p]
	end := area.x + area.w
	count, short := m.findCount(p)
	if ansi.StringWidth(text)+3+len(count) > area.w {
		count = short
	}
	if count != "" {
		color := t.soft
		if m.focus == p {
			color = t.text
		}
		end = c.right(end, area.y, count, color, false) - 1
	}
	x := c.put(area.x, area.y, end, "/", t.teal, true)
	room := end - x - 1
	if !m.finding(p) {
		c.put(x, area.y, end, truncate(clean(text), room+1), t.teal, true)
		return
	}
	at := min(m.find.input.Position(), len([]rune(text)))
	before, after := clean(string([]rune(text)[:at])), clean(string([]rune(text)[at:]))
	if w := ansi.StringWidth(before); w > room {
		before = ansi.TruncateLeft(before, w-room, "")
	}
	start := x
	x = c.put(x, area.y, end, before, t.text, true)
	c.put(x, area.y, end, after, t.text, true)
	if m.find.replace {
		for i := start; i < min(start+ansi.StringWidth(before+after), end); i++ {
			c.at(i, area.y).bg = t.match
		}
	}
	if p := c.at(x, area.y); p != nil && x < end {
		p.fg, p.bg = p.bg, t.text
	}
}

// markText colors the parts of a text that a finder finds. The part of the
// text from byte `from` to byte `to` is on the canvas at x.
func (m *Model) markText(c *canvas, x, y, maxX int, text string, from, to int, f finder, strong bool) {
	t := m.theme
	// A long line has many rows, and each row needs only its own part. The same
	// letter can have a different length in the other case.
	text = text[:min(len(text), to+len(f.text)*utf8.UTFMax)]
	for start, end := f.next(text, 0); start >= 0 && start < to; start, end = f.next(text, end) {
		a, b := max(start, from), min(end, to)
		if a >= b {
			continue
		}
		first := x + ansi.StringWidth(text[from:a])
		for i := first; i < min(first+ansi.StringWidth(text[a:b]), maxX); i++ {
			p := c.at(i, y)
			if p == nil {
				break
			}
			p.bg = t.match
			if strong {
				p.fg, p.bg = t.bg, t.teal
			}
		}
	}
}

// markItem colors the words of the filter in a row of a list.
func (m *Model) markItem(c *canvas, x, y, maxX int, text string, p panel) {
	for _, f := range newFilter(m.find.text[p]) {
		m.markText(c, x, y, maxX, text, 0, len(text), f, false)
	}
}
