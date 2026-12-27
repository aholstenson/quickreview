package ui

import (
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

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

// maxLineBytes is enough text for maxLineRows, for each column of the screen.
// One column can need more than one byte.
const maxLineBytes = maxLineRows * 16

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
	// partial is true when the files have no lines yet.
	partial bool
	// since is true when the document has the changes after the last review.
	since bool
	// hideSpace is true when the files do not show whitespace changes.
	hideSpace bool
	// byPath and byOldPath have the file index. byOldPath has only renamed
	// files.
	byPath, byOldPath map[string]int
}

// docFile is a file with the lines that the screen shows.
type docFile struct {
	*diff.File
	// orig is the file with the hunks from git.
	orig *diff.File
	// gaps has the lines that orig leaves out. It is nil until the user opens
	// some of them. opened has the lines that the user opened.
	gaps   diff.Gaps
	opened []diff.Range
	// gapsAsked is true after git started to read the gaps.
	gapsAsked bool
	// hideSpace is true when lines that changed only their whitespace are
	// context.
	hideSpace bool

	added, removed, uncommitted int
	fingerprint                 string
	// mixedEndings is true when only some lines end with a carriage return.
	mixedEndings bool
	// longest is the length of the longest line on the screen, in bytes.
	longest int

	highlightAsked bool
	// spans has the colored parts by hunk and line. A line is nil until its
	// colors are ready.
	spans [][][]highlight.Span
	// words has the changed parts of the lines, by the first line of each block
	// that was on the screen.
	words map[blockStart][][]diff.Span
}

func newDocument(files []diff.File, oldRev, newRev string, commit *git.Commit) *document {
	d := &document{oldRev: oldRev, newRev: newRev, commit: commit, byPath: map[string]int{}, byOldPath: map[string]int{}}
	d.files = make([]*docFile, len(files))
	inParallel(len(files), func(i int) { d.files[i] = newDocFile(&files[i]) })
	for i, f := range d.files {
		d.byPath[f.Path] = i
		if _, ok := d.byOldPath[f.OldPath]; !ok && f.Status == diff.StatusRenamed {
			d.byOldPath[f.OldPath] = i
		}
	}
	return d
}

// inParallel calls f for each number below n, and uses all processors.
func inParallel(n int, f func(i int)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), n) {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < n; i = int(next.Add(1)) - 1 {
				f(i)
			}
		})
	}
	wg.Wait()
}

func newDocFile(file *diff.File) *docFile {
	f := &docFile{File: file, orig: file, fingerprint: file.Fingerprint()}
	f.measure()
	return f
}

// measure sets the values that depend on the lines on the screen.
func (f *docFile) measure() {
	f.added, f.removed, f.uncommitted = f.Stats()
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
	for hi := range f.Hunks {
		for li := range f.Hunks[hi].Lines {
			f.longest = max(f.longest, cleanLen(f.lineText(hi, li)))
		}
	}
}

// lineText returns the text of a line without its ending. It keeps the carriage
// returns when only some lines have them.
func (f *docFile) lineText(hunk, line int) string {
	text := f.Hunks[hunk].Lines[line].Text
	if !f.mixedEndings {
		text = strings.TrimSuffix(text, "\r")
	}
	return text
}

// shown returns the text of a line as the screen shows it. There are too many
// lines to keep this text for all of them. The result has at least the first
// limit bytes, or the complete text.
func (f *docFile) shown(hunk, line, limit int) string {
	text := f.lineText(hunk, line)
	// The text on the screen is never shorter than the text in the file. The
	// extra bytes keep the last letter complete.
	const extra = 64
	if len(text)-extra > limit {
		text = text[:limit+extra]
	}
	return clean(text)
}

// documents are the parts of the branch that the user can put on the screen
// without git. The parts other than all are nil when they are too large to keep.
// since is also nil when there is no review to compare with.
type documents struct{ all, committed, work, since *document }

// part is a part of the branch that git can read again when it is not in
// documents.
type part int

const (
	// partNone is for all other changes: the whole branch or one commit.
	partNone part = iota
	partCommitted
	partWork
	partSince
)

func (d *documents) part(p part) **document {
	switch p {
	case partCommitted:
		return &d.committed
	case partWork:
		return &d.work
	case partSince:
		return &d.since
	}
	return &d.all
}

// keepParts tells which parts stay in memory after a load.
type keepParts struct {
	// screen is the part that is on the screen.
	screen part
	// display is for the part on the screen.
	display display
	// lines is the largest size of a part that stays when it is not on the
	// screen.
	lines int
}

// smallPart is the default for keepParts.lines. Most branches are smaller.
const smallPart = 20000

func (k keepParts) fits(files []diff.File) bool {
	n := 0
	for i := range files {
		for _, h := range files[i].Hunks {
			n += len(h.Lines)
		}
	}
	return n <= k.lines
}

// newDocuments prepares the parts, and removes from the snapshot the lines that
// only the parts need.
func newDocuments(s *git.Snapshot, keep keepParts) documents {
	var d documents
	d.all = newDocument(s.All, s.MergeBase, git.WorkTree, nil)
	d.all.whole = true
	// Without uncommitted changes, the committed part has the same lines as the
	// complete diff.
	if keep.screen == partCommitted || len(s.Work) == 0 || keep.fits(s.Committed) {
		d.committed = committedDocument(s, s.Committed)
	}
	if keep.screen == partWork || keep.fits(s.Work) {
		d.work = workDocument(s, s.Work)
	}
	if hasPoint(s) && (keep.screen == partSince || keep.fits(s.Since)) {
		d.since = sinceDocument(s, s.Since)
	}
	for _, doc := range []*document{d.all, d.committed, d.work, d.since} {
		if doc != nil {
			doc.partial = s.Detail != git.DetailFull
		}
	}
	s.Committed, s.Work, s.Since = nil, diff.WithoutLines(s.Work), diff.WithoutLines(s.Since)
	return d
}

// hasPoint is true when the snapshot has the changes after the last review.
func hasPoint(s *git.Snapshot) bool { return s.Point != git.Point{} && s.SinceErr == nil }

func sinceDocument(s *git.Snapshot, files []diff.File) *document {
	d := newDocument(files, s.Point.Tree, git.WorkTree, nil)
	d.since = true
	return d
}

func committedDocument(s *git.Snapshot, files []diff.File) *document {
	d := newDocument(files, s.MergeBase, s.Head, nil)
	d.at = s.Head
	return d
}

func workDocument(s *git.Snapshot, files []diff.File) *document {
	d := newDocument(files, s.Head, git.WorkTree, nil)
	d.at = s.Head
	return d
}

// lineColors returns the colors by hunk and line, for the lines that did not
// change since the colors were made.
func (f *docFile) lineColors(oldLines, newLines [][]highlight.Span) [][][]highlight.Span {
	out := make([][][]highlight.Span, len(f.Hunks))
	for h := range f.Hunks {
		out[h] = make([][]highlight.Span, len(f.Hunks[h].Lines))
		for i, l := range f.Hunks[h].Lines {
			lines, n := newLines, int(l.New)
			if l.Kind == diff.Removed {
				lines, n = oldLines, int(l.Old)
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
	// rowHunk is the header of a hunk, and rowRest is the row after the last
	// hunk. When there are hidden lines at this place, the cursor can stay here
	// to open them.
	rowHunk
	rowRest
	rowLine
	rowNote
	rowEditor
)

// row is one line of the scrolling diff. Long lines and comments use more than
// one row, and sub is the index of the row in that item. The other data is in
// rowExtra, because most rows are lines and do not need it.
type row struct {
	file, hunk, line int32
	sub              int32
	// from and to select the part of a long line. to can be after the end. For
	// rowHunk and rowRest, to is the number of hidden lines, or unknownLines.
	from, to int32
	kind     rowKind
	extra    *rowExtra
}

type rowExtra struct {
	text string
	// note is the ID of the comment.
	note string
	soft bool
}

// text returns the text of a row that is not from a file.
func (r *row) text() string {
	if r.extra == nil {
		return ""
	}
	return r.extra.text
}

func (r *row) note() string {
	if r.extra == nil {
		return ""
	}
	return r.extra.note
}

func (r *row) pos() linePos { return linePos{int(r.file), int(r.hunk), int(r.line)} }

// stop is true for rows where the cursor can stay.
func (r *row) stop() bool {
	return r.sub == 0 && (r.kind == rowFile || r.kind == rowLine || r.kind == rowNote || r.isGap())
}

// isGap is true for a row that stands for hidden lines.
func (r *row) isGap() bool { return (r.kind == rowHunk || r.kind == rowRest) && r.to != 0 }

func (r *row) sameItem(o *row) bool {
	return r.kind == o.kind && r.file == o.file && r.hunk == o.hunk && r.line == o.line && r.note() == o.note()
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
	// noted has the files that have a comment on a line.
	noted := map[int]bool{}
	sides := map[fileSide][]review.Numbered{}
	place := func(c *review.Comment, force bool) {
		at, ok := rs.place(d, c, o, sides)
		if !ok && force {
			at, ok = linePos{-1, -1, -1}, true
		}
		if ok {
			notes[at] = append(notes[at], c)
			noted[at.file] = noted[at.file] || at.line >= 0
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
	isFolded := make([]bool, len(d.files))
	total := 0
	for fi, f := range d.files {
		isFolded[fi] = o.folded(f)
		total += 4
		if !isFolded[fi] {
			for hi := range f.Hunks {
				total += len(f.Hunks[hi].Lines) + 3
			}
		}
	}
	// Long lines and comments need more rows.
	rs.rows = make([]row, 0, total+total/16+64)
	add := func(r row) { rs.rows = append(rs.rows, r) }
	addNotes := func(at linePos) {
		width := textWidth - 2
		if at.file < 0 {
			width -= keycapRoom
		}
		for _, c := range notes[at] {
			r := row{kind: rowNote, file: int32(at.file), hunk: int32(at.hunk), line: int32(at.line), extra: &rowExtra{note: c.ID}}
			if o.draft != nil && c.ID == o.draft.ID {
				r.kind = rowEditor
				for i := range o.editorRows {
					r.sub = int32(i)
					add(r)
				}
				continue
			}
			for i, l := range noteLines(c, min(width, 100)) {
				r.sub, r.extra = int32(i), &rowExtra{text: l.text, note: c.ID, soft: l.soft}
				add(r)
			}
		}
	}

	if c := d.commit; c != nil {
		add(row{kind: rowGap})
		for _, l := range wrapText(c.Subject, o.width-4-keycapRoom) {
			add(row{kind: rowTitle, extra: &rowExtra{text: l}})
		}
		add(row{kind: rowText, sub: 1})
		if c.Body != "" {
			add(row{kind: rowGap})
			for _, l := range wrapText(c.Body, min(o.width-4-keycapRoom, 100)) {
				add(row{kind: rowText, extra: &rowExtra{text: l}})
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
			add(row{kind: rowGap, file: int32(fi - 1)})
		}
		rs.fileRow = append(rs.fileRow, len(rs.rows))
		add(row{kind: rowFile, file: int32(fi), hunk: -1, line: -1})
		if d.partial {
			continue
		}
		addNotes(linePos{fi, -1, -1})
		folded := isFolded[fi]
		for _, n := range fileNotices(f, folded) {
			add(row{kind: rowNotice, file: int32(fi), extra: &rowExtra{text: n}})
		}
		if folded && !noted[fi] {
			continue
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
				add(row{kind: rowGap, file: int32(fi)})
			}
			add(row{kind: rowHunk, file: int32(fi), hunk: int32(hi), line: -1, to: f.hidden(hi)})
			for li := range h.Lines {
				r := row{kind: rowLine, file: int32(fi), hunk: int32(hi), line: int32(li), to: math.MaxInt32}
				if f.longest <= textWidth || len(h.Lines[li].Text) <= textWidth && cleanLen(f.lineText(hi, li)) <= textWidth {
					add(r)
				} else if starts := breaks(f.shown(hi, li, maxLineBytes*textWidth), textWidth, maxLineRows); len(starts) == 1 {
					add(r)
				} else {
					for i, from := range starts {
						if i == maxLineRows {
							add(row{kind: rowNotice, file: int32(fi), extra: &rowExtra{text: "This line is too long to show in full."}})
							break
						}
						r.sub, r.from, r.to = int32(i), int32(from), math.MaxInt32
						if i+1 < len(starts) {
							r.to = int32(starts[i+1])
						}
						add(r)
					}
				}
				if noted[fi] {
					addNotes(linePos{fi, hi, li})
				}
			}
		}
		if last := len(f.Hunks) - 1; last >= 0 {
			if n := f.hidden(last + 1); n != 0 {
				add(row{kind: rowRest, file: int32(fi), hunk: int32(last), line: int32(len(f.Hunks[last].Lines)), to: n})
			}
		}
	}
	return rs
}

// fileSide is one side of a file in a document.
type fileSide struct {
	file int
	side review.Side
}

// place finds the line above a comment and marks the lines of the comment.
func (rs *rowSet) place(d *document, c *review.Comment, o rowOptions, sides map[fileSide][]review.Numbered) (linePos, bool) {
	if c.OnReview() {
		return linePos{-1, -1, -1}, o.wholeBranch
	}
	if c.Commit != "" && c.Commit != o.scopeCommit {
		return linePos{}, false
	}
	fi, ok := d.byPath[c.Path]
	if !ok {
		if fi, ok = d.byOldPath[c.Path]; !ok {
			return linePos{}, false
		}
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
	linesOf := func(side review.Side) []review.Numbered {
		key := fileSide{fi, side}
		lines, ok := sides[key]
		if !ok {
			lines = review.SideLines(f.File, side)
			sides[key] = lines
		}
		return lines
	}
	side := c.Side
	start, end, exact := c.PlaceIn(linesOf(side))
	if d.since && c.Outdated {
		// The code that the comment is about changed after the review. This
		// document shows it as removed lines.
		if first, last, ok := c.Find(linesOf(review.Old)); ok {
			side, start, end, exact = review.Old, first, last, true
		}
	}
	if !exact && !o.wholeBranch {
		return linePos{}, false
	}
	open()
	at := header
	inside := false
	for hi := range f.Hunks {
		for li, l := range f.Hunks[hi].Lines {
			n := int(l.New)
			if side == review.Old {
				n = int(l.Old)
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
	case len(f.Hunks) == 0 && len(f.orig.Hunks) > 0:
		out = append(out, "Only whitespace changes, w shows them")
	case folded && len(f.Hunks) > 0:
		text := plural(f.added+f.removed, "changed line") + " folded, enter shows them"
		if f.Generated {
			text = "Generated file, " + text
		}
		out = append(out, text)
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
	sent := ""
	if c.IsSent() {
		sent = "   sent"
	}
	if c.IsFlag() && !c.Outdated {
		return []noteLine{{text: where + ", no comment" + sent}}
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
	out[0].text += sent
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
