// Package git reads branches, commits and diffs with the git command.
package git

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aholstenson/quickreview/internal/diff"
)

// WorkTree is the revision name for the files on disk. For a branch that is not
// checked out, it is the last commit.
const WorkTree = ""

// Repo is a git repository with a working tree.
type Repo struct {
	// Root is the top folder of the working tree.
	Root string
	// CommonDir is the git folder that all worktrees share.
	CommonDir string
	gitDir    string
	emptyTree string
	// ref is the full name of the branch to read when it is not checked out.
	// The last commit of the branch then replaces the files on disk. It is
	// empty for the branch of the working tree.
	ref string
	// slots limits the number of git commands that run at the same time.
	slots chan struct{}
}

const maxCommands = 8

// Commit is one commit on the branch.
type Commit struct {
	Hash, Short string
	// Parent is the first parent. It is empty for the first commit of a
	// repository.
	Parent  string
	Author  string
	Time    time.Time
	Subject string
	Body    string
}

// Detail tells how much of a snapshot is there.
type Detail int

const (
	// DetailFull is a complete snapshot.
	DetailFull Detail = iota
	// DetailCommits has the names and the commits, but no files.
	DetailCommits
	// DetailFiles also has the files of All and Work, but not their lines.
	DetailFiles
)

// Snapshot is the state of the branch compared with a base.
type Snapshot struct {
	Detail Detail
	// State is from before git read the changes.
	State State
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
	// Point is the state of the files that Since is compared with.
	Point Point
	// Since is the diff from Point to the working tree, without the files that
	// only the base branch changed. SinceErr tells why git could not read it.
	Since    []diff.File
	SinceErr error
}

// Open finds the repository that contains dir.
func Open(ctx context.Context, dir string) (*Repo, error) {
	r := &Repo{Root: dir, slots: make(chan struct{}, maxCommands)}
	var folders, tree string
	var foldersErr, treeErr error
	var wg sync.WaitGroup
	wg.Go(func() {
		folders, foldersErr = r.run(ctx, nil, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir", "--absolute-git-dir")
	})
	// The hash of the empty tree depends on the hash type of the repository.
	wg.Go(func() { tree, treeErr = r.run(ctx, nil, "hash-object", "-t", "tree", "--stdin") })
	wg.Wait()
	if err := cmp.Or(foldersErr, treeErr); err != nil {
		return nil, err
	}
	parts := strings.Split(strings.TrimRight(folders, "\n"), "\n")
	if len(parts) != 3 {
		return nil, fmt.Errorf("cannot read the repository folders from %q", folders)
	}
	r.Root, r.CommonDir, r.gitDir = parts[0], parts[1], parts[2]
	r.emptyTree = strings.TrimSpace(tree)
	return r, nil
}

// WithBranch returns a repository that reads a branch without a checkout. ref
// is the full name of the branch.
func (r *Repo) WithBranch(ref string) *Repo {
	other := *r
	other.ref = ref
	if _, err := os.Stat(r.Root); err != nil {
		// The worktree is gone. The commits are also in the shared folder.
		other.Root = r.CommonDir
	}
	return &other
}

// OnDisk is false when the reviewed branch is not checked out. There are then
// no uncommitted changes, and the files on disk are from a different branch.
func (r *Repo) OnDisk() bool { return r.ref == "" }

// tip returns the revision of the last commit on the reviewed branch.
func (r *Repo) tip() string { return cmp.Or(r.ref, "HEAD") }

// shortRef returns the name of a branch without the folder of the reference.
func shortRef(ref string) string {
	return strings.TrimPrefix(strings.TrimPrefix(ref, "refs/heads/"), "refs/remotes/")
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
		// This check can stop git add for a file that git diff can read.
		"-c", "core.safecrlf=false",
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
	if r.ref != "" {
		return shortRef(r.ref), false, nil
	}
	if out, err := r.run(ctx, nil, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		return strings.TrimSpace(out), false, nil
	}
	out, err := r.run(ctx, nil, "rev-parse", "--short", "HEAD")
	return strings.TrimSpace(out), true, err
}

// ErrNoBase means that the repository has no branch that looks like the main
// branch.
var ErrNoBase = errors.New("cannot find the main branch, give the branch to compare with: quickreview <branch>")

// refs has the branches of the repository.
type refs struct {
	// text has all branches with their commits.
	text string
	// branch and head are the current branch and its commit. They are empty
	// for a detached HEAD.
	branch, head string
	// origin is the main branch of the remote, or empty.
	origin string
	names  map[string]bool
}

func (r *Repo) refs(ctx context.Context) (refs, error) {
	out, err := r.run(ctx, nil, "for-each-ref", "--format=%(HEAD)%(refname) %(objectname) %(symref)", "refs/heads", "refs/remotes")
	if err != nil {
		return refs{}, err
	}
	all := refs{text: out, names: map[string]bool{}}
	ref, refHash := "", ""
	for line := range strings.Lines(out) {
		fields := strings.Split(strings.TrimSuffix(line[1:], "\n"), " ")
		if len(fields) != 3 {
			continue
		}
		name, hash, target := fields[0], fields[1], fields[2]
		all.names[name] = true
		if line[0] == '*' {
			all.branch, all.head = strings.TrimPrefix(name, "refs/heads/"), hash
		}
		if name == r.ref {
			ref, refHash = name, hash
		}
		if name == "refs/remotes/origin/HEAD" {
			all.origin = strings.TrimPrefix(target, "refs/remotes/origin/")
		}
	}
	if r.ref != "" {
		if ref == "" {
			return refs{}, fmt.Errorf("the branch %s is gone", shortRef(r.ref))
		}
		all.branch, all.head = shortRef(ref), refHash
	}
	return all, nil
}

// mainBranch returns the name of the main branch, without the remote. It is
// empty when there is none.
func (all *refs) mainBranch() string {
	for _, name := range []string{all.origin, "main", "master", "trunk"} {
		if name != "" && (all.names["refs/remotes/origin/"+name] || all.names["refs/heads/"+name]) {
			return name
		}
	}
	return ""
}

// defaultBase finds the main branch. When the local and the remote branch both
// exist, it returns the one that is nearest to the reviewed branch.
func (r *Repo) defaultBase(ctx context.Context, all refs, current string) (string, error) {
	name := all.mainBranch()
	if name == "" {
		return "", ErrNoBase
	}
	remote, local := all.names["refs/remotes/origin/"+name], all.names["refs/heads/"+name]
	switch {
	case !remote:
		return name, nil
	case current == "origin/"+name && local:
		return name, nil
	case !local || name == current:
		// On the main branch, the remote branch shows the commits that are not
		// pushed.
		return "origin/" + name, nil
	}
	counts := make([]int, 2)
	var wg sync.WaitGroup
	for i, ref := range []string{"refs/remotes/origin/" + name, "refs/heads/" + name} {
		wg.Go(func() {
			out, err := r.run(ctx, nil, "rev-list", "--count", ref+".."+r.tip())
			if counts[i], _ = strconv.Atoi(strings.TrimSpace(out)); err != nil {
				counts[i] = math.MaxInt
			}
		})
	}
	wg.Wait()
	if counts[1] < counts[0] {
		return name, nil
	}
	return "origin/" + name, nil
}

// Load reads the commits and the diffs of the current branch. An empty base
// selects the default base.
func (r *Repo) Load(ctx context.Context, base string) (*Snapshot, error) {
	return r.LoadWithOutline(ctx, base, Point{}, nil)
}

// LoadWithOutline is the same as Load, but it also reads the changes after a
// point. When outline is not nil, it gets the parts that git can read quickly
// before the load ends. LoadWithOutline calls outline from a different
// goroutine, at most two times, and never after it returned.
func (r *Repo) LoadWithOutline(ctx context.Context, base string, since Point, outline func(*Snapshot)) (*Snapshot, error) {
	s := &Snapshot{Base: base, Point: since}
	ctx, cancel := context.WithCancel(ctx)
	// These two commands start before all others. Then the state is never newer
	// than the changes, and a change during the load is not lost.
	var tree workTree
	treeReady := make(chan struct{})
	go func() {
		defer close(treeReady)
		tree = r.workTree(ctx)
	}()
	defer func() {
		cancel()
		<-treeReady
	}()
	all, refsErr := r.refs(ctx)
	if refsErr != nil {
		return nil, refsErr
	}
	s.Branch, s.Head = all.branch, all.head
	if s.Head == "" {
		var ok bool
		if s.Head, ok = r.resolve(ctx, "HEAD"); !ok {
			<-treeReady
			return r.loadUnborn(ctx, s, all, tree)
		}
		var err error
		if s.Branch, s.Detached, err = r.CurrentBranch(ctx); err != nil {
			return nil, err
		}
	}
	var err error
	if s.Base == "" {
		if s.Base, err = r.defaultBase(ctx, all, s.Branch); err != nil {
			return nil, err
		}
	}
	baseHash := ""
	if s.MergeBase, baseHash, err = r.mergeBase(ctx, s.Base, s.Branch, s.Head); err != nil {
		return nil, err
	}
	if err := r.loadDiffs(ctx, s, func() workTree { <-treeReady; return tree }, outline); err != nil {
		return nil, err
	}
	s.State = newState(s.Base, baseHash, all, tree)
	diff.MarkUncommitted(s.All, s.Committed, s.Work)
	diff.MarkAll(s.Work)
	return s, nil
}

// mergeBase returns the commit where a branch with the commit head left the
// base, and the commit of the base.
func (r *Repo) mergeBase(ctx context.Context, base, branch, head string) (commit, hash string, err error) {
	var ok bool
	var out string
	var wg sync.WaitGroup
	wg.Go(func() { hash, ok = r.resolve(ctx, base) })
	wg.Go(func() { out, err = r.run(ctx, nil, "merge-base", "--end-of-options", base, head) })
	wg.Wait()
	if !ok {
		return "", "", fmt.Errorf("there is no branch or commit with the name %q", base)
	}
	if err != nil {
		return "", "", fmt.Errorf("%s and %s have no common commit", branch, base)
	}
	return strings.TrimSpace(out), hash, nil
}

// CheckBase returns an error when Load cannot use the base.
func (r *Repo) CheckBase(ctx context.Context, base string) error {
	head, ok := r.resolve(ctx, r.tip())
	if !ok {
		return nil
	}
	branch, _, err := r.CurrentBranch(ctx)
	if err != nil {
		return err
	}
	_, _, err = r.mergeBase(ctx, base, branch, head)
	return err
}

// loadDiffs reads the commits and the diffs at the same time.
func (r *Repo) loadDiffs(ctx context.Context, s *Snapshot, tree func() workTree, outline func(*Snapshot)) error {
	allCtx, stopAll := context.WithCancel(ctx)
	defer stopAll()
	var index *command
	cleanup := func() {}
	indexReady := make(chan struct{})
	go func() {
		defer close(indexReady)
		index, cleanup = r.indexWithUntracked(ctx, tree().untracked)
	}()
	defer func() {
		<-indexReady
		cleanup()
	}()
	var logErr, committedErr, workErr, allErr error
	logReady := make(chan struct{})
	if outline != nil {
		outlineCtx, stopOutline := context.WithCancel(ctx)
		done := make(chan struct{})
		part := *s
		go func() {
			defer close(done)
			<-logReady
			if logErr == nil {
				part.Commits = s.Commits
				r.outline(outlineCtx, part, tree, outline)
			}
		}()
		defer func() {
			stopOutline()
			<-done
		}()
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		defer close(logReady)
		s.Commits, logErr = r.log(ctx, s.MergeBase, s.Head)
	})
	wg.Go(func() { s.Committed, committedErr = r.diff(ctx, nil, s.MergeBase, s.Head) })
	wg.Go(func() {
		<-indexReady
		if s.Work, workErr = r.diff(ctx, index, s.Head); workErr == nil && len(s.Work) == 0 {
			// Without uncommitted changes, the diff of the commits has
			// everything.
			stopAll()
		}
	})
	wg.Go(func() {
		<-indexReady
		s.All, allErr = r.diff(allCtx, index, s.MergeBase)
	})
	if s.Point != (Point{}) {
		wg.Go(func() {
			<-indexReady
			s.Since, s.SinceErr = r.pointDiff(ctx, index, s.Point)
		})
	}
	wg.Wait()
	if err := cmp.Or(logErr, committedErr, workErr); err != nil {
		return err
	}
	if len(s.Work) == 0 {
		s.All = s.Committed
	} else if allErr != nil {
		return allErr
	}
	if s.SinceErr == nil {
		s.Since, s.SinceErr = r.finishSince(ctx, s, s.Since, s.Work)
	}
	r.markGenerated(ctx, s.All, s.Committed, s.Work, s.Since)
	return ctx.Err()
}

// outlineDelay is the time to wait for the files before the commits are shown
// alone. Most repositories need less time, and then the lists appear together.
const outlineDelay = 100 * time.Millisecond

// outline gives the commits and the names of the changed files to show. It does
// not find that an untracked file is a renamed file.
func (r *Repo) outline(ctx context.Context, s Snapshot, tree func() workTree, show func(*Snapshot)) {
	files := s
	files.Detail = DetailFiles
	var allErr, workErr error
	ready := make(chan struct{})
	go func() {
		defer close(ready)
		var untracked []diff.File
		var wg sync.WaitGroup
		wg.Go(func() { files.All, allErr = r.changedFiles(ctx, s.MergeBase) })
		wg.Go(func() { files.Work, workErr = r.changedFiles(ctx, s.Head) })
		wg.Go(func() {
			for _, p := range tree().untracked {
				untracked = append(untracked, diff.File{Path: p, OldPath: p, Status: diff.StatusAdded})
			}
		})
		wg.Wait()
		files.All = append(files.All, untracked...)
		files.Work = append(files.Work, untracked...)
		sortFiles(files.All)
	}()
	select {
	case <-ready:
	case <-ctx.Done():
	case <-time.After(outlineDelay):
		s.Detail = DetailCommits
		show(&s)
	}
	<-ready
	if ctx.Err() != nil || allErr != nil || workErr != nil {
		return
	}
	diff.MarkUncommitted(files.All, nil, files.Work)
	show(&files)
}

// changedFiles returns the files that are different between two revisions, or
// between one revision and the working tree. The result has no lines and no
// untracked files.
func (r *Repo) changedFiles(ctx context.Context, revs ...string) ([]diff.File, error) {
	args := []string{"diff", "--raw", "-z", "--no-ext-diff", "--no-textconv", "--no-relative", "--find-renames"}
	out, err := r.run(ctx, nil, append(append(args, r.compare(revs)...), "--")...)
	if err != nil {
		return nil, err
	}
	return parseRaw(out), nil
}

// parseRaw reads the output of git diff --raw -z.
func parseRaw(out string) []diff.File {
	var files []diff.File
	parts := strings.Split(out, "\x00")
	for i := 0; i+1 < len(parts); i += 2 {
		fields := strings.Fields(parts[i])
		if len(fields) != 5 {
			return files
		}
		f := diff.File{OldPath: parts[i+1], Path: parts[i+1]}
		switch f.Status = diff.Status(fields[4][0]); f.Status {
		case diff.StatusRenamed, diff.StatusCopied:
			if i+2 >= len(parts) {
				return files
			}
			f.Path = parts[i+2]
			i++
		case diff.StatusAdded, diff.StatusDeleted:
		case 'U':
			// The patch has no lines for a file with a merge conflict.
			continue
		default:
			f.Status = diff.StatusModified
		}
		files = append(files, f)
	}
	return files
}

func sortFiles(files []diff.File) {
	sort.SliceStable(files, func(i, j int) bool { return lessPath(files[i].Path, files[j].Path) })
}

// loadUnborn reads a repository that has no commits.
func (r *Repo) loadUnborn(ctx context.Context, s *Snapshot, all refs, tree workTree) (*Snapshot, error) {
	out, err := r.run(ctx, nil, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return nil, err
	}
	s.Branch, s.Base = strings.TrimSpace(out), "an empty repository"
	s.MergeBase, s.Head = r.emptyTree, r.emptyTree
	s.State = newState(s.Base, "", all, tree)
	index, cleanup := r.indexWithUntracked(ctx, tree.untracked)
	defer cleanup()
	if s.Work, err = r.diff(ctx, index, r.emptyTree); err != nil {
		return nil, err
	}
	if s.All, err = r.diff(ctx, index, r.emptyTree); err != nil {
		return nil, err
	}
	diff.MarkAll(s.Work)
	diff.MarkAll(s.All)
	if s.Point != (Point{}) {
		if s.Since, s.SinceErr = r.pointDiff(ctx, index, s.Point); s.SinceErr == nil {
			s.Since, s.SinceErr = r.finishSince(ctx, s, s.Since, s.Work)
		}
	}
	r.markGenerated(ctx, s.All, s.Work, s.Since)
	return s, ctx.Err()
}

// CommittedDiff reads the Committed files of a snapshot again.
func (r *Repo) CommittedDiff(ctx context.Context, s *Snapshot) ([]diff.File, error) {
	files, err := r.diff(ctx, nil, s.MergeBase, s.Head)
	r.markGenerated(ctx, files)
	return files, err
}

// WorkDiff reads the Work files of a snapshot again. The working tree can be
// newer than the snapshot.
func (r *Repo) WorkDiff(ctx context.Context, s *Snapshot) ([]diff.File, error) {
	tree := r.workTree(ctx)
	if tree.err != nil {
		return nil, tree.err
	}
	index, cleanup := r.indexWithUntracked(ctx, tree.untracked)
	defer cleanup()
	files, err := r.diff(ctx, index, s.Head)
	diff.MarkAll(files)
	r.markGenerated(ctx, files)
	return files, err
}

// Parent returns the revision that a commit is compared with.
func (r *Repo) Parent(c Commit) string {
	if c.Parent == "" {
		return r.emptyTree
	}
	return c.Parent
}

// CommitDiff returns the change that one commit makes to its first parent.
func (r *Repo) CommitDiff(ctx context.Context, c Commit) ([]diff.File, error) {
	files, err := r.diff(ctx, nil, r.Parent(c), c.Hash)
	r.markGenerated(ctx, files)
	return files, err
}

// compare adds the last commit of the reviewed branch when git would compare one
// revision with the files on disk, but the branch is not there. revs can also
// have options.
func (r *Repo) compare(revs []string) []string {
	n := 0
	for _, rev := range revs {
		if !strings.HasPrefix(rev, "-") {
			n++
		}
	}
	if r.OnDisk() || n != 1 {
		return revs
	}
	return append(slices.Clone(revs), r.ref)
}

func (r *Repo) diff(ctx context.Context, c *command, revs ...string) ([]diff.File, error) {
	return r.patch(ctx, c, 3, revs)
}

// WholeFile reads one file of a diff again, with all lines of the file as
// context. It returns ErrFilesChanged when the file has no such change now.
func (r *Repo) WholeFile(ctx context.Context, oldRev, newRev string, f *diff.File) (*diff.File, error) {
	c := &command{env: []string{"GIT_LITERAL_PATHSPECS=1"}}
	revs := []string{oldRev}
	if newRev != WorkTree {
		revs = append(revs, newRev)
	} else if r.OnDisk() {
		if index, cleanup := r.indexWithUntracked(ctx, []string{f.Path}); index != nil {
			defer cleanup()
			c = index
		}
	}
	// This is more than the number of lines in a file.
	const all = 1 << 30
	files, err := r.patch(ctx, c, all, revs, f.OldPath, f.Path)
	if err != nil {
		return nil, err
	}
	for i := range files {
		if got := &files[i]; got.Path == f.Path && got.OldPath == f.OldPath && got.Status == f.Status {
			return got, nil
		}
	}
	return nil, ErrFilesChanged
}

// patch reads the changes with some lines of context around them. Without
// paths, it reads all files.
func (r *Repo) patch(ctx context.Context, c *command, contextLines int, revs []string, paths ...string) ([]diff.File, error) {
	args := []string{
		"diff", "--patch", "--no-color", "--no-ext-diff", "--no-textconv", "--no-relative",
		"--find-renames", "--unified=" + strconv.Itoa(contextLines), "--inter-hunk-context=0", "--submodule=short",
		"--src-prefix=a/", "--dst-prefix=b/",
	}
	args = append(append(args, r.compare(revs)...), "--")
	out, err := r.run(ctx, c, append(args, paths...)...)
	if err != nil {
		return nil, err
	}
	files, err := diff.Parse(out)
	if err != nil {
		return nil, err
	}
	sortFiles(files)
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
func (r *Repo) indexWithUntracked(ctx context.Context, paths []string) (*command, func()) {
	none := func() {}
	if len(paths) == 0 {
		return nil, none
	}
	env, cleanup, err := r.tempIndex()
	if err != nil {
		return nil, none
	}
	add := &command{env: env, stdin: strings.NewReader(strings.Join(paths, "\x00"))}
	if _, err := r.run(ctx, add, "add", "--intent-to-add", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
		cleanup()
		return nil, none
	}
	return &command{env: env}, cleanup
}

// tempIndex makes a copy of the index, and returns the environment for the
// commands that use the copy. Paths in these commands have no wildcards.
func (r *Repo) tempIndex() (env []string, cleanup func(), err error) {
	dir, err := os.MkdirTemp("", "quickreview-index-")
	if err != nil {
		return nil, nil, err
	}
	cleanup = func() { os.RemoveAll(dir) }
	index := filepath.Join(dir, "index")
	if err := copyIndex(filepath.Join(r.gitDir, "index"), index); err != nil && !errors.Is(err, os.ErrNotExist) {
		cleanup()
		return nil, nil, err
	}
	return []string{"GIT_INDEX_FILE=" + index, "GIT_LITERAL_PATHSPECS=1"}, cleanup, nil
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
	out, err := r.run(ctx, nil, "log", "-z", "--no-color", "--no-show-signature", "--format=%H%x1f%h%x1f%an%x1f%at%x1f%P%x1f%s%x1f%b", from+".."+to, "--")
	if err != nil {
		return nil, err
	}
	var commits []Commit
	for _, rec := range strings.Split(out, "\x00") {
		f := strings.SplitN(rec, "\x1f", 7)
		if len(f) != 7 {
			continue
		}
		sec, _ := strconv.ParseInt(f[3], 10, 64)
		parent, _, _ := strings.Cut(f[4], " ")
		commits = append(commits, Commit{
			Hash: f[0], Short: f[1], Parent: parent, Author: f[2], Time: time.Unix(sec, 0),
			Subject: f[5], Body: strings.TrimSpace(f[6]),
		})
	}
	return commits, nil
}

// Contents returns files at a revision. It needs only one git command for all
// files. A path that is not in the result can exist: Content gives the final
// answer.
func (r *Repo) Contents(ctx context.Context, rev string, paths []string) map[string]string {
	out := map[string]string{}
	var in strings.Builder
	var asked []string
	for _, p := range paths {
		if strings.Contains(p, "\n") {
			// The input of the command has one path in each line.
			if text, ok := r.Content(ctx, rev, p); ok {
				out[p] = text
			}
			continue
		}
		asked = append(asked, p)
		in.WriteString(rev + ":" + p + "\n")
	}
	if len(asked) == 0 {
		return out
	}
	raw, err := r.run(ctx, &command{stdin: strings.NewReader(in.String())}, "cat-file", "--batch")
	if err != nil {
		return out
	}
	for _, p := range asked {
		header, rest, _ := strings.Cut(raw, "\n")
		if header == rev+":"+p+" missing" {
			raw = rest
			continue
		}
		fields := strings.Fields(header)
		if len(fields) != 3 {
			return out
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil || size+1 > len(rest) {
			return out
		}
		if fields[1] == "blob" {
			out[p] = rest[:size]
		}
		raw = rest[size+1:]
	}
	return out
}

// Content returns a file at a revision, or from disk for WorkTree. The second
// result is false when the file does not exist there.
func (r *Repo) Content(ctx context.Context, rev, path string) (string, bool) {
	if rev == WorkTree {
		rev = r.ref
	}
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
