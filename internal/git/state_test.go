package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aholstenson/quickreview/internal/diff"
)

func TestStateFindsEveryChange(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("a.txt", "one\n")
	f.write("b.txt", "one\n")
	f.write("c.txt", "one\n")
	f.write("old name.txt", "one\n")
	f.commit("Start")
	f.git("checkout", "-q", "-b", "topic")
	f.write("b.txt", "two\n")
	f.commit("Change")
	f.write("a.txt", "two\n")
	f.write("new file.txt", "one\n")
	ctx := context.Background()
	r, err := Open(ctx, f.dir)
	if err != nil {
		t.Fatal(err)
	}
	// Nothing is settled directly after a change.
	if s := r.State(ctx, "main"); r.State(ctx, "main").SameAs(s) {
		t.Error("a state with new files must not be settled")
	}
	time.Sleep(settleTime + 200*time.Millisecond)
	settled := r.State(ctx, "main")
	if !r.State(ctx, "main").SameAs(settled) {
		t.Fatal("the state must stay the same without a change")
	}
	if r.State(ctx, "topic").SameAs(settled) {
		t.Error("a different base must change the state")
	}
	hour := time.Now().Add(-time.Hour)
	for _, step := range []struct {
		name string
		do   func()
	}{
		{"second change with the same size", func() { f.write("a.txt", "six\n") }},
		{"change of an untracked file", func() { f.write("new file.txt", "six\n") }},
		{"change with an old time", func() {
			f.write("new file.txt", "ten\n")
			if err := os.Chtimes(filepath.Join(f.dir, "new file.txt"), hour, hour); err != nil {
				t.Fatal(err)
			}
		}},
		{"new untracked file", func() { f.write("dir/x.txt", "one\n") }},
		{"first change of a file", func() { f.write("c.txt", "six\n") }},
		{"mode", func() {
			if err := os.Chmod(filepath.Join(f.dir, "b.txt"), 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		{"deleted file", func() { os.Remove(filepath.Join(f.dir, "old name.txt")) }},
		{"deleted untracked file", func() { os.Remove(filepath.Join(f.dir, "new file.txt")) }},
		{"commit", func() { f.commit("More") }},
		{"moved base", func() { f.git("branch", "-f", "main", "topic~1") }},
		{"new remote branch", func() { f.git("update-ref", "refs/remotes/origin/main", "HEAD") }},
		{"other branch at the same commit", func() { f.git("checkout", "-q", "-b", "other") }},
	} {
		before := r.State(ctx, "main")
		before.settled = true
		step.do()
		if r.State(ctx, "main").SameAs(before) {
			t.Errorf("%s: the state did not change", step.name)
		}
	}
}

// TestLoadHasItsState compares the state of a load with a later state.
func TestLoadHasItsState(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("a.txt", "one\n")
	f.commit("Start")
	f.git("checkout", "-q", "-b", "topic")
	f.write("a.txt", "two\n")
	f.write("new file.txt", "one\n")
	time.Sleep(settleTime + 200*time.Millisecond)
	ctx := context.Background()
	r, err := Open(ctx, f.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, base := range []string{"", "topic"} {
		s, err := r.Load(ctx, base)
		if err != nil {
			t.Fatal(err)
		}
		if !r.State(ctx, s.Base).SameAs(s.State) {
			t.Errorf("base %q: the state is different without a change", base)
		}
		if len(s.Work) != 2 {
			t.Errorf("base %q: got %d uncommitted files", base, len(s.Work))
		}
	}
	if (State{}).Looks(State{}) {
		t.Error("two states that are not known must not look the same")
	}
}

func TestLoadWithoutCommitsHasItsState(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("a.txt", "one\n")
	time.Sleep(settleTime + 200*time.Millisecond)
	s := f.load("")
	r, err := Open(context.Background(), f.dir)
	if err != nil {
		t.Fatal(err)
	}
	if !r.State(context.Background(), s.Base).SameAs(s.State) {
		t.Error("the state is different without a change")
	}
}

// TestOutlineHasTheSameFiles compares the outline with the complete snapshot,
// because the lists must not move when the lines arrive.
func TestOutlineHasTheSameFiles(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	long := strings.Repeat("a line of text\n", 30)
	f.write("dir/move me.txt", long)
	f.write("gone.txt", "gone\n")
	f.write("mode.sh", "one\n")
	f.write("change.txt", "one\n")
	f.write("link", "one\n")
	f.commit("Start")
	f.git("checkout", "-q", "-b", "topic")
	f.git("mv", "dir/move me.txt", "dir/ä moved.txt")
	f.git("rm", "-q", "gone.txt")
	f.write("change.txt", "two\n")
	f.commit("Change")
	f.write("change.txt", "three\n")
	f.write("new/a b.txt", "one\n")
	f.write("empty.txt", "")
	if err := os.Chmod(filepath.Join(f.dir, "mode.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	r, err := Open(ctx, f.dir)
	if err != nil {
		t.Fatal(err)
	}
	full, err := r.Load(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	var last *Snapshot
	r.outline(ctx, Snapshot{MergeBase: full.MergeBase, Head: full.Head, Commits: full.Commits},
		func() workTree { return r.workTree(ctx) }, func(s *Snapshot) { last = s })
	if last == nil || last.Detail != DetailFiles {
		t.Fatalf("got %+v", last)
	}
	list := func(files []diff.File) string {
		out := ""
		for _, f := range files {
			out += fmt.Sprintf("%c %s < %s %v\n", f.Status, f.Path, f.OldPath, f.Uncommitted)
		}
		return out
	}
	if got, want := list(last.All), list(full.All); got != want {
		t.Errorf("all files: got\n%swant\n%s", got, want)
	}
	if len(last.Work) != len(full.Work) || len(full.All) != 6 {
		t.Errorf("got %d and %d uncommitted files, and %d files", len(last.Work), len(full.Work), len(full.All))
	}
}
