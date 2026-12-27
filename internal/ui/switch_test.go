package ui

import (
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/aholstenson/quickreview/internal/git"
	"github.com/aholstenson/quickreview/internal/review"
)

// addWorktree makes a branch with one commit and one uncommitted file in a
// linked worktree.
func (a *app) addWorktree(branch, folder string) *app {
	a.t.Helper()
	tree := &app{t: a.t, dir: filepath.Join(a.t.TempDir(), folder)}
	a.git("worktree", "add", "-q", "-b", branch, tree.dir, "main")
	tree.write("agent.txt", "committed line\n")
	tree.git("add", "-A")
	tree.git("commit", "-q", "-m", "Add the agent file")
	tree.write("draft.txt", "uncommitted line\n")
	return tree
}

func (a *app) switchBranch(text string) {
	a.t.Helper()
	a.keys("B")
	a.typed(text)
	a.keys("enter")
}

func TestSwitchToWorktree(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	tree := a.addWorktree("agent", "agent-tree")
	a.goTo("X-API-Key")
	a.comment("On the first branch")
	a.keys("B")
	a.want("Review", "agent", "worktree agent-tree · ", "main")
	a.keys("enter")
	a.want("agent  compared with  main", "2 files", "committed line", "uncommitted line", "uncommitted shown")
	a.wantNot("On the first branch", "X-API-Key")
	a.goTo("uncommitted line")
	a.comment("On the second branch")

	// The checks for changes look at the new worktree.
	tree.write("draft.txt", "uncommitted line\nmore from the agent\n")
	a.send(tea.FocusMsg{})
	a.want("more from the agent")

	a.click("agent  compared")
	a.typed("rate-limit")
	a.keys("enter")
	a.want("feat/rate-limit  compared with  main", "On the first branch")
	a.wantNot("On the second branch")
	// The text also finds the folder of the worktree.
	a.switchBranch("agent-tree")
	a.want("On the second branch")
}

func TestSwitchToBranchWithoutWorktree(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.git("branch", "other", "HEAD~1")
	a.switchBranch("other")
	a.want("other  compared with  main", "not checked out", "per_minute: 120", "1 file")
	a.wantNot("Retry-After", "uncommitted")
	a.keys("o")
	a.want("The branch other is not checked out.")
	a.keys("y")
	a.want("Saved the review", "Since review, no changes")

	// The branch is a different choice when it is checked out later.
	a.git("worktree", "add", "-q", filepath.Join(t.TempDir(), "later"), "other")
	a.switchBranch("other")
	a.want("other  compared with  main", "nothing uncommitted")
}

func TestSwitchKeepsTheBases(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.git("branch", "start", "HEAD~1")
	a.addWorktree("agent", "agent-tree")
	a.opts.Base = "start"
	a.keys("B")
	a.typed("agent")
	a.keys("enter")
	a.want("agent  compared with  main")
	a.switchBranch("rate-limit")
	a.want("feat/rate-limit  compared with  start")
}

func TestSwitchDuringOtherWork(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	tree := a.addWorktree("agent", "agent-tree")
	open := func(dir string) *git.Repo {
		t.Helper()
		repo, err := git.Open(t.Context(), dir)
		if err != nil {
			t.Fatal(err)
		}
		return repo
	}

	// A comment that the user started during the load stays.
	load := a.update(reviewMsg{repo: open(tree.dir)})
	a.goTo("X-API-Key")
	a.keys("c")
	a.run(load)
	a.want("Still on feat/rate-limit", "New comment")
	a.typed("Trim")
	a.keys("enter")

	// The copy ends after the switch.
	seen := reviewState{a.repo, a.store, a.snap}
	comments := a.store.Data.ToCopy(false)
	a.switchBranch("agent")
	a.want("agent  compared with")
	a.send(copiedMsg{comments: comments, direct: true, seen: seen})
	a.want("Copied 1 comment")
	store, err := review.OpenStore(a.repo.CommonDir, "feat/rate-limit", false)
	if err != nil {
		t.Fatal(err)
	}
	if store.Data.Unsent() != 0 || store.Data.Reviewed == nil {
		t.Errorf("the review of the first branch is not saved: %+v", store.Data)
	}
	if a.store.Data.Reviewed != nil {
		t.Error("the review is on the wrong branch")
	}

	// Only the last selected branch shows.
	first := a.update(reviewMsg{repo: open(a.dir)})
	a.git("branch", "last", "main")
	a.send(reviewMsg{repo: a.repo.WithBranch("refs/heads/last")})
	a.run(first)
	a.want("last  compared with  main")
}

func TestSwitchAfterWorktreeIsGone(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	tree := a.addWorktree("agent", "agent-tree")
	a.git("branch", "other", "HEAD~1")
	a.switchBranch("agent")
	a.git("worktree", "remove", "--force", tree.dir)
	a.switchBranch("other")
	a.want("other  compared with  main", "per_minute: 120")
}

func TestSwitchError(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.git("branch", "short-lived")
	a.keys("B")
	a.git("branch", "-D", "short-lived")
	a.typed("short")
	a.keys("enter")
	a.want("Error", "feat/rate-limit  compared with  main", "Retry-After")
	a.keys("B")
	a.typed("no-such-name")
	a.want("No branch or worktree has this name.")
	a.keys("enter", "esc")
	a.want("feat/rate-limit  compared with  main")
}
