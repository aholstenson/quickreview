package ui

import (
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/aholstenson/quickreview/internal/diff"
)

const (
	// maxWordBlock is the number of lines of the largest block that gets marks
	// on its changed words.
	maxWordBlock = 1000
	// maxWordLine is the length of the longest line that gets these marks.
	maxWordLine = 10000
)

// blockStart is the position of the first line of a block of changed lines.
type blockStart struct{ hunk, line int }

// changedWords returns the changed parts of a line. The offsets are for the
// result of lineText. It compares a block when one of its lines comes on the
// screen, because a large branch has too many blocks to compare all of them.
func (f *docFile) changedWords(hunk, line int) []diff.Span {
	lines := f.Hunks[hunk].Lines
	if lines[line].Kind == diff.Context {
		return nil
	}
	// A block has its removed lines first.
	start, end := line, line+1
	for start > 0 && line-start <= maxWordBlock && lines[start-1].Kind != diff.Context &&
		(lines[start-1].Kind == diff.Removed || lines[start].Kind == diff.Added) {
		start--
	}
	for end < len(lines) && end-line <= maxWordBlock && lines[end].Kind != diff.Context &&
		(lines[end].Kind == diff.Added || lines[end-1].Kind == diff.Removed) {
		end++
	}
	if end-start > maxWordBlock {
		return nil
	}
	key := blockStart{hunk, start}
	block, ok := f.words[key]
	if !ok {
		block = f.compareBlock(hunk, start, end)
		if f.words == nil {
			f.words = map[blockStart][][]diff.Span{}
		}
		f.words[key] = block
	}
	return block[line-start]
}

func (f *docFile) compareBlock(hunk, start, end int) [][]diff.Span {
	var removed, added []string
	for i := start; i < end; i++ {
		text := f.lineText(hunk, i)
		if len(text) > maxWordLine {
			return make([][]diff.Span, end-start)
		}
		if f.Hunks[hunk].Lines[i].Kind == diff.Removed {
			removed = append(removed, text)
		} else {
			added = append(added, text)
		}
	}
	old, new := diff.ChangedWords(removed, added)
	out := append(old, new...)
	if f.hideSpace {
		for i := range out {
			text := f.lineText(hunk, start+i)
			out[i] = slices.DeleteFunc(out[i], func(s diff.Span) bool { return strings.TrimSpace(text[s.From:s.To]) == "" })
		}
	}
	return out
}

// markWords colors the changed parts of a line. area is where the text of the
// row is on the canvas.
func (m *Model) markWords(c *canvas, area rect, r *row, selected bool) {
	t := m.theme
	f := m.doc.files[r.file]
	spans := f.changedWords(int(r.hunk), int(r.line))
	if len(spans) == 0 {
		return
	}
	raw := f.lineText(int(r.hunk), int(r.line))
	shown := clean(raw)
	from, to := min(int(r.from), len(shown)), min(int(r.to), len(shown))
	bg := t.word(f.Hunks[r.hunk].Lines[r.line].Kind, selected)
	for _, s := range spans {
		a, b := max(cleanLen(raw[:s.From]), from), min(cleanLen(raw[:s.To]), to)
		if a >= b {
			continue
		}
		first := area.x + ansi.StringWidth(shown[from:a])
		last := min(first+ansi.StringWidth(shown[a:b]), area.x+area.w)
		for x := first; x < last; x++ {
			p := c.at(x, area.y)
			if p == nil {
				break
			}
			p.bg = bg
			if p.fg == t.faint || p.fg == t.soft {
				// These colors are too weak on this background.
				p.fg = t.text
			}
		}
	}
}
