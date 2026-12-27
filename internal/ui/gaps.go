package ui

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"

	tea "charm.land/bubbletea/v2"

	"github.com/aholstenson/quickreview/internal/diff"
	"github.com/aholstenson/quickreview/internal/git"
	"github.com/aholstenson/quickreview/internal/highlight"
)

const (
	// openLines is the number of hidden lines that open at a time.
	openLines = 20
	// unknownLines is for a gap that can also be empty. The diff does not tell
	// if the file continues after its last hunk.
	unknownLines = -1
)

// display tells how the documents show their files. A goroutine can read a
// copy, because the map never changes.
type display struct {
	// hideSpace shows lines that changed only their whitespace as context.
	hideSpace bool
	// opened has the lines between the hunks that the user opened. The numbers
	// are for the old version of a file, so they stay correct when the new
	// version changes.
	opened map[oldFile][]diff.Range
}

// oldFile is the old version of a file.
type oldFile struct{ rev, path string }

// gapsMsg has the hidden lines of a file.
type gapsMsg struct {
	file *docFile
	gaps diff.Gaps
	err  error
}

// arranged returns the file with different lines on the screen. A message for f
// that comes later does not change the result, so the result asks again.
func (f *docFile) arranged(hideSpace bool, opened []diff.Range) *docFile {
	file := f.orig.Arrange(diff.Options{Gaps: f.gaps, Opened: opened, HideSpace: hideSpace})
	if file == f.File {
		out := *f
		out.hideSpace, out.opened, out.words = hideSpace, opened, nil
		out.highlightAsked, out.gapsAsked = f.spans != nil, false
		return &out
	}
	out := &docFile{File: file, orig: f.orig, gaps: f.gaps, opened: opened, hideSpace: hideSpace, fingerprint: f.fingerprint}
	out.measure()
	if f.spans != nil {
		out.spans = f.moveColors(out.File)
	}
	return out
}

// moveColors returns the colors for the same lines in different hunks. The new
// lines have no colors.
func (f *docFile) moveColors(to *diff.File) [][][]highlight.Span {
	type key struct{ old, new int32 }
	known := map[key][]highlight.Span{}
	for h := range f.Hunks {
		for i, l := range f.Hunks[h].Lines {
			known[key{l.Old, l.New}] = f.spans[h][i]
			if l.Kind == diff.Context {
				// The line can be an added line in the result. The removed line can
				// have different text, so it gets no colors.
				known[key{0, l.New}] = f.spans[h][i]
			}
		}
	}
	out := make([][][]highlight.Span, len(to.Hunks))
	for h := range to.Hunks {
		out[h] = make([][]highlight.Span, len(to.Hunks[h].Lines))
		for i, l := range to.Hunks[h].Lines {
			spans, ok := known[key{l.Old, l.New}]
			if !ok {
				// The new version of a line is on the screen.
				spans = known[key{0, l.New}]
			}
			out[h][i] = spans
		}
	}
	return out
}

// hidden returns the number of hidden lines before a hunk, or after the last
// hunk for the number of hunks. The result can be unknownLines.
func (f *docFile) hidden(hunk int) int32 {
	r := f.LeftOut(hunk)
	if hunk == len(f.Hunks) {
		if f.gaps == nil {
			// Whitespace changes can be hidden after the last hunk.
			if r.From < f.orig.LeftOut(len(f.orig.Hunks)).From || f.orig.MayContinue() {
				return unknownLines
			}
			return 0
		}
		r.To = f.orig.LastOld(f.gaps)
	}
	return int32(r.Len())
}

// gapAt returns the hidden lines that a row stands for.
func (f *docFile) gapAt(r *row) diff.Range {
	if r.kind == rowHunk {
		return f.LeftOut(int(r.hunk))
	}
	out := f.LeftOut(len(f.Hunks))
	if r.to != unknownLines {
		out.To = out.From + int(r.to) - 1
	}
	return out
}

// readGaps reads the hidden lines of a file.
func readGaps(ctx context.Context, repo *git.Repo, d *document, f *docFile) (diff.Gaps, error) {
	whole, err := repo.WholeFile(ctx, d.oldRev, d.newRev, f.orig)
	if err != nil {
		return nil, err
	}
	gaps, ok := diff.FindGaps(f.orig, whole)
	if !ok {
		return nil, git.ErrFilesChanged
	}
	return gaps, nil
}

// fileOfOld returns the index of the file with this old version, or -1.
func (d *document) fileOfOld(o oldFile) int {
	if o.rev != d.oldRev {
		return -1
	}
	i, ok := d.byOldPath[o.path]
	if !ok {
		i, ok = d.byPath[o.path]
	}
	if !ok || d.files[i].OldPath != o.path || len(d.files[i].orig.Hunks) == 0 {
		return -1
	}
	return i
}

// arrange shows or hides the whitespace changes of all files.
func (d *document) arrange(hideSpace bool) {
	if d.partial || d.hideSpace == hideSpace {
		return
	}
	d.hideSpace = hideSpace
	inParallel(len(d.files), func(i int) { d.files[i] = d.files[i].arranged(hideSpace, d.files[i].opened) })
}

// prepare arranges the files of a new document before it comes on the screen.
// Without this, opened lines close for a moment after each load.
func (d *document) prepare(ctx context.Context, repo *git.Repo, show display) {
	if d.partial {
		return
	}
	d.arrange(show.hideSpace)
	var wg sync.WaitGroup
	for o, opened := range show.opened {
		i := d.fileOfOld(o)
		if i < 0 || len(opened) == 0 {
			continue
		}
		wg.Go(func() {
			f := d.files[i]
			// The next load tries again when the file changes at this moment.
			f.gapsAsked = true
			if gaps, err := readGaps(ctx, repo, d, f); err == nil {
				f.gaps = gaps
				d.files[i] = f.arranged(show.hideSpace, opened)
			}
		})
	}
	wg.Wait()
}

// openGap shows more lines at a gap: the lines beside the hunk above and the
// hunk below.
func (m *Model) openGap(r *row) {
	f := m.fileOf(*r)
	if f == nil || !r.isGap() {
		return
	}
	gap := f.gapAt(r)
	open := []diff.Range{gap}
	if r.to == unknownLines || r.to > openLines {
		above := diff.Range{From: gap.From, To: gap.From + openLines - 1}
		below := diff.Range{From: gap.To - openLines + 1, To: gap.To}
		switch {
		case r.kind == rowRest:
			open = []diff.Range{above}
		case r.hunk == 0:
			open = []diff.Range{below}
		default:
			above.To -= openLines / 2
			below.From += openLines / 2
			open = []diff.Range{above, below}
		}
	}
	m.selection = nil
	// A new try can work when the last one failed.
	f.gapsAsked = false
	m.setOpened(f, append(slices.Clone(f.opened), open...))
}

// setOpened selects the opened lines of a file. showOpened puts them on the
// screen.
func (m *Model) setOpened(f *docFile, lines []diff.Range) {
	opened := maps.Clone(m.display.opened)
	if opened == nil {
		opened = map[oldFile][]diff.Range{}
	}
	opened[oldFile{m.doc.oldRev, f.OldPath}] = lines
	m.display.opened = opened
}

// showOpened puts the opened lines on the screen, or asks git for them.
func (m *Model) showOpened() tea.Cmd {
	if m.doc == nil || m.rows == nil || m.doc.partial {
		return nil
	}
	var cmds []tea.Cmd
	changed := map[int]*docFile{}
	for o, opened := range m.display.opened {
		i := m.doc.fileOfOld(o)
		if i < 0 || slices.Equal(m.doc.files[i].opened, opened) {
			continue
		}
		f := m.doc.files[i]
		if f.gaps != nil {
			changed[i] = f.arranged(m.doc.hideSpace, opened)
			continue
		}
		if f.gapsAsked {
			continue
		}
		f.gapsAsked = true
		ctx, repo, doc := m.ctx, m.repo, m.doc
		cmds = append(cmds, func() tea.Msg {
			gaps, err := readGaps(ctx, repo, doc, f)
			return gapsMsg{f, gaps, err}
		})
	}
	if len(changed) > 0 {
		where := m.position()
		for i, f := range changed {
			m.doc.files[i] = f
		}
		// The positions of the lines are different now.
		m.selection, m.mouse.drag = nil, false
		m.findMatches()
		m.build()
		m.restore(where)
	}
	return tea.Batch(cmds...)
}

func (m *Model) gapsLoaded(msg gapsMsg) tea.Cmd {
	switch {
	case errors.Is(msg.err, git.ErrFilesChanged):
		return m.say("The file changed", "The diff shows the new version in a moment. Then try again.")
	case msg.err != nil:
		return m.fail(msg.err)
	}
	f := msg.file
	f.gaps = msg.gaps
	if m.cursor < len(m.rows.rows) {
		if r := &m.rows.rows[m.cursor]; r.kind == rowRest && m.fileOf(*r) == f && f.hidden(len(f.Hunks)) == 0 {
			return m.say("No more lines", "This is the end of the file.")
		}
	}
	return nil
}

// toggleSpace shows or hides the lines that changed only their whitespace.
func (m *Model) toggleSpace() {
	m.display.hideSpace = !m.display.hideSpace
	m.selection, m.mouse.drag = nil, false
	m.setDocument(m.doc)
}

// drawGap draws the header of a hunk with the number of hidden lines before
// it, or the row for the lines after the last hunk.
func (m *Model) drawGap(c *canvas, line rect, r *row, current bool) {
	t := m.theme
	f := m.doc.files[r.file]
	text, color := "Rest of the file", t.faint
	if r.kind == rowHunk {
		h := &f.Hunks[r.hunk]
		text = h.Header() + "  " + clean(h.Section)
	}
	end := line.x + line.w - 1
	if r.isGap() {
		if current {
			color = t.text
			c.fill(line, t.focus)
			action := "enter shows more"
			if r.to > 0 && r.to <= openLines {
				action = "enter shows them"
			}
			end = c.right(end-1, line.y, action, t.soft, false)
			m.button(rect{end, line.y, len(action), 1}, "enter")
			end -= 2
		}
		if r.to > 0 {
			end = c.right(end-1, line.y, plural(int(r.to), "hidden line"), color, false) - 2
		}
		c.put(line.x+gutter-2, line.y, end, "⋯", color, false)
	}
	c.put(line.x+gutter, line.y, end, text, color, false)
}
