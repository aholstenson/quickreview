package ui

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"github.com/aholstenson/quickreview/internal/highlight"
)

const tabWidth = 4

// clean replaces tabs with spaces and makes control characters visible. Text
// from a repository can contain codes that change the terminal, or that show
// code in a false order.
func clean(s string) string {
	out, _ := cleanFrom(s, 0)
	return out
}

func cleanFrom(s string, col int) (string, int) {
	plain := true
	for i := range len(s) {
		if s[i] < 0x20 || s[i] > 0x7e {
			plain = false
			break
		}
	}
	if plain {
		return s, col + len(s)
	}
	var b strings.Builder
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		if r >= 0x20 && r < 0x7f {
			// Keep a letter and its accents in one part.
			cluster, w := nextCluster(s)
			b.WriteString(cluster)
			s, col = s[len(cluster):], col+w
			continue
		}
		switch {
		case r == '\t':
			n := tabWidth - col%tabWidth
			b.WriteString(strings.Repeat(" ", n))
			col += n
		case r < 0x20:
			b.WriteRune('␀' + r)
			col++
		case r == 0x7f:
			b.WriteRune('␡')
			col++
		case r == utf8.RuneError || unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029':
			b.WriteRune('�')
			col++
		default:
			cluster, w := nextCluster(s)
			b.WriteString(cluster)
			size, col = len(cluster), col+w
		}
		s = s[size:]
	}
	return b.String(), col
}

// cleanLen returns the length of clean(s), and does not make the text.
func cleanLen(s string) int {
	n := 0
	for i := range len(s) {
		switch c := s[i]; {
		case c >= 0x20 && c < 0x7f:
			n++
		case c == '\t':
			n += tabWidth - n%tabWidth
		default:
			return len(clean(s))
		}
	}
	return n
}

// cleanSpans does the same as clean for a line with colors.
func cleanSpans(spans []highlight.Span) []highlight.Span {
	out := make([]highlight.Span, len(spans))
	col := 0
	for i, s := range spans {
		out[i].Class = s.Class
		out[i].Text, col = cleanFrom(s.Text, col)
	}
	return out
}

// breaks returns the byte offsets where the rows of a long line start. It stops
// after the start of the row with the index limit.
func breaks(s string, width, limit int) []int {
	out := []int{0}
	if len(s) <= width {
		return out
	}
	col := 0
	for i := 0; i < len(s) && len(out) <= limit; {
		cluster, w := nextCluster(s[i:])
		if col+w > width {
			out = append(out, i)
			col = 0
		}
		col += w
		i += len(cluster)
	}
	return out
}

// wrapText breaks text at spaces and returns the lines.
func wrapText(s string, width int) []string {
	var out []string
	for _, p := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		out = append(out, strings.Split(ansi.Wrap(clean(p), max(width, 1), " "), "\n")...)
	}
	return out
}

func truncate(s string, width int) string {
	return ansi.Truncate(s, max(width, 0), "…")
}

// truncateLeft keeps the end of a path, because the file name is there.
func truncateLeft(s string, width int) string {
	if w := ansi.StringWidth(s); w > width {
		return ansi.TruncateLeft(s, w-max(width, 1)+1, "…")
	}
	return s
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func ago(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return plural(int(d.Minutes()), "minute") + " ago"
	case d < 24*time.Hour:
		return plural(int(d.Hours()), "hour") + " ago"
	case d < 30*24*time.Hour:
		return plural(int(d.Hours()/24), "day") + " ago"
	}
	return t.Format("2006-01-02")
}
