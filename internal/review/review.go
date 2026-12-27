// Package review holds the comments of a review, keeps them on the correct
// lines when the code changes, and writes them as Markdown.
package review

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aholstenson/quickreview/internal/diff"
)

// Side selects the version of the file that the line numbers refer to.
type Side string

const (
	// New is the version after the change.
	New Side = "new"
	// Old is the version before the change. Only comments on removed lines use
	// it.
	Old Side = "old"
)

// contextLines is the number of lines before and after a comment that help to
// find its position again.
const contextLines = 3

// ExcerptLine is one line of the code that a comment is about.
type ExcerptLine struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// Comment is a remark on the review, a file or some lines. A comment on lines
// with no body is a flag.
type Comment struct {
	ID   string `json:"id"`
	Body string `json:"body,omitempty"`
	// Path is empty for a comment on the whole review.
	Path string `json:"path,omitempty"`
	// Commit is set when the lines exist only in this commit, and not in the
	// working tree.
	Commit string `json:"commit,omitempty"`
	Side   Side   `json:"side,omitempty"`
	// Start and End are line numbers. They are 0 for a comment on a file.
	Start       int           `json:"start,omitempty"`
	End         int           `json:"end,omitempty"`
	Excerpt     []ExcerptLine `json:"excerpt,omitempty"`
	Before      []string      `json:"before,omitempty"`
	After       []string      `json:"after,omitempty"`
	Uncommitted bool          `json:"uncommitted,omitempty"`
	Resolved    bool          `json:"resolved,omitempty"`
	// Outdated is true when the lines changed after the comment was written.
	Outdated bool `json:"outdated,omitempty"`
	// Unanchored is true for removed lines that are not in the merge base. They
	// were only in the files of the last review, and the comment is outdated
	// from the start.
	Unanchored bool      `json:"unanchored,omitempty"`
	Created    time.Time `json:"created"`
	// Sent is the body at the time of the last copy. It is nil for a comment
	// that was not copied.
	Sent *string `json:"sent,omitempty"`
}

// NewID returns a random comment ID.
func NewID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// OnReview is true for a comment on the whole review.
func (c *Comment) OnReview() bool { return c.Path == "" }

// OnLines is true for a comment on one or more lines.
func (c *Comment) OnLines() bool { return c.Path != "" && c.Start > 0 }

// IsFlag is true for a mark without text.
func (c *Comment) IsFlag() bool { return c.OnLines() && strings.TrimSpace(c.Body) == "" }

// IsSent is true when the user copied the comment with its current text.
func (c *Comment) IsSent() bool { return c.Sent != nil && *c.Sent == c.Body }

// Range returns the line numbers as text, for example "12" or "12–14".
func (c *Comment) Range() string {
	if c.Start == c.End {
		return fmt.Sprint(c.Start)
	}
	return fmt.Sprintf("%d–%d", c.Start, c.End)
}

// Where returns the position as text, for example "lines 12–14".
func (c *Comment) Where() string {
	switch {
	case c.OnReview():
		return "whole review"
	case !c.OnLines():
		return "whole file"
	}
	s := "line "
	if c.Start != c.End {
		s = "lines "
	}
	if c.Side == Old {
		s = "removed " + s
	}
	return s + c.Range()
}

// matchText returns the lines that must be in the file on the side of the
// comment.
func (c *Comment) matchText() []string {
	var out []string
	for _, l := range c.Excerpt {
		if c.Side == Old || l.Kind != string(diff.Removed) {
			out = append(out, l.Text)
		}
	}
	return out
}

// OnDiffLines makes a comment on the lines from first to last of a hunk.
func OnDiffLines(f *diff.File, hunk, first, last int) Comment {
	lines := f.Hunks[hunk].Lines
	c := Comment{ID: NewID(), Path: f.Path, Side: Old, Created: time.Now()}
	for _, l := range lines[first : last+1] {
		if l.Kind != diff.Removed {
			c.Side = New
		}
	}
	for _, l := range lines[first : last+1] {
		c.Excerpt = append(c.Excerpt, ExcerptLine{string(l.Kind), l.Text})
		c.Uncommitted = c.Uncommitted || l.Uncommitted
		n := lineNo(l, c.Side)
		if n == 0 {
			continue
		}
		if c.Start == 0 {
			c.Start = n
		}
		c.End = n
	}
	for i := first - 1; i >= 0 && len(c.Before) < contextLines; i-- {
		if lineNo(lines[i], c.Side) > 0 {
			c.Before = append(c.Before, lines[i].Text)
		}
	}
	slices.Reverse(c.Before)
	for i := last + 1; i < len(lines) && len(c.After) < contextLines; i++ {
		if lineNo(lines[i], c.Side) > 0 {
			c.After = append(c.After, lines[i].Text)
		}
	}
	return c
}

func lineNo(l diff.Line, side Side) int {
	if side == Old {
		return int(l.Old)
	}
	return int(l.New)
}

// Numbered is a line of a file with its line number.
type Numbered struct {
	No   int
	Text string
}

// SideLines returns the lines of one side that the hunks of a file show.
func SideLines(f *diff.File, side Side) []Numbered {
	var out []Numbered
	for _, h := range f.Hunks {
		for _, l := range h.Lines {
			if n := lineNo(l, side); n > 0 {
				out = append(out, Numbered{n, l.Text})
			}
		}
	}
	return out
}

// Number adds line numbers to the text of a file.
func Number(text string) []Numbered {
	if text == "" {
		return nil
	}
	parts := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	out := make([]Numbered, len(parts))
	for i, p := range parts {
		out[i] = Numbered{i + 1, p}
	}
	return out
}

// Find looks for the code of the comment in lines and returns its first and
// last line number. When the same code is there more than once, it selects the
// place with the most equal lines around it, then the nearest place.
func (c *Comment) Find(lines []Numbered) (start, end int, ok bool) {
	want := c.matchText()
	if len(want) == 0 || len(lines) < len(want) {
		return 0, 0, false
	}
	for _, norm := range []func(string) string{trimCR, strings.TrimSpace} {
		bestScore, bestDist, best := -1, 0, -1
		for i := 0; i+len(want) <= len(lines); i++ {
			if !matchAt(lines, i, want, norm) {
				continue
			}
			score, dist := c.contextScore(lines, i, len(want), norm), abs(lines[i].No-c.Start)
			if score > bestScore || score == bestScore && dist < bestDist {
				bestScore, bestDist, best = score, dist, i
			}
		}
		if best < 0 {
			continue
		}
		// Short lines such as "}" are in most files. They need a second sign
		// that the place is correct.
		if bestScore == 0 && bestDist > 0 && weak(want) {
			continue
		}
		return lines[best].No, lines[best+len(want)-1].No, true
	}
	return 0, 0, false
}

// findGap returns the line number where the lost code of the comment was,
// from the lines around it.
func (c *Comment) findGap(lines []Numbered) (int, bool) {
	best, bestDist := 0, -1
	try := func(want []string, offset int) {
		if len(want) == 0 || weak(want) {
			return
		}
		for i := 0; i+len(want) <= len(lines); i++ {
			if !matchAt(lines, i, want, strings.TrimSpace) {
				continue
			}
			at := lines[i].No + offset
			if d := abs(at - c.Start); bestDist < 0 || d < bestDist {
				best, bestDist = at, d
			}
		}
	}
	try(c.Before, len(c.Before))
	if bestDist < 0 {
		try(c.After, 0)
	}
	return best, bestDist >= 0
}

func matchAt(lines []Numbered, at int, want []string, norm func(string) string) bool {
	for j, w := range want {
		if norm(lines[at+j].Text) != norm(w) || lines[at+j].No != lines[at].No+j {
			return false
		}
	}
	return true
}

func (c *Comment) contextScore(lines []Numbered, at, n int, norm func(string) string) int {
	score := 0
	for i := range c.Before {
		if j := at - 1 - i; j >= 0 && norm(lines[j].Text) == norm(c.Before[len(c.Before)-1-i]) {
			score++
		}
	}
	for i := range c.After {
		if j := at + n + i; j < len(lines) && norm(lines[j].Text) == norm(c.After[i]) {
			score++
		}
	}
	return score
}

func weak(lines []string) bool {
	n := 0
	for _, l := range lines {
		for _, r := range l {
			if r == '_' || r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r > 0x7f {
				n++
			}
		}
	}
	return n < 3
}

func trimCR(s string) string { return strings.TrimSuffix(s, "\r") }

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// Source gives the state of the code to Reanchor.
type Source struct {
	// All is the diff from the merge base to the working tree.
	All []diff.File
	// Commits has the full hash of each commit on the branch.
	Commits map[string]bool
	// Content returns a file in the working tree for New, and in the merge
	// base for Old.
	Content func(side Side, path string) (string, bool)
}

// Reanchor moves each comment to the current position of its code. It returns
// new comments and does not change the input.
func Reanchor(comments []Comment, src Source) []Comment {
	out := slices.Clone(comments)
	for i := range out {
		reanchor(&out[i], src)
	}
	return out
}

func reanchor(c *Comment, src Source) {
	if c.OnReview() {
		return
	}
	if c.Commit != "" {
		c.Outdated = !src.Commits[c.Commit]
		return
	}
	var file *diff.File
	for i := range src.All {
		if f := &src.All[i]; f.Path == c.Path {
			file = f
			break
		}
	}
	if file == nil {
		for i := range src.All {
			if f := &src.All[i]; f.Status == diff.StatusRenamed && f.OldPath == c.Path {
				file, c.Path = f, f.Path
				break
			}
		}
	}
	if !c.OnLines() {
		c.Outdated = file == nil
		return
	}
	path := c.Path
	if c.Side == Old && file != nil {
		path = file.OldPath
	}
	text, _ := src.Content(c.Side, path)
	lines := Number(text)
	start, end, ok := c.Find(lines)
	if ok && c.Side == Old {
		// The comment is about the removal. It is outdated when the line is
		// back.
		ok = file != nil && isRemoved(file, start, end)
	}
	c.Outdated = !ok
	if !ok {
		// Keep the original numbers in the comment. They match the excerpt.
		return
	}
	c.Start, c.End = start, end
	c.Uncommitted = false
	if file == nil {
		return
	}
	for _, h := range file.Hunks {
		for _, l := range h.Lines {
			if n := lineNo(l, c.Side); n >= start && n <= end && l.Uncommitted {
				c.Uncommitted = true
			}
		}
	}
}

func isRemoved(f *diff.File, start, end int) bool {
	for _, h := range f.Hunks {
		for _, l := range h.Lines {
			if l.Kind == diff.Removed && int(l.Old) >= start && int(l.Old) <= end {
				return true
			}
		}
	}
	return false
}

// Place finds the comment in the hunks of a file that is on the screen. It
// returns the first and last line numbers. exact is false when the code is not
// there, and then both numbers are the line before which the code was.
func (c *Comment) Place(f *diff.File) (start, end int, exact bool) {
	return c.PlaceIn(SideLines(f, c.Side))
}

// PlaceIn is the same as Place, for lines that SideLines returned for the side
// of the comment.
func (c *Comment) PlaceIn(lines []Numbered) (start, end int, exact bool) {
	if !c.Outdated {
		if start, end, ok := c.Find(lines); ok {
			return start, end, true
		}
	}
	if at, ok := c.findGap(lines); ok {
		return at, at, false
	}
	return c.Start, c.Start, false
}

// Less sorts comments: the whole review first, then by path and line.
func Less(a, b *Comment) int {
	if n := strings.Compare(a.Path, b.Path); n != 0 {
		return n
	}
	if a.Start != b.Start {
		return a.Start - b.Start
	}
	return a.Created.Compare(b.Created)
}
