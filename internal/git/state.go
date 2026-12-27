package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// State identifies the content of the branches and the working tree. It is
// much faster to read than the diffs. The zero value is not known.
type State struct {
	text string
	// tree is the length of the end of text that is about the working tree.
	tree int
	// settled is false when a file changed so recently that a second change
	// can have the same time.
	settled bool
	// submodules is true when a submodule has changes.
	submodules bool
}

// settleTime is longer than the time resolution of common file systems.
const settleTime = 2 * time.Second

// SameAs is true when nothing changed between the two states. old must be from
// before the load that it is compared for.
func (s State) SameAs(old State) bool {
	// The state does not show all changes in a submodule.
	return s.Looks(old) && old.settled && !old.submodules
}

// Looks is true when the two states have no visible difference.
func (s State) Looks(old State) bool { return s.Known() && s.text == old.text }

// files returns the part of the state that is about the working tree and HEAD.
func (s State) files() string { return s.text[len(s.text)-s.tree:] }

// Settled is false when a file changed in the last two seconds.
func (s State) Settled() bool { return s.settled }

// Known is false when git could not read the state.
func (s State) Known() bool { return s.text != "" }

// State reads the state of the repository for a base.
func (r *Repo) State(ctx context.Context, base string) State {
	var all refs
	var baseHash string
	var refsErr error
	var tree workTree
	var wg sync.WaitGroup
	wg.Go(func() { tree = r.workTree(ctx) })
	wg.Go(func() { all, refsErr = r.refs(ctx) })
	wg.Go(func() { baseHash, _ = r.resolve(ctx, base) })
	wg.Wait()
	if refsErr != nil {
		return State{}
	}
	return newState(base, baseHash, all, tree)
}

func newState(base, baseHash string, all refs, tree workTree) State {
	if tree.err != nil {
		return State{}
	}
	return State{
		text:       fmt.Sprintf("%s\x00%s\x00%s\x00%s", base, baseHash, all.text, tree.text),
		tree:       len(tree.text),
		settled:    tree.settled,
		submodules: tree.submodules,
	}
}

// workTree has the changed files and their times.
type workTree struct {
	text                string
	settled, submodules bool
	// untracked has the files that git does not know.
	untracked []string
	err       error
}

func (r *Repo) workTree(ctx context.Context) workTree {
	if !r.OnDisk() {
		hash, ok := r.resolve(ctx, r.ref)
		if !ok {
			return workTree{err: fmt.Errorf("the branch %s is gone", shortRef(r.ref))}
		}
		return workTree{text: hash, settled: true}
	}
	now := time.Now()
	status, err := r.run(ctx, nil, "status", "--porcelain=v2", "--branch", "--no-ahead-behind", "-z", "--untracked-files=all", "--no-renames")
	if err != nil {
		return workTree{err: err}
	}
	w := workTree{settled: true}
	var b strings.Builder
	b.WriteString(status)
	// git status tells which files changed. The file times tell if they changed
	// again.
	for rec := range strings.SplitSeq(status, "\x00") {
		path := ""
		switch {
		case strings.HasPrefix(rec, "1 "):
			path = field(rec, 8)
		case strings.HasPrefix(rec, "u "):
			path = field(rec, 10)
		case strings.HasPrefix(rec, "? "):
			path = rec[2:]
			// A path that ends with a slash is a different repository.
			if !strings.HasSuffix(path, "/") {
				w.untracked = append(w.untracked, path)
			}
		default:
			continue
		}
		if rec[0] != '?' && field(rec, 2)[0] == 'S' {
			// The folder of a submodule does not show the changes in it.
			w.submodules = true
		}
		info, err := os.Lstat(filepath.Join(r.Root, filepath.FromSlash(path)))
		if err != nil {
			b.WriteString("\x00-")
			continue
		}
		changed := changeTime(info)
		fmt.Fprintf(&b, "\x00%d %d %d %v", info.Size(), info.ModTime().UnixNano(), changed.UnixNano(), info.Mode())
		if recent(now, info.ModTime()) || recent(now, changed) {
			w.settled = false
		}
	}
	w.text = b.String()
	return w
}

// recent is false for times far in the future. Programs can give a file such a
// time, and it never becomes old.
func recent(now, t time.Time) bool { return now.Sub(t).Abs() < settleTime }

// field returns the field with an index of a status record. The last field is
// the path, which can contain spaces.
func field(rec string, index int) string {
	parts := strings.SplitN(rec, " ", 11)
	if index >= len(parts) {
		return " "
	}
	if index == 8 && rec[0] == '1' {
		return strings.SplitN(rec, " ", 9)[8]
	}
	return parts[index]
}
