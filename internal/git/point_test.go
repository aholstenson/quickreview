package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/aholstenson/quickreview/internal/diff"
)

func (f *fixture) open() *Repo {
	f.t.Helper()
	r, err := Open(context.Background(), f.dir)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

// savePoint loads the branch and saves its files.
func (f *fixture) savePoint(base string) Point {
	f.t.Helper()
	p, err := f.open().SavePoint(context.Background(), "branch-topic", f.load(base))
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func (f *fixture) loadSince(base string, p Point) *Snapshot {
	f.t.Helper()
	s, err := f.open().LoadWithOutline(context.Background(), base, p, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	if s.SinceErr != nil {
		f.t.Fatal(s.SinceErr)
	}
	return s
}

// changes writes the changed lines of the files. A star marks the uncommitted
// lines.
func changes(files []diff.File) string {
	out := ""
	for _, f := range files {
		out += fmt.Sprintf("%c %s:", f.Status, f.Path)
		for _, h := range f.Hunks {
			for _, l := range h.Lines {
				if l.Kind == diff.Context {
					continue
				}
				out += fmt.Sprintf(" %c%s", l.Kind, l.Text)
				if l.Uncommitted {
					out += "*"
				}
			}
		}
		out += "\n"
	}
	return out
}

func expect(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got\n%s\nwant\n%s", what, got, want)
	}
}

func newPointFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.write(".gitignore", "*.log\n")
	f.write("a.txt", "a1\na2\n")
	f.write("b.txt", "b1\n")
	f.write("gone.txt", "gone\n")
	f.commit("Start")
	f.git("checkout", "-q", "-b", "topic")
	f.write("a.txt", "a1\na2\na3\n")
	f.commit("Change")
	return f
}

func TestSinceShowsOnlyNewChanges(t *testing.T) {
	t.Parallel()
	f := newPointFixture(t)
	f.write("b.txt", "b1\nb2\n")
	f.write("dir/new [1].txt", "n1\n")
	f.write("staged.txt", "s1\n")
	f.git("add", "staged.txt")
	if err := os.Remove(filepath.Join(f.dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	f.write("skip.log", "log\n")
	status, refs := f.git("status", "--porcelain=v2"), f.git("for-each-ref", "refs/heads")

	p := f.savePoint("main")
	expect(t, "status", f.git("status", "--porcelain=v2"), status)
	expect(t, "branches", f.git("for-each-ref", "refs/heads"), refs)
	expect(t, "saved files", f.git("ls-tree", "-r", "--name-only", p.Tree),
		".gitignore\na.txt\nb.txt\ndir/new [1].txt\nstaged.txt")
	expect(t, "without changes", changes(f.loadSince("main", p).Since), "")

	// A commit of the same content is not a change.
	f.commit("Save the work")
	expect(t, "after a commit", changes(f.loadSince("main", p).Since), "")

	f.write("a.txt", "a1\na2\na4\n")
	f.commit("Fix")
	f.write("dir/new [1].txt", "n1\nn2\n")
	f.write("more.txt", "m1\n")
	s := f.loadSince("main", p)
	want := "M a.txt: -a3 +a4\nA more.txt: +m1*\nM dir/new [1].txt: +n2*\n"
	expect(t, "since", changes(s.Since), want)
	again, err := f.open().SinceDiff(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "second read", changes(again), want)
}

func TestSinceMarksRemovedLines(t *testing.T) {
	t.Parallel()
	f := newPointFixture(t)
	p := f.savePoint("main")
	f.write("a.txt", "a1\na3\n")
	f.commit("Remove a line")
	f.write("a.txt", "a3\n")
	expect(t, "since", changes(f.loadSince("main", p).Since), "M a.txt: -a1* -a2\n")
}

// TestPointStaysAfterCleanup checks that git does not delete the files of a
// point.
func TestPointStaysAfterCleanup(t *testing.T) {
	t.Parallel()
	f := newPointFixture(t)
	f.write("new.txt", "n1\n")
	p := f.savePoint("main")
	f.write("new.txt", "n2\n")
	f.git("gc", "-q", "--prune=now")
	expect(t, "since", changes(f.loadSince("main", p).Since), "M new.txt: -n1* +n2*\n")
}

func TestSavePointRefusesUnseenChanges(t *testing.T) {
	t.Parallel()
	f := newPointFixture(t)
	r, s := f.open(), f.load("main")
	f.git("branch", "other")
	if _, err := r.SavePoint(context.Background(), "x", s); err != nil {
		t.Errorf("a new branch does not change the files: %v", err)
	}
	f.write("b.txt", "unseen\n")
	if _, err := r.SavePoint(context.Background(), "y", s); !errors.Is(err, ErrFilesChanged) {
		t.Errorf("got %v", err)
	}
	expect(t, "references", f.git("for-each-ref", "--format=%(refname)", "refs/quickreview"), "refs/quickreview/x")
}

func TestSinceLeavesOutTheBaseBranch(t *testing.T) {
	t.Parallel()
	f := newPointFixture(t)
	p := f.savePoint("main")
	f.git("checkout", "-q", "main")
	f.write("b.txt", "b1\nfrom main\n")
	f.commit("Change on main")
	f.git("checkout", "-q", "topic")
	f.git("rebase", "-q", "main")
	expect(t, "after a rebase", changes(f.loadSince("main", p).Since), "")

	// A file that is the same as in the base again is still a change.
	f.write("a.txt", "a1\na2\n")
	f.write("new.txt", "n1\n")
	expect(t, "after more work", changes(f.loadSince("main", p).Since), "M a.txt: -a3*\nA new.txt: +n1*\n")
}

func TestSinceWithoutTheSavedFiles(t *testing.T) {
	t.Parallel()
	f := newPointFixture(t)
	p := Point{Tree: "1234567890123456789012345678901234567890", MergeBase: f.git("rev-parse", "main")}
	s, err := f.open().LoadWithOutline(context.Background(), "main", p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.SinceErr == nil || len(s.All) != 1 {
		t.Errorf("got error %v and %d files", s.SinceErr, len(s.All))
	}
}

func TestSinceWithoutCommits(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("a.txt", "a1\n")
	p := f.savePoint("")
	f.write("a.txt", "a1\na2\n")
	expect(t, "since", changes(f.loadSince("", p).Since), "M a.txt: +a2*\n")
}
