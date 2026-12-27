package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/aholstenson/quickreview/internal/diff"
	"github.com/aholstenson/quickreview/internal/git"
	"github.com/aholstenson/quickreview/internal/highlight"
	"github.com/aholstenson/quickreview/internal/review"
)

// largeFile is the number of changed lines after which a file starts folded.
const largeFile = 1500

// maxLineRows is the number of rows that one very long line can use.
const maxLineRows = 20

// document is the set of changes on the screen: the branch, the uncommitted
// work or one commit.
type document struct {
	// oldRev and newRev are the versions that the diff compares.
	oldRev, newRev string
	commit         *git.Commit
	files          []*docFile
	// at is the commit that the document shows a version of. It is empty when
	// the document shows the working tree and the base.
	at string
	// whole is true when the document has all changes of the branch.
	whole bool
}

type docFile struct {
	*diff.File
	added, removed, uncommitted int
	fingerprint                 string
	// mixedEndings is true when only some lines end with a carriage return.
	mixedEndings bool

	highlightAsked bool
	// spans has the colored parts by hunk and line. A line is nil until its
	// colors are ready.
	spans [][][]highlight.Span
}

func newDocument(files []diff.File, oldRev, newRev string, commit *git.Commit) *document {
	d := &document{oldRev: oldRev, newRev: newRev, commit: commit}
	for i := range files {
		f := &docFile{File: &files[i]}
		f.added, f.removed, f.uncommitted = f.Stats()
		f.fingerprint = f.Fingerprint()
		crlf, lf := false, false
		for _, h := range f.Hunks {
			for _, l := range h.Lines {
				if strings.HasSuffix(l.Text, "\r") {
					crlf = true
				} else {
					lf = true
				}
			}
		}
		f.mixedEndings = crlf && lf
		d.files = append(d.files, f)
	}
	return d
}

// display returns the text of a line as the screen shows it.
func (f *docFile) display(l *diff.Line) string {
	if !f.mixedEndings {
		return clean(strings.TrimSuffix(l.Text, "\r"))
	}
	return clean(l.Text)
}

// lineColors returns the colors by hunk and line, for the lines that did not
// change since the colors were made.
func (f *docFile) lineColors(oldLines, newLines [][]highlight.Span) [][][]highlight.Span {
	out := make([][][]highlight.Span, len(f.Hunks))
	for h := range f.Hunks {
		out[h] = make([][]highlight.Span, len(f.Hunks[h].Lines))
		for i, l := range f.Hunks[h].Lines {
			lines, n := newLines, l.New
			if l.Kind == diff.Removed {
				lines, n = oldLines, l.Old
			}
			if n < 1 || n > len(lines) {
				continue
			}
			if spansHaveText(lines[n-1], strings.TrimSuffix(l.Text, "\r")) {
				out[h][i] = cleanSpans(lines[n-1])
			}
		}
	}
	return out
}

func spansHaveText(spans []highlight.Span, text string) bool {
	if text == "" {
		return false
	}
	for _, s := range spans {
		rest, ok := strings.CutPrefix(text, s.Text)
		if !ok {
			return false
		}
		text = rest
	}
	return text == ""
}

type rowKind uint8

const (
	rowGap rowKind = iota
	rowTitle
	rowText
	rowFile
	rowNotice
	rowHunk
	rowLine
	rowNote
	rowEditor
)

// row is one line of the scrolling diff. Long lines and comments use more than
// one row, and sub is the index of the row in that item.
type row struct {
	kind             rowKind
	file, hunk, line int
	sub              int
	// from and to select the part of a long line.
	from, to int
	text     string
	note     string
	soft     bool
}

// stop is true for rows where the cursor can stay.
func (r *row) stop() bool {
	return r.sub == 0 && (r.kind == rowFile || r.kind == rowLine || r.kind == rowNote)
}

func (r *row) sameItem(o *row) bool {
	return r.kind == o.kind && r.file == o.file && r.hunk == o.hunk && r.line == o.line && r.note == o.note
}

type linePos struct{ file, hunk, line int }

// placedNote is a comment with its position in the document.
type placedNote struct {
	comment *review.Comment
	// after is the line above the comment. A hunk of -1 is the file header, and
	// a file of -1 is the top of the document.
	after linePos
}

type rowOptions struct {
	width        int
	comments     []review.Comment
	draft        *review.Comment
	editorRows   int
	hideResolved bool
	scopeCommit  string
	// wholeBranch is true when the document shows all changes of the branch.
	wholeBranch bool
	folded      func(*docFile) bool
}

type rowSet struct {
	rows []row
	// marked has the lines that have an open comment.
	marked map[linePos]bool
	// noteFile has the number of open comments by file index.
	noteFile map[int]int
	fileRow  []int
}

// gutter is the width of the marks, the line numbers and the sign.
const gutter = 14

// buildRows makes the rows of the document with the comments between the lines.
func buildRows(d *document, o rowOptions) *rowSet {
	rs := &rowSet{marked: map[linePos]bool{}, noteFile: map[int]int{}}
	notes := map[linePos][]*review.Comment{}
	place := func(c *review.Comment, force bool) {
		at, ok := rs.place(d, c, o)
		if !ok && force {
			at, ok = linePos{-1, -1, -1}, true
		}
		if ok {
			notes[at] = append(notes[at], c)
		}
	}
	for i := range o.comments {
		c := &o.comments[i]
		if o.draft != nil && c.ID == o.draft.ID || c.Resolved && o.hideResolved {
			continue
		}
		place(c, false)
	}
	if o.draft != nil {
		place(o.draft, true)
	}

	textWidth := max(o.width-gutter-1, 10)
	add := func(r row) { rs.rows = append(rs.rows, r) }
	addNotes := func(at linePos) {
		width := textWidth - 2
		if at.file < 0 {
			width -= keycapRoom
		}
		for _, c := range notes[at] {
			r := row{kind: rowNote, file: at.file, hunk: at.hunk, line: at.line, note: c.ID}
			if o.draft != nil && c.ID == o.draft.ID {
				r.kind = rowEditor
				for i := range o.editorRows {
					r.sub = i
					add(r)
				}
				continue
			}
			for i, l := range noteLines(c, min(width, 100)) {
				r.sub, r.text, r.soft = i, l.text, l.soft
				add(r)
			}
		}
	}

	if c := d.commit; c != nil {
		add(row{kind: rowGap})
		for _, l := range wrapText(c.Subject, o.width-4-keycapRoom) {
			add(row{kind: rowTitle, text: l})
		}
		add(row{kind: rowText, sub: 1})
		if c.Body != "" {
			add(row{kind: rowGap})
			for _, l := range wrapText(c.Body, min(o.width-4-keycapRoom, 100)) {
				add(row{kind: rowText, text: l})
			}
		}
		add(row{kind: rowGap})
	}
	top := linePos{-1, -1, -1}
	addNotes(top)
	if len(notes[top]) > 0 {
		add(row{kind: rowGap})
	}
	for fi, f := range d.files {
		if fi > 0 {
			add(row{kind: rowGap, file: fi - 1})
		}
		rs.fileRow = append(rs.fileRow, len(rs.rows))
		add(row{kind: rowFile, file: fi, hunk: -1, line: -1})
		addNotes(linePos{fi, -1, -1})
		folded := o.folded(f)
		for _, n := range fileNotices(f, folded) {
			add(row{kind: rowNotice, file: fi, text: n})
		}
		if folded {
			// Comments stay in view, because they are the work of the user.
			for hi := range f.Hunks {
				for li := range f.Hunks[hi].Lines {
					addNotes(linePos{fi, hi, li})
				}
			}
			continue
		}
		for hi := range f.Hunks {
			h := &f.Hunks[hi]
			if hi > 0 {
				add(row{kind: rowGap, file: fi})
			}
			add(row{kind: rowHunk, file: fi, hunk: hi, text: h.Header() + "  " + clean(h.Section)})
			for li := range h.Lines {
				text := f.display(&h.Lines[li])
				r := row{kind: rowLine, file: fi, hunk: hi, line: li, to: len(text)}
				if starts := breaks(text, textWidth, maxLineRows); len(starts) == 1 {
					add(r)
				} else {
					for i, from := range starts {
						if i == maxLineRows {
							add(row{kind: rowNotice, file: fi, text: "This line is too long to show in full."})
							break
						}
						r.sub, r.from, r.to = i, from, len(text)
						if i+1 < len(starts) {
							r.to = starts[i+1]
						}
						add(r)
					}
				}
				addNotes(linePos{fi, hi, li})
			}
		}
	}
	return rs
}

// place finds the line above a comment and marks the lines of the comment.
func (rs *rowSet) place(d *document, c *review.Comment, o rowOptions) (linePos, bool) {
	if c.OnReview() {
		return linePos{-1, -1, -1}, o.wholeBranch
	}
	if c.Commit != "" && c.Commit != o.scopeCommit {
		return linePos{}, false
	}
	fi := -1
	for i, f := range d.files {
		if f.Path == c.Path || fi < 0 && f.OldPath == c.Path && f.Status == diff.StatusRenamed {
			fi = i
		}
	}
	if fi < 0 {
		return linePos{}, false
	}
	header := linePos{fi, -1, -1}
	open := func() {
		if !c.Resolved {
			rs.noteFile[fi]++
		}
	}
	if !c.OnLines() {
		open()
		return header, true
	}
	f := d.files[fi]
	start, end, exact := c.Place(f.File)
	if !exact && !o.wholeBranch {
		return linePos{}, false
	}
	open()
	at := header
	inside := false
	for hi := range f.Hunks {
		for li, l := range f.Hunks[hi].Lines {
			n := l.New
			if c.Side == review.Old {
				n = l.Old
			}
			pos := linePos{fi, hi, li}
			if !exact {
				if n > 0 && n < start {
					at = pos
				}
				continue
			}
			inside = inside || n == start
			if inside {
				if !c.Resolved {
					rs.marked[pos] = true
				}
				at = pos
			}
			if n == end {
				return at, true
			}
		}
	}
	return at, true
}

func fileNotices(f *docFile, folded bool) []string {
	var out []string
	if f.Status == diff.StatusRenamed || f.Status == diff.StatusCopied {
		verb := "Renamed"
		if f.Status == diff.StatusCopied {
			verb = "Copied"
		}
		out = append(out, verb+" from "+clean(f.OldPath))
	}
	if f.OldMode != "" && f.NewMode != "" {
		out = append(out, "File mode changed from "+f.OldMode+" to "+f.NewMode)
	}
	switch {
	case f.Binary:
		out = append(out, "Binary file")
	case len(f.Hunks) == 0 && f.Status == diff.StatusAdded:
		out = append(out, "Empty file")
	case folded && len(f.Hunks) > 0:
		out = append(out, plural(f.added+f.removed, "changed line")+" folded, enter shows them")
	}
	return out
}

type noteLine struct {
	text string
	soft bool
}

// noteLines returns the lines of a comment. The first line is the heading.
func noteLines(c *review.Comment, width int) []noteLine {
	where := c.Where()
	if c.Resolved {
		first, _, _ := strings.Cut(strings.TrimSpace(c.Body), "\n")
		if first != "" {
			where += "   " + clean(first)
		}
		return []noteLine{{text: where}}
	}
	if c.IsFlag() && !c.Outdated {
		return []noteLine{{text: where + ", no comment"}}
	}
	out := []noteLine{{text: where}}
	if c.Outdated {
		out[0].text = "the code changed"
		if !c.OnLines() {
			out[0].text = "the file has no changes now"
		}
		if c.Commit != "" {
			out[0].text = "the commit is not on the branch now"
		}
		prefix := "was " + c.Range() + "  "
		for i, l := range c.ExcerptText() {
			if i == 5 {
				out = append(out, noteLine{prefix + "…", true})
				break
			}
			out = append(out, noteLine{truncate(prefix+clean(l), width), true})
			prefix = strings.Repeat(" ", ansi.StringWidth(prefix))
		}
	}
	if strings.TrimSpace(c.Body) != "" {
		for _, l := range wrapText(c.Body, width) {
			out = append(out, noteLine{text: l})
		}
	}
	return out
}

func (f *docFile) lineSpans(hunk, line int) []highlight.Span {
	if f.spans == nil {
		return nil
	}
	return f.spans[hunk][line]
}

// uncommittedBefore is true when the line above is also uncommitted. Only the
// first line of a block gets a label.
func (f *docFile) uncommittedBefore(hunk, line int) bool {
	return line > 0 && f.Hunks[hunk].Lines[line-1].Uncommitted
}
