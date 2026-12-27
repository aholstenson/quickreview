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

// Options describes the review in the Markdown header.
type Options struct {
	Branch, Base string
	// Uncommitted is true when the branch has uncommitted changes.
	Uncommitted bool
	// Language returns the name for a code block, for example "go".
	Language func(path string) string
	// ShortHash makes a commit hash shorter.
	ShortHash func(hash string) string
}

// Markdown writes the open comments. Resolved comments are not included.
func Markdown(comments []Comment, o Options) Document {
	open := slices.DeleteFunc(slices.Clone(comments), func(c Comment) bool { return c.Resolved })
	slices.SortStableFunc(open, func(a, b Comment) int { return Less(&a, &b) })
	d := Document{Count: len(open), Lines: map[string]int{}}
	var b builder
	b.block("# Review of " + code(o.Branch))
	note := "Compared with " + code(o.Base) + "."
	if o.Uncommitted {
		note += " Uncommitted changes are included."
	}
	b.block(note)
	path := ""
	for i := range open {
		c := &open[i]
		if c.Path != path {
			path = c.Path
			b.block("## " + code(path))
		}
		d.Lines[c.ID] = b.lines
		if c.OnReview() || !c.OnLines() {
			b.block(strings.TrimSpace(c.Body))
			continue
		}
		b.block("### " + heading(c, o))
		if c.Outdated {
			b.block("The code changed after this comment. This was the code:")
		}
		b.block(codeBlock(c, o))
		if c.IsFlag() {
			b.block("Flagged. Check this " + map[bool]string{true: "line.", false: "code."}[c.Start == c.End])
		} else {
			b.block(strings.TrimSpace(c.Body))
		}
	}
	d.Text = b.String()
	return d
}

func heading(c *Comment, o Options) string {
	s := c.Where()
	s = strings.ToUpper(s[:1]) + s[1:]
	var notes []string
	if c.Commit != "" {
		notes = append(notes, "in commit "+o.ShortHash(c.Commit))
	}
	if c.Outdated {
		notes = append(notes, "outdated")
	} else if c.Uncommitted {
		notes = append(notes, "uncommitted")
	}
	if len(notes) > 0 {
		s += " (" + strings.Join(notes, ", ") + ")"
	}
	return s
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

// ExcerptText returns the code of the comment. When it contains removed lines,
// each line starts with its diff sign. In all other cases the common indent is
// removed.
func (c *Comment) ExcerptText() []string {
	lines := make([]string, len(c.Excerpt))
	for i, l := range c.Excerpt {
		lines[i] = trimCR(l.Text)
	}
	if !c.hasRemoved() {
		return dedent(lines)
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
