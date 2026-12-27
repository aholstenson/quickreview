package review

import (
	"fmt"
	"slices"
	"strings"

	"github.com/aholstenson/quickreview/internal/diff"
)

// Document is a review as Markdown.
type Document struct {
	Text  string
	Count int
	// Lines has the line index in Text where each comment starts, by ID.
	Lines map[string]int
}

// Options has the data that is not in the comments.
type Options struct {
	// Files is the diff from the merge base to the working tree.
	Files []diff.File
	// Language returns the name for a code block, for example "go".
	Language func(path string) string
	// ShortHash makes a commit hash shorter.
	ShortHash func(hash string) string
}

// Markdown writes the open comments. Resolved comments are not included.
//
// The text is for a reader that has the files. It contains code only when the
// reader cannot find this code in the working tree.
func Markdown(comments []Comment, o Options) Document {
	open := slices.DeleteFunc(slices.Clone(comments), func(c Comment) bool { return c.Resolved })
	slices.SortStableFunc(open, func(a, b Comment) int { return Less(&a, &b) })
	d := Document{Count: len(open), Lines: map[string]int{}}
	var b builder
	for i := range open {
		c := &open[i]
		d.Lines[c.ID] = b.lines
		text := strings.TrimSpace(c.Body)
		if c.IsFlag() {
			text = "Check this."
		}
		if where := location(c, o); where != "" {
			separator := " "
			if startsBlock(text) {
				separator = "\n\n"
			}
			text = where + ":" + separator + text
		}
		if c.OnLines() && (c.Outdated || c.Commit != "" || c.hasRemoved()) {
			text += "\n" + codeBlock(c, o)
		}
		b.block(text)
	}
	d.Text = b.String()
	return d
}

// location describes the place of a comment, for example "At `a.go` around
// lines 6-12". It is empty for the whole review.
func location(c *Comment, o Options) string {
	if c.OnReview() {
		return ""
	}
	if !c.OnLines() {
		return "In " + code(c.Path)
	}
	start, end := c.Start, c.End
	if c.Side == Old && c.Commit == "" && !c.Outdated {
		start = c.removedAt(o.Files)
		end = start
	}
	s := "At " + code(c.Path)
	switch {
	case start == 0:
	case start == end:
		s += fmt.Sprintf(" around line %d", start)
	default:
		s += fmt.Sprintf(" around lines %d-%d", start, end)
	}
	if c.Commit != "" {
		s += ", in commit " + o.ShortHash(c.Commit)
	}
	if c.Side == Old {
		s += ", on removed code"
	}
	if c.Outdated && !c.Unanchored {
		s += ", on code that changed after this comment"
	}
	return s
}

// removedAt returns the line of the new file where removed code was, or 0 when
// the file does not exist now.
func (c *Comment) removedAt(files []diff.File) int {
	for i := range files {
		f := &files[i]
		if f.Path != c.Path {
			continue
		}
		if f.Status == diff.StatusDeleted {
			return 0
		}
		for _, h := range f.Hunks {
			next := max(h.NewStart, 1)
			for _, l := range h.Lines {
				if l.New > 0 {
					next = int(l.New) + 1
				}
				if l.Kind == diff.Removed && int(l.Old) == c.Start {
					return next
				}
			}
		}
	}
	return c.Start
}

// startsBlock is true for text that must be at the start of a line, for example
// a list or a code block.
func startsBlock(s string) bool {
	for _, mark := range []string{"```", "~~~", "- ", "* ", "+ ", "> ", "#", "|", "1. ", "1) "} {
		if strings.HasPrefix(s, mark) {
			return true
		}
	}
	return false
}

// codeBlock writes the code as a diff when it contains removed lines.
func codeBlock(c *Comment, o Options) string {
	lang := "diff"
	if !c.hasRemoved() {
		lang = ""
		if o.Language != nil {
			lang = o.Language(c.Path)
		}
	}
	text := strings.Join(c.ExcerptText(), "\n")
	fence := strings.Repeat("`", max(3, longestRun(text)+1))
	return fmt.Sprintf("%s%s\n%s\n%s", fence, lang, text, fence)
}

func (c *Comment) hasRemoved() bool {
	return slices.ContainsFunc(c.Excerpt, func(l ExcerptLine) bool { return l.Kind == string(diff.Removed) })
}

// ExcerptText returns the code of the comment without the common indent. When it
// contains removed lines, each line starts with its diff sign.
func (c *Comment) ExcerptText() []string {
	lines := make([]string, len(c.Excerpt))
	for i, l := range c.Excerpt {
		lines[i] = trimCR(l.Text)
	}
	lines = dedent(lines)
	if !c.hasRemoved() {
		return lines
	}
	for i, l := range c.Excerpt {
		lines[i] = l.Kind + lines[i]
	}
	return lines
}

// dedent removes the indent that all lines have.
func dedent(lines []string) []string {
	prefix, first := "", true
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		indent := l[:len(l)-len(strings.TrimLeft(l, " \t"))]
		if first {
			prefix, first = indent, false
			continue
		}
		for !strings.HasPrefix(indent, prefix) {
			prefix = prefix[:len(prefix)-1]
		}
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.TrimPrefix(l, prefix)
	}
	return out
}

// code writes a name as inline code. A name can contain backticks.
func code(s string) string {
	s = strings.NewReplacer("\n", " ", "\r", " ").Replace(s)
	n := longestRun(s)
	if n == 0 {
		return "`" + s + "`"
	}
	fence := strings.Repeat("`", n+1)
	return fence + " " + s + " " + fence
}

func longestRun(s string) int {
	best, n := 0, 0
	for _, r := range s {
		if r != '`' {
			n = 0
			continue
		}
		n++
		best = max(best, n)
	}
	return best
}

type builder struct {
	strings.Builder
	lines int
}

// block writes a paragraph with an empty line before it. After the call, lines
// is the index of the line where the next block starts.
func (b *builder) block(s string) {
	if b.Len() > 0 {
		b.WriteString("\n")
	}
	b.WriteString(s)
	b.WriteString("\n")
	b.lines += strings.Count(s, "\n") + 2
}
