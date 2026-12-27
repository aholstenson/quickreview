package git

import (
	"cmp"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Branch is a branch that the user can select, or a worktree with a detached
// HEAD.
type Branch struct {
	// Name is the short name. For a detached HEAD it is the short hash.
	Name string
	// Ref is the full name. It is empty for a detached HEAD.
	Ref string
	// Worktree is the folder that has the branch checked out, or empty.
	Worktree string
	// Main is true for the main branch and for its copy on the remote.
	Main bool
	// Default is true for the branch that Load compares with when it gets no
	// base.
	Default bool
	// Used is the last time that the user or an agent worked with the branch.
	Used time.Time
}

// Remote is true for a branch of a remote.
func (b *Branch) Remote() bool { return strings.HasPrefix(b.Ref, "refs/remotes/") }

// Branches returns the local and remote branches, and the worktrees with a
// detached HEAD. The order is not specified.
func (r *Repo) Branches(ctx context.Context) ([]Branch, error) {
	// The folder of a worktree or the reviewed branch can be gone, but the
	// shared folder is always there.
	shared := *r
	shared.Root, shared.ref = r.CommonDir, ""
	out, err := shared.run(ctx, nil, "for-each-ref", "--format=%(refname)%00%(refname:short)%00%(symref)%00%(committerdate:unix)", "refs/heads", "refs/remotes")
	if err != nil {
		return nil, err
	}
	trees, err := shared.worktrees(ctx)
	if err != nil {
		return nil, err
	}
	main, base := "", ""
	if all, err := shared.refs(ctx); err == nil {
		main = all.mainBranch()
		if current, _, err := r.CurrentBranch(ctx); err == nil {
			// Without a main branch, no branch is the default.
			base, _ = r.defaultBase(ctx, all, current)
		}
	}
	visited := checkouts(filepath.Join(r.CommonDir, "logs", "HEAD"))
	var branches []Branch
	for line := range strings.Lines(out) {
		f := strings.Split(strings.TrimSuffix(line, "\n"), "\x00")
		if len(f) != 4 || f[2] != "" {
			continue
		}
		b := Branch{Ref: f[0], Name: f[1]}
		local, isLocal := strings.CutPrefix(b.Ref, "refs/heads/")
		b.Main = main != "" && (isLocal && local == main || b.Ref == "refs/remotes/origin/"+main)
		b.Default = b.Name == base
		sec, _ := strconv.ParseInt(f[3], 10, 64)
		b.Used = time.Unix(sec, 0)
		if isLocal {
			// A new branch can start at an old commit.
			b.use(lastLogTime(filepath.Join(r.CommonDir, "logs", filepath.FromSlash(b.Ref))))
			b.use(visited[local])
		}
		if i := slices.IndexFunc(trees, func(t worktree) bool { return t.ref == b.Ref }); i >= 0 {
			b.Worktree = trees[i].path
			b.use(trees[i].used)
		}
		branches = append(branches, b)
	}
	for _, t := range trees {
		if t.ref == "" {
			branches = append(branches, Branch{Name: t.head[:min(7, len(t.head))], Worktree: t.path, Used: t.used})
		}
	}
	return branches, nil
}

func (b *Branch) use(t time.Time) {
	if t.After(b.Used) {
		b.Used = t
	}
}

// SortForReview puts the branches first that the user most likely wants to
// review: those in a worktree, then the local branches, then the remote
// branches. In each group the last used branch is first, and the main branch is
// last. reviewed has the times of the reviews by branch name.
func SortForReview(branches []Branch, reviewed map[string]time.Time) {
	for i := range branches {
		branches[i].use(reviewed[branches[i].Name])
	}
	sortBranches(branches, func(b *Branch) int {
		group := 0
		switch {
		case b.Worktree != "":
		case !b.Remote():
			group = 2
		default:
			group = 4
		}
		if b.Main {
			group++
		}
		return group
	})
}

// SortForBase puts the branches first that are most likely the start of the
// reviewed branch: the default base, the other main branch, the branches that
// were a base before, those in a worktree, then the other local and remote
// branches. In each group the last used branch is first. chosen has the times
// when the user worked with a base, by its name.
func SortForBase(branches []Branch, chosen map[string]time.Time) {
	for i := range branches {
		branches[i].use(chosen[branches[i].Name])
	}
	sortBranches(branches, func(b *Branch) int {
		switch {
		case b.Default:
			return 0
		case b.Main:
			return 1
		case !chosen[b.Name].IsZero():
			return 2
		case b.Worktree != "":
			return 3
		case !b.Remote():
			return 4
		}
		return 5
	})
}

func sortBranches(branches []Branch, group func(*Branch) int) {
	slices.SortFunc(branches, func(a, b Branch) int {
		return cmp.Or(cmp.Compare(group(&a), group(&b)), b.Used.Compare(a.Used), cmp.Compare(a.Name, b.Name))
	})
}

// worktree is a folder with a checkout of the repository.
type worktree struct {
	path, head string
	// ref is the full name of the branch, or empty for a detached HEAD.
	ref  string
	used time.Time
}

// worktrees returns the worktrees that have files on disk.
func (r *Repo) worktrees(ctx context.Context) ([]worktree, error) {
	out, err := r.run(ctx, nil, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var trees []worktree
	for block := range strings.SplitSeq(strings.TrimSpace(out), "\n\n") {
		var t worktree
		bare := false
		for line := range strings.SplitSeq(block, "\n") {
			key, value, _ := strings.Cut(line, " ")
			switch key {
			case "worktree":
				t.path = value
			case "HEAD":
				t.head = value
			case "branch":
				t.ref = value
			case "bare":
				bare = true
			}
		}
		if info, err := os.Stat(t.path); bare || err != nil || !info.IsDir() {
			continue
		}
		t.used = lastLogTime(filepath.Join(worktreeGitDir(t.path), "logs", "HEAD"))
		trees = append(trees, t)
	}
	return trees, nil
}

// worktreeGitDir returns the git folder of a worktree. In a linked worktree,
// .git is a file with the path of the folder.
func worktreeGitDir(root string) string {
	dir := filepath.Join(root, ".git")
	data, err := os.ReadFile(dir)
	if err != nil {
		return dir
	}
	target := strings.TrimSpace(strings.TrimPrefix(string(data), "gitdir: "))
	if !filepath.IsAbs(target) {
		target = filepath.Join(root, target)
	}
	return target
}

// maxLog is the number of bytes to read from the end of a reflog.
const maxLog = 256 << 10

// logEntry is one line of a reflog.
type logEntry struct {
	time    time.Time
	message string
}

// readLog returns the last entries of a reflog, the oldest first. A repository
// can have no reflogs, or keep them in a different format. The result is then
// empty.
func readLog(path string, limit int64) []logEntry {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > limit {
		if _, err := f.Seek(-limit, io.SeekEnd); err != nil {
			return nil
		}
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil
	}
	var entries []logEntry
	for line := range strings.Lines(string(data)) {
		// The line ends with the time, the time zone, a tab and the message.
		who, message, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		fields := strings.Fields(who)
		if len(fields) < 4 {
			continue
		}
		sec, err := strconv.ParseInt(fields[len(fields)-2], 10, 64)
		if err != nil {
			continue
		}
		entries = append(entries, logEntry{time.Unix(sec, 0), message})
	}
	return entries
}

// lastLogTime returns the time of the last change in a reflog.
func lastLogTime(path string) time.Time {
	if entries := readLog(path, 4<<10); len(entries) > 0 {
		return entries[len(entries)-1].time
	}
	return time.Time{}
}

// checkouts returns the last time that each branch was checked out, from the
// reflog of HEAD.
func checkouts(path string) map[string]time.Time {
	last := map[string]time.Time{}
	for _, e := range readLog(path, maxLog) {
		move, ok := strings.CutPrefix(e.message, "checkout: moving from ")
		if !ok {
			continue
		}
		if from, to, ok := strings.Cut(move, " to "); ok {
			last[from], last[to] = e.time, e.time
		}
	}
	return last
}
