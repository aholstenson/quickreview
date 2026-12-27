// Package git reads branches, commits and diffs with the git command.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aholstenson/quickreview/internal/diff"
)

// WorkTree is the revision name for the files on disk.
const WorkTree = ""

// Repo is a git repository with a working tree.
type Repo struct {
	// Root is the top folder of the working tree.
	Root string
	// CommonDir is the git folder that all worktrees share.
	CommonDir string
	gitDir    string
	emptyTree string
	// slots limits the number of git commands that run at the same time.
	slots chan struct{}
}

const maxCommands = 8

// Commit is one commit on the branch.
type Commit struct {
	Hash, Short string
	Author      string
	Time        time.Time
	Subject     string
	Body        string
}

// Snapshot is the state of the branch compared with a base.
type Snapshot struct {
	// Branch is the current branch, or the short hash of a detached HEAD.
	Branch   string
	Detached bool
	// Base is the name that the user or the default selected.
	Base string
	// MergeBase is the commit where the branch started.
	MergeBase string
	Head      string
	Commits   []Commit
	// All is the diff from the merge base to the working tree.
	All []diff.File
	// Committed is the diff from the merge base to HEAD.
	Committed []diff.File
	// Work is the diff from HEAD to the working tree, with untracked files.
	Work []diff.File
}

// Open finds the repository that contains dir.
func Open(ctx context.Context, dir string) (*Repo, error) {
	r := &Repo{Root: dir, slots: make(chan struct{}, maxCommands)}
	out, err := r.run(ctx, nil, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir", "--absolute-git-dir")
	if err != nil {
		return nil, err
	}
	parts := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(parts) != 3 {
		return nil, fmt.Errorf("cannot read the repository folders from %q", out)
	}
	r.Root, r.CommonDir, r.gitDir = parts[0], parts[1], parts[2]
	// The hash of the empty tree depends on the hash type of the repository.
	out, err = r.run(ctx, nil, "hash-object", "-t", "tree", "--stdin")
	if err != nil {
		return nil, err
	}
	r.emptyTree = strings.TrimSpace(out)
	return r, nil
}

type command struct {
	env   []string
	stdin io.Reader
}

func (r *Repo) run(ctx context.Context, c *command, args ...string) (string, error) {
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	cmd := exec.CommandContext(ctx, "git", append([]string{
		"-c", "core.quotePath=false",
		"-c", "diff.suppressBlankEmpty=false",
	}, args...)...)
	cmd.Dir = r.Root
	// Optional locks can stop a git command that runs at the same time.
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
	if c != nil {
		cmd.Env = append(cmd.Env, c.env...)
		cmd.Stdin = c.stdin
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", args[0], msg)
	}
	return stdout.String(), nil
}

func (r *Repo) resolve(ctx context.Context, rev string) (string, bool) {
	out, err := r.run(ctx, nil, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	return strings.TrimSpace(out), err == nil
}

// CurrentBranch returns the branch name, or the short hash of a detached HEAD.
func (r *Repo) CurrentBranch(ctx context.Context) (name string, detached bool, err error) {
	if out, err := r.run(ctx, nil, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		return strings.TrimSpace(out), false, nil
	}
	out, err := r.run(ctx, nil, "rev-parse", "--short", "HEAD")
	return strings.TrimSpace(out), true, err
}

// ErrNoBase means that the repository has no branch that looks like the main
// branch.
var ErrNoBase = errors.New("cannot find the main branch, give the branch to compare with: quickreview <branch>")

// DefaultBase finds the main branch. When the local and the remote branch both
// exist, it returns the one that is nearest to HEAD.
func (r *Repo) DefaultBase(ctx context.Context) (string, error) {
	current, _, err := r.CurrentBranch(ctx)
	if err != nil {
		return "", err
	}
	names := []string{"main", "master", "trunk"}
	if out, err := r.run(ctx, nil, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		name := strings.TrimPrefix(strings.TrimSpace(out), "origin/")
		names = append([]string{name}, names...)
	}
	for _, name := range names {
		best, bestCount := "", -1
		for _, ref := range []string{"refs/remotes/origin/" + name, "refs/heads/" + name} {
			if _, ok := r.resolve(ctx, ref); !ok {
				continue
			}
			short := strings.TrimPrefix(strings.TrimPrefix(ref, "refs/remotes/"), "refs/heads/")
			if short == current && best != "" {
				// On the main branch, compare with the remote to show the
				// commits that are not pushed.
				continue
			}
			out, err := r.run(ctx, nil, "rev-list", "--count", ref+"..HEAD")
			if err != nil {
				continue
			}
			n, _ := strconv.Atoi(strings.TrimSpace(out))
			if bestCount < 0 || n < bestCount {
				best, bestCount = short, n
			}
		}
		if best != "" {
			return best, nil
		}
	}
	return "", ErrNoBase
}

// Branches returns the local and remote branches, the newest first.
func (r *Repo) Branches(ctx context.Context) ([]string, error) {
	out, err := r.run(ctx, nil, "for-each-ref", "--sort=-committerdate", "--format=%(refname:short)%00%(symref)", "refs/heads", "refs/remotes")
	if err != nil {
		return nil, err
	}
	var names []string
	for line := range strings.Lines(out) {
		name, symref, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\x00")
		if symref == "" {
			names = append(names, name)
		}
	}
	return names, nil
}

// Load reads the commits and the diffs of the current branch. An empty base
// selects the default base.
func (r *Repo) Load(ctx context.Context, base string) (*Snapshot, error) {
	s := &Snapshot{Base: base}
	head, hasHead := r.resolve(ctx, "HEAD")
	if !hasHead {
		return r.loadUnborn(ctx, s)
	}
	s.Head = head
	var err error
	if s.Branch, s.Detached, err = r.CurrentBranch(ctx); err != nil {
		return nil, err
	}
	if s.Base == "" {
		if s.Base, err = r.DefaultBase(ctx); err != nil {
			return nil, err
		}
	}
	baseHash, ok := r.resolve(ctx, s.Base)
	if !ok {
		return nil, fmt.Errorf("there is no branch or commit with the name %q", s.Base)
	}
	out, err := r.run(ctx, nil, "merge-base", baseHash, head)
	if err != nil {
		return nil, fmt.Errorf("%s and %s have no common commit", s.Branch, s.Base)
	}
	s.MergeBase = strings.TrimSpace(out)
	if s.Commits, err = r.log(ctx, s.MergeBase, head); err != nil {
		return nil, err
	}
	if s.Committed, err = r.diff(ctx, nil, s.MergeBase, head); err != nil {
		return nil, err
	}
	index, cleanup := r.indexWithUntracked(ctx)
	defer cleanup()
	if s.Work, err = r.diff(ctx, index, head); err != nil {
		return nil, err
	}
	if s.All, err = r.diff(ctx, index, s.MergeBase); err != nil {
		return nil, err
	}
	diff.MarkUncommitted(s.All, s.Committed, s.Work)
	diff.MarkAll(s.Work)
	return s, nil
}

// loadUnborn reads a repository that has no commits.
func (r *Repo) loadUnborn(ctx context.Context, s *Snapshot) (*Snapshot, error) {
	out, err := r.run(ctx, nil, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return nil, err
	}
	s.Branch, s.Base = strings.TrimSpace(out), "an empty repository"
	s.MergeBase, s.Head = r.emptyTree, r.emptyTree
	index, cleanup := r.indexWithUntracked(ctx)
	defer cleanup()
	if s.Work, err = r.diff(ctx, index, r.emptyTree); err != nil {
		return nil, err
	}
	if s.All, err = r.diff(ctx, index, r.emptyTree); err != nil {
		return nil, err
	}
	diff.MarkAll(s.Work)
	diff.MarkAll(s.All)
	return s, nil
}

// Parent returns the revision that a commit is compared with.
func (r *Repo) Parent(ctx context.Context, commit string) string {
	if parent, ok := r.resolve(ctx, commit+"^1"); ok {
		return parent
	}
	return r.emptyTree
}

// CommitDiff returns the change that one commit makes to its first parent.
func (r *Repo) CommitDiff(ctx context.Context, commit string) ([]diff.File, error) {
	return r.diff(ctx, nil, r.Parent(ctx, commit), commit)
}

func (r *Repo) diff(ctx context.Context, c *command, revs ...string) ([]diff.File, error) {
	args := []string{
		"diff", "--patch", "--no-color", "--no-ext-diff", "--no-textconv", "--no-relative",
		"--find-renames", "--unified=3", "--inter-hunk-context=0", "--submodule=short",
		"--src-prefix=a/", "--dst-prefix=b/",
	}
	out, err := r.run(ctx, c, append(append(args, revs...), "--")...)
	if err != nil {
		return nil, err
	}
	files, err := diff.Parse(out)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(files, func(i, j int) bool { return lessPath(files[i].Path, files[j].Path) })
	return files, nil
}

// lessPath sorts by folder first, so that all files of a folder are together.
func lessPath(a, b string) bool {
	da, db := filepath.Dir(a), filepath.Dir(b)
	if da != db {
		return da < db
	}
	return a < b
}

// indexWithUntracked makes a copy of the index that also lists the untracked
// files. A diff that uses this copy shows them as added, and the index of the
// user does not change.
func (r *Repo) indexWithUntracked(ctx context.Context) (*command, func()) {
	none := func() {}
	out, err := r.run(ctx, nil, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, none
	}
	var paths []string
	for _, p := range strings.Split(out, "\x00") {
		// A path that ends with a slash is a different repository.
		if p != "" && !strings.HasSuffix(p, "/") {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return nil, none
	}
	dir, err := os.MkdirTemp("", "quickreview-index-")
	if err != nil {
		return nil, none
	}
	cleanup := func() { os.RemoveAll(dir) }
	index := filepath.Join(dir, "index")
	if err := copyIndex(filepath.Join(r.gitDir, "index"), index); err != nil && !errors.Is(err, os.ErrNotExist) {
		cleanup()
		return nil, none
	}
	c := &command{env: []string{"GIT_INDEX_FILE=" + index, "GIT_LITERAL_PATHSPECS=1"}}
	add := &command{env: c.env, stdin: strings.NewReader(strings.Join(paths, "\x00"))}
	if _, err := r.run(ctx, add, "add", "--intent-to-add", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
		cleanup()
		return nil, none
	}
	return c, cleanup
}

// copyIndex keeps the time of the index. git reads the content of a file again
// when the file is not older than the index, because a fast second change can
// have the same time and size.
func copyIndex(from, to string) error {
	info, err := os.Stat(from)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := os.WriteFile(to, data, 0o600); err != nil {
		return err
	}
	return os.Chtimes(to, info.ModTime(), info.ModTime())
}

func (r *Repo) log(ctx context.Context, from, to string) ([]Commit, error) {
	out, err := r.run(ctx, nil, "log", "-z", "--no-color", "--no-show-signature", "--format=%H%x1f%h%x1f%an%x1f%at%x1f%s%x1f%b", from+".."+to, "--")
	if err != nil {
		return nil, err
	}
	var commits []Commit
	for _, rec := range strings.Split(out, "\x00") {
		f := strings.SplitN(rec, "\x1f", 6)
		if len(f) != 6 {
			continue
		}
		sec, _ := strconv.ParseInt(f[3], 10, 64)
		commits = append(commits, Commit{
			Hash: f[0], Short: f[1], Author: f[2], Time: time.Unix(sec, 0),
			Subject: f[4], Body: strings.TrimSpace(f[5]),
		})
	}
	return commits, nil
}

// Content returns a file at a revision, or from disk for WorkTree. The second
// result is false when the file does not exist there.
func (r *Repo) Content(ctx context.Context, rev, path string) (string, bool) {
	if rev != WorkTree {
		out, err := r.run(ctx, nil, "cat-file", "blob", rev+":"+path)
		return out, err == nil
	}
	full := filepath.Join(r.Root, filepath.FromSlash(path))
	info, err := os.Lstat(full)
	if err != nil {
		return "", false
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(full)
		return target, err == nil
	}
	if !info.Mode().IsRegular() {
		return "", false
	}
	data, err := os.ReadFile(full)
	return string(data), err == nil
}
