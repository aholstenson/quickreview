package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"

	"github.com/aholstenson/quickreview/internal/git"
	"github.com/aholstenson/quickreview/internal/highlight"
	"github.com/aholstenson/quickreview/internal/review"
)

// Markdown preview

type previewState struct {
	lines []previewLine
	// start has the first line of each comment.
	start map[string]int
	count int
	// sent is the number of open comments that are left out.
	sent int
	top  int
}

type previewLine struct {
	spans []highlight.Span
	bold  bool
	faint bool
}

func (m *Model) markdown(comments []review.Comment) review.Document {
	short := map[string]string{}
	for _, c := range m.snap.Commits {
		short[c.Hash] = c.Short
	}
	return review.Markdown(comments, review.Options{
		Files:    m.snap.All,
		Language: highlight.Language,
		ShortHash: func(h string) string {
			if s := short[h]; s != "" {
				return s
			}
			return h[:min(len(h), 8)]
		},
	})
}

func (m *Model) openPreview() {
	m.mode = modePreview
	m.preview.top = 0
	m.sideTab = panelComments
	m.buildPreview()
	m.scrollPreview(0)
}

// buildPreview makes the lines of the preview with their colors. The preview
// has the text that y copies.
func (m *Model) buildPreview() {
	if m.mode != modePreview {
		return
	}
	d := m.markdown(m.store.Data.ToCopy(false))
	sent := m.store.Data.Open() - d.Count
	if d.Count == 0 {
		text := "There are no open comments. c adds one."
		if sent > 0 {
			text = "There are no new comments. Y copies " + plural(sent, "comment") + " again."
		}
		none := previewLine{spans: []highlight.Span{{Text: text}}, faint: true}
		m.preview = previewState{lines: []previewLine{none}, sent: sent}
		return
	}
	width := max(m.layout().diff.w-4, 10)
	p := previewState{start: map[string]int{}, count: d.Count, sent: sent, top: m.preview.top}
	source := strings.Split(strings.TrimSuffix(d.Text, "\n"), "\n")
	index := make([]int, len(source)+1)
	fence, lang := "", ""
	var code []string
	flush := func(first int) {
		colored := highlight.Code(lang, strings.Join(code, "\n"))
		for i, line := range code {
			index[first+i] = len(p.lines)
			spans := []highlight.Span{{Text: clean(line)}}
			if i < len(colored) && len(colored[i]) > 0 {
				spans = cleanSpans(colored[i])
			}
			p.lines = append(p.lines, previewLine{spans: spans})
		}
		code = nil
	}
	for i, line := range source {
		index[i] = len(p.lines)
		switch {
		case fence != "" && line == fence:
			flush(i - len(code))
			p.lines = append(p.lines, previewLine{spans: []highlight.Span{{Text: line}}, faint: true})
			fence = ""
		case fence != "":
			code = append(code, line)
		case strings.HasPrefix(line, "```"):
			lang = strings.TrimLeft(line, "`")
			fence = line[:len(line)-len(lang)]
			p.lines = append(p.lines, previewLine{spans: []highlight.Span{{Text: line}}, faint: true})
		default:
			for _, l := range wrapText(line, width) {
				p.lines = append(p.lines, previewLine{spans: []highlight.Span{{Text: l}}, bold: strings.HasPrefix(line, "#")})
			}
		}
	}
	if fence != "" {
		flush(len(source) - len(code))
	}
	for id, line := range d.Lines {
		p.start[id] = index[min(line, len(source))]
	}
	m.preview = p
}

func (m *Model) scrollPreview(n int) {
	h := m.layout().diff.h - 2
	m.preview.top = max(0, min(m.preview.top+n, len(m.preview.lines)-h))
}

func (m *Model) previewKey(key string) tea.Cmd {
	half := max(1, m.layout().diff.h/2)
	l := &m.lists[panelComments]
	items := m.commentItems()
	switch key {
	case "esc", "p", "q":
		m.mode = modeNormal
	case "y":
		return m.copyReview(false)
	case "Y":
		return m.copyReview(true)
	case "R":
		return m.commentOnReview()
	case "?":
		m.mode, m.helpTop = modeHelp, 0
	case "j", "down", "n", "k", "up", "N":
		dir := 1
		if key == "k" || key == "up" || key == "N" {
			dir = -1
		}
		if i := l.cursor + dir; i >= 0 && i < len(items) {
			l.cursor = i
			if at, ok := m.preview.start[items[i].ID]; ok {
				m.preview.top = max(0, at-2)
				m.scrollPreview(0)
			}
		}
	case "ctrl+d", "pgdown":
		m.scrollPreview(half)
	case "ctrl+u", "pgup":
		m.scrollPreview(-half)
	case "g", "home":
		m.preview.top = 0
	case "G", "end":
		m.scrollPreview(len(m.preview.lines))
	case "enter":
		m.mode, m.focus = modeNormal, panelDiff
		if l.cursor < len(items) {
			return m.openNote(items[l.cursor].ID)
		}
	case "e":
		if c := m.noteAtCursor(); c != nil {
			m.mode = modeNormal
			cmd := m.openNote(c.ID)
			return tea.Batch(cmd, m.edit(*c))
		}
	case "r":
		if c := m.noteAtCursor(); c != nil {
			return m.toggleResolved(c.ID)
		}
	}
	return nil
}

func (m *Model) drawPreview(c *canvas, area rect) {
	t := m.theme
	c.fill(rect{area.x, area.y, area.w, 1}, t.bar)
	x, end := area.x+2, area.x+area.w-2
	next := c.put(x, area.y, end, "Review as Markdown", t.text, true)
	detail := plural(m.preview.count, "open comment") + ", resolved ones are left out"
	if m.preview.sent > 0 {
		detail = plural(m.preview.count, "new comment") + ", sent and resolved ones are left out"
	}
	c.put(next+3, area.y, end, detail, t.soft, false)
	for y := 0; y < area.h-2 && m.preview.top+y < len(m.preview.lines); y++ {
		l := m.preview.lines[m.preview.top+y]
		at := x
		for _, s := range l.spans {
			color := t.class(s.Class)
			if l.faint {
				color = t.faint
			}
			at = c.put(at, area.y+2+y, end, s.Text, color, l.bold)
		}
	}
	content := rect{area.x, area.y + 2, area.w, area.h - 2}
	m.drawScrollbar(c, content, len(m.preview.lines), content.h, m.preview.top, func(top int) { m.preview.top = top })
}

// Help

type helpSection struct {
	title string
	keys  []hint
}

var helpColumns = [2][]helpSection{
	{
		{"Move", []hint{
			{"j k ↑ ↓", "line"}, {"ctrl+d ctrl+u", "half page"}, {"g G", "top, end"},
			{"← → h l", "previous, next file"}, {"shift+← → , .", "previous, next commit"}, {"D d", "previous, next change"},
			{"N n", "previous, next comment"},
		}},
		{"Find", []hint{
			{"/ s", "filter a list, search the diff"}, {"N n", "previous, next match"}, {"esc", "clear"},
		}},
		{"Panels", []hint{
			{"tab", "next panel"}, {"1 2 3", "Files, Commits, Comments"}, {"4", "diff"},
			{"L", "column or top panel"}, {"+ -", "panel size"},
		}},
		{"Compare", []hint{
			{"B", "switch the reviewed branch"}, {"b", "choose base branch"}, {"u", "show or hide uncommitted"}, {"w", "show or hide whitespace changes"}, {"S", "changes since your review"}, {"ctrl+r", "reload changes"}, {"q", "quit"},
		}},
	},
	{
		{"Review", []hint{
			{"v", "select lines"}, {"J K", "select down, up"}, {"c", "comment on line or range"}, {"C", "comment on file"},
			{"R", "comment on whole review"}, {"f", "flag without a comment"}, {"e x", "edit, delete"},
			{"r", "resolve or reopen"}, {"H", "show or hide resolved"}, {"space", "mark file as viewed"},
			{"enter", "fold a file, open hidden lines"}, {"o", "open file in $EDITOR"}, {"p", "preview Markdown"}, {"y", "copy new comments, end review"},
			{"Y", "copy all, end review"},
		}},
		{"Mouse", []hint{
			{"click", "select an item or a key hint"}, {"drag", "select lines"},
			{"double-click", "comment, edit, fold or open"}, {"wheel", "scroll under the pointer"},
		}},
	},
}

func helpLines(sections []helpSection) []hint {
	var out []hint
	for i, s := range sections {
		if i > 0 {
			out = append(out, hint{})
		}
		out = append(out, hint{"", s.title})
		out = append(out, s.keys...)
	}
	return out
}

func (m *Model) helpKey(key string) tea.Cmd {
	switch key {
	case "j", "down":
		m.helpTop++
	case "k", "up":
		m.helpTop = max(0, m.helpTop-1)
	case "esc", "q", "?":
		m.mode = modeNormal
	}
	return nil
}

func (m *Model) drawHelp(c *canvas) {
	t := m.theme
	columns := [][]hint{helpLines(helpColumns[0]), helpLines(helpColumns[1])}
	w := 100
	if c.w < w+2 {
		w = min(50, c.w-2)
		columns = [][]hint{append(append(columns[0], hint{}), columns[1]...)}
	}
	rows := 0
	for _, l := range columns {
		rows = max(rows, len(l))
	}
	h := min(rows+4, c.h-2)
	box := rect{(c.w - w) / 2, (c.h - h) / 2, w, h}
	m.hits = nil
	m.onClick(rect{0, 0, c.w, c.h}, func() tea.Cmd { m.mode = modeNormal; return nil })
	c.fill(box, t.bar)
	c.put(box.x+3, box.y+1, box.x+w, "Keys", t.text, true)
	c.right(box.x+w-3, box.y+1, "esc close", t.soft, false)
	visible := h - 4
	m.helpTop = max(0, min(m.helpTop, rows-visible))
	for i, l := range columns {
		x := box.x + 3 + i*(w/2)
		for y := 0; y < visible && m.helpTop+y < len(l); y++ {
			k := l[m.helpTop+y]
			if k.key == "" {
				c.put(x, box.y+3+y, box.x+w-1, k.text, t.soft, true)
				continue
			}
			c.put(x, box.y+3+y, box.x+w-1, k.key, t.blue, true)
			c.put(x+16, box.y+3+y, box.x+w-1, k.text, t.text, false)
		}
	}
}

// Branch picker

type branchesMsg struct {
	// review is true for the list of branches to review.
	review   bool
	branches []git.Branch
	err      error
}

// loadBranches opens the picker for the branch to review, or for the base.
func (m *Model) loadBranches(toReview bool) tea.Cmd {
	ctx, repo := m.ctx, m.repo
	return func() tea.Msg {
		branches, err := repo.Branches(ctx)
		reviewed, bases := review.Recent(repo.CommonDir)
		if toReview {
			git.SortForReview(branches, reviewed)
		} else {
			git.SortForBase(branches, bases)
		}
		return branchesMsg{toReview, branches, err}
	}
}

func (m *Model) openPicker(msg branchesMsg) tea.Cmd {
	if msg.err != nil {
		return m.fail(msg.err)
	}
	if m.mode != modeNormal {
		return nil
	}
	hidden := func(b git.Branch) bool { return b.Ref == "" || b.Name == m.snap.Branch }
	if msg.review {
		hidden = m.isReviewed
	}
	branches := slices.DeleteFunc(msg.branches, hidden)
	if msg.review && len(branches) == 0 {
		return m.say("No other branch", "This repository has no other branch or worktree to review.")
	}
	input := textinput.New()
	input.Prompt = ""
	input.Placeholder = "Type a branch, tag or commit"
	if msg.review {
		input.Placeholder = "Type a branch or a worktree"
	}
	input.SetWidth(48)
	base := lipgloss.NewStyle().Foreground(m.theme.text.color()).Background(m.theme.field.color())
	s := input.Styles()
	s.Focused.Text, s.Focused.Prompt = base, base
	s.Focused.Placeholder = base.Foreground(m.theme.faint.color())
	s.Cursor.Color = m.theme.text.color()
	s.Cursor.Blink = !m.steadyCursor
	input.SetStyles(s)
	m.picker = pickerState{input: input, review: msg.review, branches: branches}
	m.mode = modePicker
	return m.picker.input.Focus()
}

// isReviewed is true for the branch on the screen. A branch that the program
// reads without a checkout can be checked out later. The worktree is then a
// different choice, because it can have uncommitted changes.
func (m *Model) isReviewed(b git.Branch) bool {
	if b.Worktree == "" {
		return !m.repo.OnDisk() && b.Name == m.snap.Branch
	}
	return m.repo.OnDisk() && sameFolder(b.Worktree, m.repo.Root)
}

func sameFolder(a, b string) bool {
	x, errX := os.Stat(a)
	y, errY := os.Stat(b)
	return errX == nil && errY == nil && os.SameFile(x, y)
}

// choices returns the branches that contain the text of the user. For a review
// the text can also be from the name of the worktree folder. A branch with
// exactly this name is first.
func (p *pickerState) choices() []git.Branch {
	want := strings.ToLower(strings.TrimSpace(p.input.Value()))
	var exact, out []git.Branch
	for _, b := range p.branches {
		name := strings.ToLower(b.Name)
		if name == want {
			exact = append(exact, b)
		} else if strings.Contains(name, want) ||
			p.review && b.Worktree != "" && strings.Contains(strings.ToLower(filepath.Base(b.Worktree)), want) {
			out = append(out, b)
		}
	}
	return append(exact, out...)
}

func (m *Model) pickerKey(msg tea.KeyPressMsg) tea.Cmd {
	choices := m.picker.choices()
	switch msg.String() {
	case "esc", "ctrl+c":
		m.mode = modeNormal
		return nil
	case "down", "ctrl+n", "tab":
		m.picker.cursor = min(m.picker.cursor+1, max(len(choices)-1, 0))
		return nil
	case "up", "ctrl+p", "shift+tab":
		m.picker.cursor = max(m.picker.cursor-1, 0)
		return nil
	case "enter":
		if m.picker.cursor < len(choices) {
			return m.choose(choices[m.picker.cursor])
		}
		if name := strings.TrimSpace(m.picker.input.Value()); name != "" && !m.picker.review {
			return m.setBase(name)
		}
		return nil
	}
	return m.updatePicker(msg)
}

func (m *Model) updatePicker(msg tea.Msg) tea.Cmd {
	before := m.picker.input.Value()
	var cmd tea.Cmd
	m.picker.input, cmd = m.picker.input.Update(msg)
	if m.picker.input.Value() != before {
		m.picker.cursor = 0
	}
	return cmd
}

// choose uses the selected branch of the picker.
func (m *Model) choose(b git.Branch) tea.Cmd {
	if m.picker.review {
		return m.switchTo(b)
	}
	return m.setBase(b.Name)
}

type baseMsg struct {
	repo *git.Repo
	name string
	err  error
}

// setBase checks the new base before it saves the name.
func (m *Model) setBase(name string) tea.Cmd {
	m.mode = modeNormal
	ctx, repo := m.ctx, m.repo
	return func() tea.Msg {
		return baseMsg{repo, name, repo.CheckBase(ctx, name)}
	}
}

func (m *Model) baseLoaded(msg baseMsg) tea.Cmd {
	if msg.repo != m.repo {
		// The user went to a different branch during the check.
		return nil
	}
	if msg.err != nil {
		return m.fail(msg.err)
	}
	if m.atStart(m.repo) {
		m.opts.Base = ""
	}
	m.scope = scope{}
	if err := m.store.Update(func(d *review.Data) { d.Base = msg.name }); err != nil {
		return m.fail(err)
	}
	return m.refresh()
}

func (m *Model) drawPicker(c *canvas) {
	t := m.theme
	w, h := min(84, c.w-2), min(16, c.h-2)
	box := rect{(c.w - w) / 2, (c.h - h) / 2, w, h}
	title, none := "Compare with", "No branch has this name. enter tries it as a commit."
	if m.picker.review {
		title, none = "Review", "No branch or worktree has this name."
	}
	m.hits = nil
	m.onClick(rect{0, 0, c.w, c.h}, func() tea.Cmd { m.mode = modeNormal; return nil })
	c.fill(box, t.bar)
	m.onClick(box, func() tea.Cmd { return nil })
	c.put(box.x+3, box.y+1, box.x+w, title, t.text, true)
	c.right(box.x+w-3, box.y+1, "enter select   esc close", t.soft, false)
	c.fill(rect{box.x + 2, box.y + 3, w - 4, 1}, t.field)
	field := w - 6
	text := ansi.Truncate(m.picker.input.View(), field, "")
	c.block(box.x+3, box.y+3, ansi.StringWidth(text), text)
	choices := m.picker.choices()
	visible := h - 6
	if len(choices) == 0 {
		c.put(box.x+3, box.y+5, box.x+w-3, none, t.faint, false)
	}
	top := max(0, m.picker.cursor-visible+1)
	for y := 0; y < visible && top+y < len(choices); y++ {
		i := top + y
		line := rect{box.x + 2, box.y + 5 + y, w - 4, 1}
		if i == m.picker.cursor {
			c.fill(line, t.focus)
		}
		b := &choices[i]
		facts := m.branchFacts(b)
		// The name is more important than the facts.
		if room := line.w - 4 - ansi.StringWidth(b.Name); room >= 12 {
			c.right(line.x+line.w-1, line.y, truncate(facts, room), t.soft, false)
		}
		c.put(line.x+1, line.y, line.x+line.w-1, truncate(clean(b.Name), line.w-2), t.text, i == m.picker.cursor)
		m.onClick(line, func() tea.Cmd { return m.choose(*b) })
	}
}

// branchFacts tells why a branch is at its place in the list.
func (m *Model) branchFacts(b *git.Branch) string {
	var facts []string
	if !m.picker.review && b.Name == m.snap.Base {
		facts = append(facts, "selected")
	}
	if b.Default {
		facts = append(facts, "default")
	}
	if b.Worktree != "" {
		facts = append(facts, "worktree "+clean(filepath.Base(b.Worktree)))
	}
	return strings.Join(append(facts, ago(b.Used, m.now())), " · ")
}
