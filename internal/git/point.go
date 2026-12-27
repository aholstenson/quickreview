package git

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/aholstenson/quickreview/internal/diff"
)

// pointRefs is the folder of the references to the saved points. git keeps the
// files of a point as long as its reference exists.
const pointRefs = "refs/quickreview/"

// Point is the content of the files at the time of a review. The zero value is
// no point.
type Point struct {
	// Tree has all files of the working tree, with the changes that were not
	// committed and the untracked files.
	Tree string
	// MergeBase and Head are the commits where the branch started and ended at
	// that time.
	MergeBase, Head string
}

// ErrFilesChanged means that the files are not the same as in the snapshot.
var ErrFilesChanged = errors.New("the files changed after quickreview read them")

// SavePoint saves the files of the working tree. It replaces the older point
// with the same name, which must be valid in the name of a reference. The index
// and the branches of the user do not change.
//
// The files must be the same as in the snapshot. If not, the point would hide
// changes that the user did not see, and SavePoint returns ErrFilesChanged.
func (r *Repo) SavePoint(ctx context.Context, name string, s *Snapshot) (Point, error) {
	files := r.workTree(ctx)
	if files.err != nil {
		return Point{}, files.err
	}
	tree, err := r.writeTree(ctx, files.untracked)
	if err != nil {
		return Point{}, err
	}
	// This check is last, so that it also finds a change during the commands
	// above.
	if now := r.workTree(ctx); now.err != nil {
		return Point{}, now.err
	} else if now.text != s.State.files() {
		return Point{}, ErrFilesChanged
	}
	p := Point{Tree: tree, MergeBase: s.MergeBase, Head: s.Head}
	_, err = r.run(ctx, nil, "update-ref", pointRefs+name, p.Tree)
	return p, err
}

// writeTree saves all files of the reviewed branch, and returns the hash of the
// tree. untracked has the files that git does not know.
func (r *Repo) writeTree(ctx context.Context, untracked []string) (string, error) {
	if !r.OnDisk() {
		out, err := r.run(ctx, nil, "rev-parse", "--verify", "--end-of-options", r.ref+"^{tree}")
		return strings.TrimSpace(out), err
	}
	env, cleanup, err := r.tempIndex()
	if err != nil {
		return "", err
	}
	defer cleanup()
	index := &command{env: env}
	if _, err := r.run(ctx, index, "add", "--update"); err != nil {
		return "", err
	}
	if len(untracked) > 0 {
		add := &command{env: env, stdin: strings.NewReader(strings.Join(untracked, "\x00"))}
		if _, err := r.run(ctx, add, "add", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
			return "", err
		}
	}
	tree, err := r.run(ctx, index, "write-tree")
	return strings.TrimSpace(tree), err
}

// pointDiff returns the changes from a point to the working tree. index is the
// result of indexWithUntracked.
func (r *Repo) pointDiff(ctx context.Context, index *command, p Point) ([]diff.File, error) {
	// A point does not have the changes in the folder of a submodule.
	return r.diff(ctx, index, "--ignore-submodules=dirty", p.Tree)
}

// finishSince adds the uncommitted marks. It also removes the files that the
// branch does not change now and did not change at the review. After a rebase or
// a merge, these files have only changes from the base branch.
//
// work is the diff from HEAD to the working tree. s must have its All files.
func (r *Repo) finishSince(ctx context.Context, s *Snapshot, files, work []diff.File) ([]diff.File, error) {
	if len(files) == 0 {
		return files, nil
	}
	var before, commits, committed []diff.File
	var beforeErr, commitsErr, committedErr error
	moved := s.Point.MergeBase != s.MergeBase
	var wg sync.WaitGroup
	if moved {
		wg.Go(func() { before, beforeErr = r.changedFiles(ctx, s.Point.MergeBase, s.Point.Tree) })
	}
	// The marks need the commits after the review only for files that also have
	// uncommitted changes.
	if len(work) > 0 && s.Point.Head != s.Head {
		wg.Go(func() { commits, commitsErr = r.changedFiles(ctx, s.Point.Head, s.Head) })
		wg.Go(func() { committed, committedErr = r.diff(ctx, nil, s.Point.Tree, s.Head) })
	}
	wg.Wait()
	if err := cmp.Or(ctx.Err(), committedErr); err != nil {
		return nil, err
	}
	// git can delete the old commits after a rebase. Then the result has all
	// files.
	if moved && beforeErr == nil {
		files = filesIn(files, s.All, before)
	}
	if commitsErr == nil {
		// A file that was not committed at the review is also different from
		// HEAD, but no commit removed its lines.
		committed = filesIn(committed, commits)
	}
	diff.MarkUncommitted(files, committed, work)
	return files, nil
}

// filesIn returns the files that are also in one of the lists.
func filesIn(files []diff.File, lists ...[]diff.File) []diff.File {
	known := map[string]bool{}
	for _, list := range lists {
		for i := range list {
			known[list[i].Path], known[list[i].OldPath] = true, true
		}
	}
	var out []diff.File
	for _, f := range files {
		if known[f.Path] || known[f.OldPath] {
			out = append(out, f)
		}
	}
	return out
}

// SinceDiff reads the Since files of a snapshot again. The working tree can be
// newer than the snapshot.
func (r *Repo) SinceDiff(ctx context.Context, s *Snapshot) ([]diff.File, error) {
	tree := r.workTree(ctx)
	if tree.err != nil {
		return nil, tree.err
	}
	index, cleanup := r.indexWithUntracked(ctx, tree.untracked)
	defer cleanup()
	var files, work []diff.File
	var filesErr, workErr error
	var wg sync.WaitGroup
	wg.Go(func() { files, filesErr = r.pointDiff(ctx, index, s.Point) })
	wg.Go(func() { work, workErr = r.diff(ctx, index, s.Head) })
	wg.Wait()
	if err := cmp.Or(filesErr, workErr); err != nil {
		return nil, err
	}
	files, err := r.finishSince(ctx, s, files, work)
	r.markGenerated(ctx, files)
	return files, err
}
