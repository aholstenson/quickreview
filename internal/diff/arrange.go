package diff

import (
	"math"
	"slices"
	"strings"
)

// contextLines is the number of lines around each change that a diff shows.
const contextLines = 3

// Range is a range of line numbers. Both ends are in the range.
type Range struct{ From, To int }

// Len returns the number of lines.
func (r Range) Len() int { return max(0, r.To-r.From+1) }

// Overlaps is true when both ranges have a line in common.
func (r Range) Overlaps(o Range) bool { return max(r.From, o.From) <= min(r.To, o.To) }

func (r Range) contains(n int) bool { return n >= r.From && n <= r.To }

// Gaps has the lines of a file that its diff leaves out. Gaps[i] is before the
// hunk i, and the last item is after the last hunk.
type Gaps [][]Line

// FindGaps returns the lines that f leaves out. whole is the same change with
// all lines of the file as context. ok is false when the changes are different.
func FindGaps(f, whole *File) (gaps Gaps, ok bool) {
	if len(f.Hunks) == 0 || len(whole.Hunks) != 1 {
		return nil, false
	}
	lines := whole.Hunks[0].Lines
	// skip removes the context before a line from lines.
	skip := func(until func(Line) bool) {
		n := 0
		for n < len(lines) && lines[n].Kind == Context && !until(lines[n]) {
			n++
		}
		gaps = append(gaps, lines[:n:n])
		lines = lines[n:]
	}
	for _, h := range f.Hunks {
		skip(func(l Line) bool { return l.Old == h.Lines[0].Old && l.New == h.Lines[0].New })
		if len(lines) < len(h.Lines) {
			return nil, false
		}
		for i, want := range h.Lines {
			got := lines[i]
			got.Uncommitted = want.Uncommitted
			if got != want {
				return nil, false
			}
		}
		lines = lines[len(h.Lines):]
	}
	skip(func(Line) bool { return false })
	return gaps, len(lines) == 0
}

// Options select the lines that Arrange shows.
type Options struct {
	// Gaps has the result of FindGaps. It is necessary for Opened.
	Gaps Gaps
	// Opened has lines to show in addition to the context of the changes. The
	// numbers are from the old version of the file.
	Opened []Range
	// HideSpace shows a line that changed only its whitespace as context. A
	// file without other changes gets no hunks.
	HideSpace bool
}

// Arrange returns the file with different hunks. It does not change f. The
// result can be f.
func (f *File) Arrange(o Options) *File {
	open := o.Gaps != nil && len(o.Opened) > 0
	lines := make([][]Line, len(f.Hunks))
	same, changed := true, false
	for i, h := range f.Hunks {
		lines[i] = h.Lines
		if o.HideSpace {
			lines[i] = ignoreSpace(h.Lines)
			same = same && len(lines[i]) == len(h.Lines)
		}
		changed = changed || slices.ContainsFunc(lines[i], func(l Line) bool { return l.Kind != Context })
	}
	if same && !open {
		return f
	}
	out := *f
	out.Hunks = nil
	if !changed {
		return &out
	}
	if !open {
		for i, h := range f.Hunks {
			p := part{lines: lines[i], starts: []sectionStart{{0, h.Section}}}
			p.old, p.new = h.oldEnd()-h.OldLines, h.newEnd()-h.NewLines
			out.Hunks = append(out.Hunks, p.hunks(nil)...)
		}
		return &out
	}
	p := part{}
	for i, h := range f.Hunks {
		p.lines = append(p.lines, o.Gaps[i]...)
		p.starts = append(p.starts, sectionStart{len(p.lines), h.Section})
		p.lines = append(p.lines, lines[i]...)
	}
	p.lines = append(p.lines, o.Gaps[len(f.Hunks)]...)
	out.Hunks = p.hunks(o.Opened)
	return &out
}

// part has lines that follow each other in the file.
type part struct {
	lines []Line
	// starts has the hunks from git, in order.
	starts []sectionStart
	// old and new are the line numbers before the first line.
	old, new int
}

// sectionStart is the first line of a hunk from git, with its section.
type sectionStart struct {
	line    int
	section string
}

// hunks makes the hunks for the lines near a change and the opened lines.
func (p *part) hunks(opened []Range) []Hunk {
	show := make([]bool, len(p.lines))
	near := func(i, last int) bool { return last >= 0 && max(i-last, last-i) <= contextLines }
	last := -1
	for i, l := range p.lines {
		if l.Kind != Context {
			last = i
		}
		show[i] = near(i, last)
	}
	last = -1
	for i := len(p.lines) - 1; i >= 0; i-- {
		l := &p.lines[i]
		if l.Kind != Context {
			last = i
		}
		show[i] = show[i] || near(i, last)
		for _, r := range opened {
			show[i] = show[i] || l.Old > 0 && r.contains(int(l.Old))
		}
	}
	var out []Hunk
	oldNo, newNo := p.old, p.new
	for i := 0; i < len(p.lines); {
		h := Hunk{OldStart: oldNo, NewStart: newNo}
		end := i
		for ; end < len(p.lines) && show[end] == show[i]; end++ {
			if p.lines[end].Kind != Added {
				h.OldLines++
			}
			if p.lines[end].Kind != Removed {
				h.NewLines++
			}
		}
		oldNo, newNo = oldNo+h.OldLines, newNo+h.NewLines
		if show[i] {
			// Without lines on one side, git gives the number of the line
			// before the hunk.
			h.OldStart += min(h.OldLines, 1)
			h.NewStart += min(h.NewLines, 1)
			h.Section, h.Lines = p.section(i), p.lines[i:end:end]
			out = append(out, h)
		}
		i = end
	}
	return out
}

// section returns the name of the function that contains the line before i. It
// uses the names from git where they are known, and the default rule of git for
// the other lines.
func (p *part) section(i int) string {
	const maxLen = 80
	at := len(p.starts) - 1
	for ; i >= 0; i-- {
		for at >= 0 && p.starts[at].line > i {
			at--
		}
		if at >= 0 && p.starts[at].line == i {
			return p.starts[at].section
		}
		if i == 0 {
			break
		}
		l := p.lines[i-1]
		if l.Kind == Added || l.Text == "" {
			continue
		}
		if c := l.Text[0]; c == '_' || c == '$' || c|0x20 >= 'a' && c|0x20 <= 'z' {
			return strings.TrimSpace(strings.ToValidUTF8(l.Text[:min(len(l.Text), maxLen)], ""))
		}
	}
	return ""
}

// LeftOut returns the lines of the old version that are not shown before the
// hunk i. For the number of hunks it returns the lines after the last hunk, and
// the end of the range is then not known.
func (f *File) LeftOut(i int) Range {
	r := Range{1, math.MaxInt32}
	if i > 0 {
		r.From = f.Hunks[i-1].oldEnd() + 1
	}
	if i < len(f.Hunks) {
		h := f.Hunks[i]
		r.To = h.oldEnd() - h.OldLines
	}
	return r
}

// oldEnd returns the last line of the old version that is in the hunk or before
// it.
func (h Hunk) oldEnd() int { return h.OldStart + max(h.OldLines-1, 0) }

func (h Hunk) newEnd() int { return h.NewStart + max(h.NewLines-1, 0) }

// LastOld returns the number of the last line in the old version of the file.
func (f *File) LastOld(gaps Gaps) int {
	if rest := gaps[len(gaps)-1]; len(rest) > 0 {
		return int(rest[len(rest)-1].Old)
	}
	return f.Hunks[len(f.Hunks)-1].oldEnd()
}

// MayContinue is true when the file can have lines after the last hunk. Only
// FindGaps can tell if there are any.
func (f *File) MayContinue() bool {
	if len(f.Hunks) == 0 || f.Status == StatusAdded || f.Status == StatusDeleted {
		return false
	}
	lines := f.Hunks[len(f.Hunks)-1].Lines
	if len(lines) < contextLines || lines[len(lines)-1].NoNewline {
		return false
	}
	for _, l := range lines[len(lines)-contextLines:] {
		if l.Kind != Context {
			return false
		}
	}
	return true
}
