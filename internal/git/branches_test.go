package git

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func (f *fixture) branches() []Branch {
	f.t.Helper()
	b, err := f.open().Branches(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	return b
}

func branchNames(branches []Branch) []string {
	var names []string
	for _, b := range branches {
		names = append(names, b.Name)
	}
	return names
}

func TestBranchesHaveWorktrees(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("a.txt", "one\n")
	f.commit("Start")
	head := f.git("rev-parse", "HEAD")
	f.git("update-ref", "refs/remotes/origin/main", "HEAD")
	f.git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	trees := t.TempDir()
	f.git("worktree", "add", "-q", "-b", "agent", filepath.Join(trees, "agent"))
	f.git("worktree", "add", "-q", "--detach", filepath.Join(trees, "detached"))
	f.git("worktree", "add", "-q", "-b", "gone", filepath.Join(trees, "gone"))
	if err := os.RemoveAll(filepath.Join(trees, "gone")); err != nil {
		t.Fatal(err)
	}
	got := map[string]Branch{}
	for _, b := range f.branches() {
		got[b.Name] = b
	}
	if len(got) != 5 {
		t.Fatalf("got %+v", got)
	}
	for name, folder := range map[string]string{"agent": "agent", head[:7]: "detached", "gone": "", "origin/main": ""} {
		want := folder
		if b, ok := got[name]; !ok || b.Worktree != "" && filepath.Base(b.Worktree) != want || (b.Worktree == "") != (want == "") {
			t.Errorf("%s: got %+v, want the folder %q", name, b, want)
		}
	}
	if !got["main"].Main || !got["origin/main"].Main || got["agent"].Main {
		t.Errorf("got the wrong main branches: %+v", got)
	}
	if got["main"].Default || !got["origin/main"].Default {
		t.Errorf("got the wrong default: %+v", got)
	}
}

func TestBranchUse(t *testing.T) {
	t.Setenv("GIT_COMMITTER_DATE", "2001-01-01T00:00:00Z")
	f := newFixture(t)
	f.write("a.txt", "one\n")
	f.commit("Start")
	at := func(date string, args ...string) {
		t.Setenv("GIT_COMMITTER_DATE", date)
		f.git(args...)
	}
	at("2002-01-01T00:00:00Z", "branch", "visited")
	at("2003-01-01T00:00:00Z", "branch", "created")
	at("2004-01-01T00:00:00Z", "checkout", "-q", "visited")
	at("2005-01-01T00:00:00Z", "checkout", "-q", "main")
	years := map[string]int{}
	for _, b := range f.branches() {
		years[b.Name] = b.Used.UTC().Year()
	}
	if years["visited"] != 2005 || years["created"] != 2003 {
		t.Errorf("got the years %v", years)
	}
}

func TestSortBranches(t *testing.T) {
	t.Parallel()
	at := func(n int64) time.Time { return time.Unix(n, 0) }
	local := func(name string, used int64) Branch {
		return Branch{Name: name, Ref: "refs/heads/" + name, Used: at(used)}
	}
	main, originMain := local("main", 90), Branch{Name: "origin/main", Ref: "refs/remotes/origin/main", Main: true, Default: true, Used: at(95)}
	main.Main, main.Worktree = true, "/repo"
	treeOld, treeNew := local("tree-old", 10), local("tree-new", 20)
	treeOld.Worktree, treeNew.Worktree = "/a", "/b"
	remote := Branch{Name: "origin/topic", Ref: "refs/remotes/origin/topic", Used: at(99)}
	all := []Branch{remote, local("old", 1), originMain, local("new", 50), treeOld, main, treeNew}

	SortForReview(all, map[string]time.Time{"old": at(60)})
	if got, want := branchNames(all), []string{"tree-new", "tree-old", "main", "old", "new", "origin/topic", "origin/main"}; !slices.Equal(got, want) {
		t.Errorf("review: got %v, want %v", got, want)
	}
	SortForBase(all, map[string]time.Time{"new": at(70)})
	if got, want := branchNames(all), []string{"origin/main", "main", "new", "tree-new", "tree-old", "old", "origin/topic"}; !slices.Equal(got, want) {
		t.Errorf("base: got %v, want %v", got, want)
	}
}
