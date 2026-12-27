// Package diff holds the model of a unified diff, and a parser for the output
// of git diff.
package diff

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// Kind tells how a line changed.
type Kind byte

const (
	Context Kind = ' '
	Added   Kind = '+'
	Removed Kind = '-'
)

// Status tells how a file changed. The values are the letters that git uses.
type Status byte

const (
	StatusAdded    Status = 'A'
	StatusModified Status = 'M'
	StatusDeleted  Status = 'D'
	StatusRenamed  Status = 'R'
	StatusCopied   Status = 'C'
)

// Line is one line of a hunk. Old is 0 for added lines and New is 0 for
// removed lines.
//
// A large branch has hundreds of thousands of lines. The size and the order of
// the fields keep them small.
type Line struct {
	Text        string
	Old, New    int32
	Kind        Kind
	Uncommitted bool
	// NoNewline is true when the file ends after this line without a newline.
	NoNewline bool
}

// Hunk is one block of changed lines with the context around it.
type Hunk struct {
	OldStart, OldLines int
	NewStart, NewLines int
	// Section is the text after the second @@, usually the function name.
	Section string
	Lines   []Line
}

// Header returns the hunk header without the section.
func (h Hunk) Header() string {
	return fmt.Sprintf("@@ -%d,%d +%d,%d @@", h.OldStart, h.OldLines, h.NewStart, h.NewLines)
}

// File is one changed file.
type File struct {
	Path string
	// OldPath is the path before a rename or a copy. In all other cases it is
	// the same as Path.
	OldPath string
	Status  Status
	Binary  bool
	// OldMode and NewMode are set only when the file mode changed.
	OldMode, NewMode string
	Hunks            []Hunk
	// Uncommitted is true when the working tree changes this file.
	Uncommitted bool
	// Generated is true for a file that a tool writes, for example a lockfile.
	Generated bool
}

// Stats returns the number of added and removed lines, and how many of these
// are not committed.
func (f *File) Stats() (added, removed, uncommitted int) {
	for _, h := range f.Hunks {
		for _, l := range h.Lines {
			switch l.Kind {
			case Added:
				added++
			case Removed:
				removed++
			}
			if l.Uncommitted {
				uncommitted++
			}
		}
	}
	return added, removed, uncommitted
}

// WithoutLines returns the files without their hunks. It copies the paths,
// because they can keep the text of the complete diff in memory.
func WithoutLines(files []File) []File {
	out := make([]File, len(files))
	for i, f := range files {
		f.Path, f.OldPath = strings.Clone(f.Path), strings.Clone(f.OldPath)
		f.Hunks = nil
		out[i] = f
	}
	return out
}

// Fingerprint identifies the change in this file. It stays the same when only
// the line numbers move.
func (f *File) Fingerprint() string {
	h := sha256.New()
	buf := fmt.Appendf(nil, "%q %q %c %t %s %s\n", f.Path, f.OldPath, f.Status, f.Binary, f.OldMode, f.NewMode)
	for _, hunk := range f.Hunks {
		buf = append(buf, "@@\n"...)
		for _, l := range hunk.Lines {
			buf = append(buf, byte(l.Kind))
			buf = append(buf, l.Text...)
			buf = append(buf, '\n')
			if len(buf) >= 1<<15 {
				h.Write(buf)
				buf = buf[:0]
			}
		}
	}
	h.Write(buf)
	return hex.EncodeToString(h.Sum(nil))[:24]
}

// MarkUncommitted sets the uncommitted marks on the files of a diff from the
// base to the working tree. committed is the diff from the base to HEAD, and
// work is the diff from HEAD to the working tree.
//
// An added line is uncommitted when the working tree adds it. A removed line
// is uncommitted when the commits do not remove it.
func MarkUncommitted(all, committed, work []File) {
	added := map[string]map[int]bool{}
	touched := map[string]bool{}
	for i := range work {
		f := &work[i]
		touched[f.Path] = true
		touched[f.OldPath] = true
		added[f.Path] = lineSet(f, Added)
	}
	removed := map[string]map[int]bool{}
	for i := range committed {
		f := &committed[i]
		if f.Status != StatusAdded && f.Status != StatusCopied {
			removed[f.OldPath] = lineSet(f, Removed)
		}
	}
	for i := range all {
		f := &all[i]
		f.Uncommitted = touched[f.Path] || touched[f.OldPath] && f.Status != StatusCopied
		if !f.Uncommitted {
			continue
		}
		for h := range f.Hunks {
			for l := range f.Hunks[h].Lines {
				line := &f.Hunks[h].Lines[l]
				switch line.Kind {
				case Added:
					line.Uncommitted = added[f.Path][int(line.New)]
				case Removed:
					line.Uncommitted = !removed[f.OldPath][int(line.Old)]
				}
			}
		}
	}
}

// MarkAll marks every changed line of the files as uncommitted.
func MarkAll(files []File) {
	for i := range files {
		files[i].Uncommitted = true
		for h := range files[i].Hunks {
			for l := range files[i].Hunks[h].Lines {
				if line := &files[i].Hunks[h].Lines[l]; line.Kind != Context {
					line.Uncommitted = true
				}
			}
		}
	}
}

func lineSet(f *File, kind Kind) map[int]bool {
	set := map[int]bool{}
	for _, h := range f.Hunks {
		for _, l := range h.Lines {
			if l.Kind != kind {
				continue
			}
			if kind == Added {
				set[int(l.New)] = true
			} else {
				set[int(l.Old)] = true
			}
		}
	}
	return set
}
