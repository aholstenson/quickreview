package git

import (
	"context"
	"slices"
	"testing"

	"github.com/aholstenson/quickreview/internal/diff"
)

func generated(files []diff.File) []string {
	var out []string
	for _, f := range files {
		if f.Generated {
			out = append(out, f.Path)
		}
	}
	slices.Sort(out)
	return out
}

func TestGeneratedFiles(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("main.go", "package main\n")
	f.commit("Start")
	f.git("checkout", "-q", "-b", "topic")
	f.write(".gitattributes", "gen/** linguist-generated\n*.pb.go linguist-generated=true\n"+
		"gen/hand.go linguist-generated=false\nshown/go.sum -linguist-generated\n")
	for _, p := range []string{"main.go", "go.sum", "web/yarn.lock", "shown/go.sum", "gen/a b.go", "gen/ä.go", "gen/hand.go", "api/x.pb.go", "my-go.sum"} {
		f.write(p, "changed\n")
	}
	f.commit("Change")
	f.write("gen/new.go", "untracked\n")
	f.write("go.sum", "changed again\n")

	committed := []string{"api/x.pb.go", "gen/a b.go", "gen/ä.go", "go.sum", "web/yarn.lock"}
	work := []string{"gen/new.go", "go.sum"}
	all := slices.Sorted(slices.Values(append(slices.Clone(committed), "gen/new.go")))
	check := func(what string, files []diff.File, err error, want []string) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if got := generated(files); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", what, got, want)
		}
	}
	ctx := context.Background()
	r, s := f.open(), f.load("main")
	check("all", s.All, nil, all)
	check("committed", s.Committed, nil, committed)
	check("work", s.Work, nil, work)
	files, err := r.CommittedDiff(ctx, s)
	check("committed again", files, err, committed)
	files, err = r.WorkDiff(ctx, s)
	check("work again", files, err, work)
	files, err = r.CommitDiff(ctx, s.Commits[0])
	check("commit", files, err, committed)

	p := f.savePoint("main")
	f.write("web/yarn.lock", "changed again\n")
	s = f.loadSince("main", p)
	check("since", s.Since, s.SinceErr, []string{"web/yarn.lock"})
	files, err = r.SinceDiff(ctx, s)
	check("since again", files, err, []string{"web/yarn.lock"})
}

func TestGeneratedFilesWithoutCommits(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("go.sum", "one\n")
	f.write("main.go", "package main\n")
	if got := generated(f.load("").All); !slices.Equal(got, []string{"go.sum"}) {
		t.Errorf("got %q", got)
	}
}
