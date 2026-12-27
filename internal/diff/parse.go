package diff

import (
	"fmt"
	"strconv"
	"strings"
)

// Parse reads the output of git diff --patch. It expects the a/ and b/ path
// prefixes and no color codes.
func Parse(out string) ([]File, error) {
	p := &parser{rest: out}
	var files []File
	for {
		line, ok := p.peek()
		if !ok {
			return files, nil
		}
		if !strings.HasPrefix(line, "diff --git ") {
			p.next()
			continue
		}
		f, err := p.file()
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
}

type parser struct {
	rest string
	line int
	// lines has the lines of the current hunk. Each hunk gets a copy with the
	// exact size.
	lines []Line
}

func (p *parser) peek() (string, bool) {
	if p.rest == "" {
		return "", false
	}
	line, _, _ := strings.Cut(p.rest, "\n")
	return line, true
}

func (p *parser) next() string {
	line, rest, _ := strings.Cut(p.rest, "\n")
	p.rest = rest
	p.line++
	return line
}

func (p *parser) file() (File, error) {
	header := strings.TrimPrefix(p.next(), "diff --git ")
	f := File{Status: StatusModified}
	f.OldPath, f.Path = headerPaths(header)
	for {
		line, ok := p.peek()
		if !ok || strings.HasPrefix(line, "diff --git ") {
			return f, nil
		}
		if strings.HasPrefix(line, "@@ ") {
			h, err := p.hunk()
			if err != nil {
				return f, err
			}
			f.Hunks = append(f.Hunks, h)
			continue
		}
		p.next()
		key, value := splitHeader(line)
		switch key {
		case "new file mode":
			f.Status = StatusAdded
		case "deleted file mode":
			f.Status = StatusDeleted
		case "old mode":
			f.OldMode = value
		case "new mode":
			f.NewMode = value
		case "rename from":
			f.Status, f.OldPath = StatusRenamed, unquote(value)
		case "copy from":
			f.Status, f.OldPath = StatusCopied, unquote(value)
		case "rename to", "copy to":
			f.Path = unquote(value)
		case "---":
			if path, ok := sidePath(value, "a/"); ok {
				f.OldPath = path
				if f.Status == StatusDeleted {
					f.Path = path
				}
			}
		case "+++":
			if path, ok := sidePath(value, "b/"); ok {
				f.Path = path
				if f.Status == StatusAdded {
					f.OldPath = path
				}
			}
		case "Binary files", "GIT binary patch":
			f.Binary = true
		}
	}
}

var headerKeys = []string{
	"new file mode", "deleted file mode", "old mode", "new mode",
	"rename from", "rename to", "copy from", "copy to",
	"---", "+++", "Binary files", "GIT binary patch",
}

func splitHeader(line string) (key, value string) {
	for _, k := range headerKeys {
		if line == k {
			return k, ""
		}
		if strings.HasPrefix(line, k+" ") {
			return k, line[len(k)+1:]
		}
	}
	return "", ""
}

// headerPaths reads the two paths of a "diff --git" line. The line is
// ambiguous when a path contains spaces, so this is only correct for files
// that keep their path. The other header lines give the paths of renamed files.
func headerPaths(s string) (oldPath, newPath string) {
	if strings.HasPrefix(s, `"`) {
		if end := quotedEnd(s); end > 0 {
			oldPath = strings.TrimPrefix(unquote(s[:end]), "a/")
			newPath = strings.TrimPrefix(unquote(strings.TrimSpace(s[end:])), "b/")
			return oldPath, newPath
		}
	}
	// "a/X b/X": both halves have the same length.
	if n := len(s); n%2 == 1 && s[n/2] == ' ' {
		a, b := strings.TrimPrefix(s[:n/2], "a/"), strings.TrimPrefix(s[n/2+1:], "b/")
		if a == b {
			return a, b
		}
	}
	a, b, _ := strings.Cut(s, " b/")
	return strings.TrimPrefix(a, "a/"), unquote(b)
}

func sidePath(value, prefix string) (string, bool) {
	// git adds a tab after a path that contains spaces.
	value = strings.TrimSuffix(value, "\t")
	if value == "/dev/null" {
		return "", false
	}
	return strings.TrimPrefix(unquote(value), prefix), true
}

// quotedEnd returns the index after the closing quote of a quoted string at
// the start of s, or 0 when there is none.
func quotedEnd(s string) int {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return 0
}

// unquote reads a path that git quoted in the C style. It returns other paths
// without a change.
func unquote(s string) string {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return s
	}
	if v, err := strconv.Unquote(s); err == nil {
		return v
	}
	return s[1 : len(s)-1]
}

func (p *parser) hunk() (Hunk, error) {
	header := p.next()
	h, err := parseHunkHeader(header)
	if err != nil {
		return h, fmt.Errorf("diff line %d: %w", p.line, err)
	}
	oldNo, newNo := h.OldStart, h.NewStart
	oldLeft, newLeft := h.OldLines, h.NewLines
	p.lines = p.lines[:0]
	for oldLeft > 0 || newLeft > 0 {
		if _, ok := p.peek(); !ok {
			return h, fmt.Errorf("diff line %d: hunk ends too early", p.line)
		}
		raw := p.next()
		// Some git settings remove the space from an empty context line.
		kind, text := Context, ""
		if raw != "" {
			kind, text = Kind(raw[0]), raw[1:]
		}
		l := Line{Kind: kind, Text: text}
		switch kind {
		case Context:
			l.Old, l.New = int32(oldNo), int32(newNo)
			oldNo, newNo = oldNo+1, newNo+1
			oldLeft, newLeft = oldLeft-1, newLeft-1
		case Added:
			l.New = int32(newNo)
			newNo, newLeft = newNo+1, newLeft-1
		case Removed:
			l.Old = int32(oldNo)
			oldNo, oldLeft = oldNo+1, oldLeft-1
		case '\\':
			p.markNoNewline()
			continue
		default:
			return h, fmt.Errorf("diff line %d: unknown line type %q", p.line, raw[0])
		}
		p.lines = append(p.lines, l)
	}
	if line, ok := p.peek(); ok && strings.HasPrefix(line, `\`) {
		p.next()
		p.markNoNewline()
	}
	h.Lines = make([]Line, len(p.lines))
	copy(h.Lines, p.lines)
	return h, nil
}

func (p *parser) markNoNewline() {
	if n := len(p.lines); n > 0 {
		p.lines[n-1].NoNewline = true
	}
}

func parseHunkHeader(s string) (Hunk, error) {
	var h Hunk
	body, section, ok := strings.Cut(strings.TrimPrefix(s, "@@ "), " @@")
	oldRange, newRange, ok2 := strings.Cut(body, " ")
	if !ok || !ok2 || !strings.HasPrefix(oldRange, "-") || !strings.HasPrefix(newRange, "+") {
		return h, fmt.Errorf("bad hunk header %q", s)
	}
	var err error
	if h.OldStart, h.OldLines, err = parseRange(oldRange[1:]); err != nil {
		return h, fmt.Errorf("bad hunk header %q", s)
	}
	if h.NewStart, h.NewLines, err = parseRange(newRange[1:]); err != nil {
		return h, fmt.Errorf("bad hunk header %q", s)
	}
	h.Section = strings.TrimSpace(section)
	return h, nil
}

func parseRange(s string) (start, count int, err error) {
	a, b, ok := strings.Cut(s, ",")
	if start, err = strconv.Atoi(a); err != nil {
		return 0, 0, err
	}
	if !ok {
		return start, 1, nil
	}
	count, err = strconv.Atoi(b)
	return start, count, err
}
