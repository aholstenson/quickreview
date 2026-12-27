package review

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Data is the saved review of one branch.
type Data struct {
	Version  int       `json:"version"`
	Branch   string    `json:"branch"`
	Base     string    `json:"base,omitempty"`
	Comments []Comment `json:"comments"`
	// Viewed has the fingerprints of the file changes that the user marked as
	// viewed.
	Viewed []string `json:"viewed,omitempty"`
	// Reviewed has the files from the time when the user copied the review. It
	// is nil before the first time.
	Reviewed *Reviewed `json:"reviewed,omitempty"`
}

// Reviewed identifies the files that the user reviewed. The hashes are the
// values of a git.Point.
type Reviewed struct {
	Tree      string    `json:"tree"`
	MergeBase string    `json:"mergeBase"`
	Head      string    `json:"head"`
	Time      time.Time `json:"time"`
}

const dataVersion = 1

// Store saves the review of one branch in the git folder.
type Store struct {
	path string
	// raw is the content of the file for Data.
	raw  []byte
	Data Data
}

// OpenStore reads the review of a branch. gitDir is the git folder that all
// worktrees share.
func OpenStore(gitDir, branch string, detached bool) (*Store, error) {
	kind := "branch"
	if detached {
		kind = "commit"
	}
	s := &Store{path: filepath.Join(gitDir, "quickreview", kind+"-"+url.PathEscape(branch)+".json")}
	s.Data.Branch = branch
	return s, s.Reload()
}

// Recent returns the last time that the user worked on the review of each branch,
// and the last time with each base that the user selected.
func Recent(gitDir string) (branches, bases map[string]time.Time) {
	branches, bases = map[string]time.Time{}, map[string]time.Time{}
	dir := filepath.Join(gitDir, "quickreview")
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		if !strings.HasPrefix(f.Name(), "branch-") {
			continue
		}
		info, err := f.Info()
		if err != nil {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			continue
		}
		var d struct{ Branch, Base string }
		if json.Unmarshal(raw, &d) != nil {
			// The times only sort the lists. OpenStore reports the error.
			continue
		}
		branches[d.Branch] = info.ModTime()
		if d.Base != "" && info.ModTime().After(bases[d.Base]) {
			bases[d.Base] = info.ModTime()
		}
	}
	return branches, bases
}

// Name returns a name that identifies the review. It is valid as a file name and
// in the name of a git reference.
func (s *Store) Name() string { return strings.TrimSuffix(filepath.Base(s.path), ".json") }

// Reload reads the saved review again.
func (s *Store) Reload() error {
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		s.raw = nil
		return nil
	}
	if err != nil {
		return err
	}
	var d Data
	if err := json.Unmarshal(raw, &d); err != nil {
		return fmt.Errorf("cannot read the saved review %s: %w", s.path, err)
	}
	if d.Version > dataVersion {
		return fmt.Errorf("a newer version of quickreview wrote %s", s.path)
	}
	d.Branch = s.Data.Branch
	s.Data, s.raw = d, raw
	return nil
}

// Unchanged returns a function that is true when the file on disk is the same
// as Data now. The function can run at the same time as other methods.
func (s *Store) Unchanged() func() bool {
	path, want := s.path, s.raw
	return func() bool {
		raw, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return want == nil
		}
		return err == nil && bytes.Equal(raw, want)
	}
}

// Update reads the file again, applies the change and saves the result. This
// keeps the comments of a second quickreview on the same branch.
func (s *Store) Update(change func(*Data)) error {
	if err := s.Reload(); err != nil {
		return err
	}
	change(&s.Data)
	slices.SortStableFunc(s.Data.Comments, func(a, b Comment) int { return Less(&a, &b) })
	s.Data.Version = dataVersion
	raw, err := json.MarshalIndent(&s.Data, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	raw = append(raw, '\n')
	_, err = tmp.Write(raw)
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return err
	}
	s.raw = raw
	return nil
}

// Get returns the comment with an ID, or nil.
func (d *Data) Get(id string) *Comment {
	for i := range d.Comments {
		if d.Comments[i].ID == id {
			return &d.Comments[i]
		}
	}
	return nil
}

// Put adds a comment, or replaces the comment with the same ID.
func (d *Data) Put(c Comment) {
	if old := d.Get(c.ID); old != nil {
		*old = c
		return
	}
	d.Comments = append(d.Comments, c)
}

// Delete removes the comment with an ID.
func (d *Data) Delete(id string) {
	d.Comments = slices.DeleteFunc(d.Comments, func(c Comment) bool { return c.ID == id })
}

// Open returns the number of comments that are not resolved.
func (d *Data) Open() int { return len(d.ToCopy(true)) }

// Unsent returns the number of open comments that are new or edited after the
// last copy.
func (d *Data) Unsent() int { return len(d.ToCopy(false)) }

// ToCopy returns the open comments. Sent comments are included only when all
// is true.
func (d *Data) ToCopy(all bool) []Comment {
	var out []Comment
	for _, c := range d.Comments {
		if !c.Resolved && (all || !c.IsSent()) {
			out = append(out, c)
		}
	}
	return out
}

// MarkSent records that the user copied these comments. A comment that changed
// after the copy stays unsent, because the copied text is not its current text.
func (d *Data) MarkSent(copied []Comment) {
	for _, c := range copied {
		if now := d.Get(c.ID); now != nil {
			now.Sent = &c.Body
		}
	}
}
