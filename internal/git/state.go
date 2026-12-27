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
// much faster to read than the diffs.
type State struct {
	text string
	// settled is false when a file changed so recently that a second change
	// can have the same time.
	settled bool
}

// settleTime is longer than the time resolution of common file systems.
const settleTime = 2 * time.Second

// SameAs is true when nothing changed between the two states. old must be from
// before the load that it is compared for.
func (s State) SameAs(old State) bool {
	return old.settled && s.text == old.text
}

// State reads the state of the repository for a base.
func (r *Repo) State(ctx context.Context, base string) State {
	now := time.Now()
	var status, refs, baseHash string
	var statusErr, refsErr error
	var wg sync.WaitGroup
	wg.Go(func() {
		status, statusErr = r.run(ctx, nil, "status", "--porcelain=v2", "--branch", "--no-ahead-behind", "-z", "--untracked-files=all", "--no-renames")
	})
	wg.Go(func() {
		refs, refsErr = r.run(ctx, nil, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads", "refs/remotes")
	})
	wg.Go(func() { baseHash, _ = r.resolve(ctx, base) })
	wg.Wait()
	if statusErr != nil || refsErr != nil {
		return State{}
	}
	s := State{settled: true}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\x00%s\x00%s\x00%s", base, baseHash, refs, status)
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
		default:
			continue
		}
		if rec[0] != '?' && field(rec, 2)[0] == 'S' {
			// The folder of a submodule does not show the changes in it.
			s.settled = false
		}
		info, err := os.Lstat(filepath.Join(r.Root, filepath.FromSlash(path)))
		if err != nil {
			b.WriteString("\x00-")
			continue
		}
		changed := changeTime(info)
		fmt.Fprintf(&b, "\x00%d %d %d %v", info.Size(), info.ModTime().UnixNano(), changed.UnixNano(), info.Mode())
		if now.Sub(info.ModTime()) < settleTime || now.Sub(changed) < settleTime {
			s.settled = false
		}
	}
	s.text = b.String()
	return s
}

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
