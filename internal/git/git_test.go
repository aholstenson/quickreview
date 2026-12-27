package git

import (
	"context"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aholstenson/quickreview/internal/diff"
)

func TestMain(m *testing.M) {
	// The git settings of the user must not change the results.
	os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	os.Exit(m.Run())
}

type fixture struct {
	t   *testing.T
	dir string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t, t.TempDir()}
	f.git("init", "-q", "-b", "main")
	f.git("config", "user.name", "Test")
	f.git("config", "user.email", "test@example.com")
	return f
}

func (f *fixture) git(args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = f.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f *fixture) write(path, text string) {
	f.t.Helper()
	full := filepath.Join(f.dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) commit(msg string) {
	f.git("add", "-A")
	f.git("commit", "-q", "-m", msg)
}

func (f *fixture) load(base string) *Snapshot {
	f.t.Helper()
	r, err := Open(context.Background(), f.dir)
	if err != nil {
		f.t.Fatal(err)
	}
	s, err := r.Load(context.Background(), base)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func TestLoadMarksUncommittedLines(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("a.txt", "one\ntwo\nthree\nfour\nfive\n")
	f.commit("Start")
	f.git("checkout", "-q", "-b", "work")
	f.write("a.txt", "one\nTWO\nthree\nfour\nfive\n")
	f.commit("Change two")
	f.write("a.txt", "one\nTWO\nthree\nfive\nsix\n")
	f.write("dir/new file.txt", "new\n")
	status := f.git("status", "--porcelain")

	s := f.load("")
	if s.Base != "main" || s.Branch != "work" || len(s.Commits) != 1 || s.Commits[0].Subject != "Change two" {
		t.Fatalf("bad snapshot: %+v", s)
	}
	if len(s.All) != 2 || len(s.Committed) != 1 || len(s.Work) != 2 {
		t.Fatalf("got %d, %d and %d files", len(s.All), len(s.Committed), len(s.Work))
	}
	got := map[string]bool{}
	for _, h := range s.All[0].Hunks {
		for _, l := range h.Lines {
			if l.Kind != diff.Context {
				got[string(l.Kind)+l.Text] = l.Uncommitted
			}
		}
	}
	want := map[string]bool{"-two": false, "+TWO": false, "-four": true, "+six": true}
	for k, v := range want {
		if u, ok := got[k]; !ok || u != v {
			t.Errorf("%q: found %v, uncommitted %v, want uncommitted %v", k, ok, u, v)
		}
	}
	if n := s.All[1]; n.Path != "dir/new file.txt" || n.Status != diff.StatusAdded || !n.Uncommitted {
		t.Errorf("bad untracked file: %+v", n)
	}
	if after := f.git("status", "--porcelain"); after != status {
		t.Errorf("the index changed:\n%s\n%s", status, after)
	}
}

func TestLoadUsesMergeBase(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("a.txt", "a\n")
	f.commit("Start")
	f.git("checkout", "-q", "-b", "work")
	f.write("b.txt", "b\n")
	f.commit("Add b")
	f.git("checkout", "-q", "main")
	f.write("c.txt", "c\n")
	f.commit("Add c on main")
	f.git("checkout", "-q", "work")
	s := f.load("main")
	if len(s.All) != 1 || s.All[0].Path != "b.txt" {
		t.Fatalf("the diff must not include changes on main: %+v", s.All)
	}
}

func TestLoadIgnoresDiffSettings(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("a.txt", "a\n")
	f.commit("Start")
	f.git("config", "diff.noprefix", "true")
	f.git("config", "color.ui", "always")
	f.git("config", "diff.external", "false")
	f.write("a.txt", "b\n")
	s := f.load("main")
	if len(s.All) != 1 || s.All[0].Path != "a.txt" || len(s.All[0].Hunks) != 1 {
		t.Fatalf("bad diff: %+v", s.All)
	}
}

func TestLoadWithoutCommits(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("a.txt", "a\n")
	s := f.load("")
	if len(s.All) != 1 || !s.All[0].Uncommitted {
		t.Fatalf("bad snapshot: %+v", s)
	}
}

func TestLoadErrors(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("a.txt", "a\n")
	f.commit("Start")
	r, err := Open(context.Background(), f.dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Load(context.Background(), "nope"); err == nil || !strings.Contains(err.Error(), `"nope"`) {
		t.Errorf("got %v", err)
	}
	f.git("branch", "-m", "main", "other")
	if _, err := r.Load(context.Background(), ""); err != ErrNoBase {
		t.Errorf("got %v, want ErrNoBase", err)
	}
}

func TestCommitDiffOfFirstCommit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("a.txt", "a\n")
	f.commit("Start")
	r, err := Open(context.Background(), f.dir)
	if err != nil {
		t.Fatal(err)
	}
	files, err := r.CommitDiff(context.Background(), Commit{Hash: strings.TrimSpace(f.git("rev-parse", "HEAD"))})
	if err != nil || len(files) != 1 || files[0].Status != diff.StatusAdded {
		t.Fatalf("got %+v, %v", files, err)
	}
}

func TestDefaultBaseOnMainUsesRemote(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("a.txt", "a\n")
	f.commit("Start")
	f.git("update-ref", "refs/remotes/origin/main", "HEAD")
	f.write("a.txt", "b\n")
	f.commit("Not pushed")
	if s := f.load(""); s.Base != "origin/main" || len(s.Commits) != 1 {
		t.Fatalf("base %q with %d commits", s.Base, len(s.Commits))
	}
}

// TestChangeInTheSecondOfTheCommit changes a file in the same second as the
// commit, and without a change of the size.
func TestChangeInTheSecondOfTheCommit(t *testing.T) {
	t.Parallel()
	for _, untracked := range []bool{false, true} {
		f := newFixture(t)
		f.write("a.txt", "one\n")
		if untracked {
			f.write("z.txt", "one\n")
		}
		// Start at the beginning of a second.
		time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
		f.write("a.txt", "two\n")
		f.git("add", "a.txt")
		f.git("commit", "-q", "-m", "Start")
		f.write("a.txt", "six\n")
		time.Sleep(1200 * time.Millisecond)
		s := f.load("main")
		if !slices.ContainsFunc(s.Work, func(w diff.File) bool { return w.Path == "a.txt" }) {
			t.Errorf("untracked files %v: the change is not in the diff", untracked)
		}
	}
}

func TestContents(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("a b.txt", "one\ntwo")
	f.write("dir/empty.txt", "")
	f.write("c.txt", "x missing\n\n")
	f.write("line\nbreak.txt", "odd\n")
	f.commit("Start")
	r, err := Open(context.Background(), f.dir)
	if err != nil {
		t.Fatal(err)
	}
	got := r.Contents(context.Background(), "HEAD", []string{"no such file", "a b.txt", "dir", "dir/empty.txt", "gone", "line\nbreak.txt", "c.txt"})
	want := map[string]string{"a b.txt": "one\ntwo", "dir/empty.txt": "", "line\nbreak.txt": "odd\n", "c.txt": "x missing\n\n"}
	if !maps.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestLoadWithoutUncommittedChanges(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("a.txt", "one\n")
	f.commit("Start")
	f.git("checkout", "-q", "-b", "topic")
	f.write("a.txt", "two\n")
	f.commit("Change")
	f.write("b.txt", "one\n")
	f.commit("Add")
	s := f.load("main")
	if len(s.Work) != 0 || len(s.All) != 2 || len(s.Committed) != 2 {
		t.Fatalf("got %d, %d and %d files", len(s.All), len(s.Committed), len(s.Work))
	}
	for _, file := range s.All {
		if file.Uncommitted {
			t.Errorf("%s is not uncommitted", file.Path)
		}
	}
	if len(s.Commits) != 2 || s.Commits[0].Parent != s.Commits[1].Hash || s.Commits[1].Parent != s.MergeBase {
		t.Errorf("the parents are wrong: %+v", s.Commits)
	}
}

func TestCheckBase(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("a.txt", "one\n")
	f.commit("Start")
	f.git("checkout", "-q", "--orphan", "alone")
	f.commit("Other start")
	ctx := context.Background()
	r, err := Open(ctx, f.dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.CheckBase(ctx, "HEAD"); err != nil {
		t.Error(err)
	}
	for _, base := range []string{"main", "no-such-branch"} {
		if err := r.CheckBase(ctx, base); err == nil {
			t.Errorf("%s cannot be the base", base)
		}
	}
}

func TestDefaultBase(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("a.txt", "one\n")
	f.commit("Start")
	check := func(name, want string) {
		t.Helper()
		if got := f.load("").Base; got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
	check("only main", "main")
	f.git("checkout", "-q", "-b", "a/topic")
	check("on a branch", "main")
	start := strings.TrimSpace(f.git("rev-parse", "HEAD"))
	f.write("a.txt", "two\n")
	f.commit("Next")
	f.git("update-ref", "refs/remotes/origin/main", "HEAD")
	check("the remote is nearer", "origin/main")
	f.git("branch", "-f", "main", "HEAD")
	f.git("update-ref", "refs/remotes/origin/main", start)
	check("the local branch is nearer", "main")
	f.git("update-ref", "refs/remotes/origin/develop", start)
	f.git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/develop")
	check("the remote has a different main branch", "origin/develop")
	f.git("checkout", "-q", "--detach")
	check("detached", "origin/develop")
	if s := f.load("main"); !s.Detached || s.Branch == "" || len(s.Commits) != 0 {
		t.Errorf("got %+v", s)
	}
	f.git("tag", "-a", "-m", "One", "v1", start)
	if s := f.load("v1"); s.MergeBase != start || len(s.Commits) != 1 {
		t.Errorf("tag: got the merge base %s and %d commits", s.MergeBase, len(s.Commits))
	}
}
