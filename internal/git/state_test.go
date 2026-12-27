package git

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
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
