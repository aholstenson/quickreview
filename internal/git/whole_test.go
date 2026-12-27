package git

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"github.com/aholstenson/quickreview/internal/diff"
)

// functions makes a file with functions of different sizes.
func functions(n int) []string {
	var lines []string
	for i := range n {
		lines = append(lines, fmt.Sprintf("func f%d() {", i))
		for j := range 3 + i*7%11 {
			lines = append(lines, fmt.Sprintf("\tstep(%d, %d)", i, j))
		}
		lines = append(lines, "}", "")
	}
	return lines
}

// gaps reads the lines that the diff of a file leaves out.
func (f *fixture) gaps(oldRev, newRev string, file *diff.File) diff.Gaps {
	f.t.Helper()
	whole, err := f.open().WholeFile(context.Background(), oldRev, newRev, file)
	if err != nil {
		f.t.Fatalf("%s: %v", file.Path, err)
	}
	gaps, ok := diff.FindGaps(file, whole)
	if !ok {
		f.t.Fatalf("%s: the whole file has a different change", file.Path)
	}
	return gaps
}

// TestArrangeIsTheSameAsGit opens lines around each hunk, and compares the
// result with a diff that has more context.
func TestArrangeIsTheSameAsGit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	random := rand.New(rand.NewPCG(3, 4))
	for name := range 6 {
		f.write(fmt.Sprintf("f%d.go", name), strings.Join(functions(20), "\n"))
	}
	f.commit("start")
	for name := range 6 {
		lines := functions(20)
		for range 6 {
			at := random.IntN(len(lines))
			switch random.IntN(3) {
			case 0:
				lines[at] = "\tchanged()"
			case 1:
				lines = append(lines[:at], append([]string{"\tnew()"}, lines[at:]...)...)
			case 2:
				lines = append(lines[:at], lines[at+1:]...)
			}
		}
		f.write(fmt.Sprintf("f%d.go", name), strings.Join(lines, "\n"))
	}
	ctx, r := context.Background(), f.open()
	files, err := r.diff(ctx, nil, "HEAD")
	if err != nil || len(files) != 6 {
		t.Fatalf("%d files, %v", len(files), err)
	}
	for more := 1; more < 40; more += 3 {
		want, err := r.patch(ctx, nil, 3+more, []string{"HEAD"})
		if err != nil {
			t.Fatal(err)
		}
		for i := range files {
			file := &files[i]
			var opened []diff.Range
			for h := range len(file.Hunks) + 1 {
				out := file.LeftOut(h)
				if h > 0 {
					opened = append(opened, diff.Range{From: out.From, To: min(out.To, out.From+more-1)})
				}
				if h < len(file.Hunks) {
					opened = append(opened, diff.Range{From: max(out.From, out.To-more+1), To: out.To})
				}
			}
			got := file.Arrange(diff.Options{Gaps: f.gaps("HEAD", WorkTree, file), Opened: opened})
			if !reflect.DeepEqual(got.Hunks, want[i].Hunks) {
				t.Fatalf("%s with %d more lines:\n got %+v\nwant %+v", file.Path, more, got.Hunks, want[i].Hunks)
			}
		}
	}
}

// TestHideSpaceIsTheSameAsGit compares the number of changed lines with the
// result of git diff -w.
func TestHideSpaceIsTheSameAsGit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	random := rand.New(rand.NewPCG(5, 6))
	const n = 12
	for name := range n {
		f.write(fmt.Sprintf("f%02d.go", name), strings.Join(functions(20), "\n"))
	}
	f.commit("start")
	for name := range n {
		lines := functions(20)
		for range 3 {
			from := random.IntN(len(lines) - 20)
			for i := from; i < from+5+random.IntN(15); i++ {
				if lines[i] != "" {
					lines[i] = "\t" + lines[i]
				}
			}
			lines[from] = "\tchanged()"
			lines = append(lines[:from+3], append([]string{"if ok {"}, lines[from+3:]...)...)
		}
		f.write(fmt.Sprintf("f%02d.go", name), strings.Join(lines, "\n"))
	}
	files, err := f.open().diff(context.Background(), nil, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for i := range files {
		added, removed, _ := files[i].Arrange(diff.Options{HideSpace: true}).Stats()
		got = append(got, fmt.Sprintf("%d\t%d\t%s", added, removed, files[i].Path))
	}
	if want := f.git("diff", "-w", "--numstat", "HEAD"); strings.Join(got, "\n") != want {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), want)
	}
}

func TestWholeFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	text := strings.Join(functions(8), "\n")
	change := func(s string) string { return strings.Replace(s, "step(4, 2)", "step(4, 20)", 1) }
	f.write("committed.go", text)
	f.write("staged.go", text)
	f.write("work.go", text)
	f.write("old name.go", text)
	f.write("dos.go", strings.ReplaceAll(text, "\n", "\r\n"))
	f.write("[x]*.go", text)
	f.commit("start")
	f.git("checkout", "-q", "-b", "topic")
	f.write("committed.go", change(text))
	f.commit("change")
	f.write("staged.go", change(text))
	f.git("add", "staged.go")
	f.write("work.go", change(text)+"\nlast line")
	f.git("mv", "old name.go", "tracked.go")
	f.git("reset", "-q")
	f.write("tracked.go", change(text))
	f.write("dos.go", strings.ReplaceAll(change(text), "\n", "\r\n"))
	f.write("[x]*.go", change(text))
	index := f.git("ls-files", "--stage")

	s := f.load("main")
	if len(s.All) != 6 {
		t.Fatalf("got %d files", len(s.All))
	}
	for i := range s.All {
		file := &s.All[i]
		gaps := f.gaps(s.MergeBase, WorkTree, file)
		all := []diff.Range{{From: 1, To: 1000}}
		got := file.Arrange(diff.Options{Gaps: gaps, Opened: all})
		if len(got.Hunks) != 1 || got.Hunks[0].OldLines != file.LastOld(gaps) || file.LastOld(gaps) != len(functions(8))-1 {
			t.Errorf("%s: got %d hunks, header %s, last line %d", file.Path, len(got.Hunks), got.Hunks[0].Header(), file.LastOld(gaps))
		}
		_, _, uncommitted := file.Stats()
		if _, _, n := got.Stats(); n != uncommitted {
			t.Errorf("%s: %d uncommitted lines, want %d", file.Path, n, uncommitted)
		}
	}
	for i := range s.Committed {
		f.gaps(s.MergeBase, s.Head, &s.Committed[i])
	}
	if now := f.git("ls-files", "--stage"); now != index {
		t.Error("the index of the user changed")
	}

	// A second change makes the diff on the screen too old.
	f.write("work.go", text)
	for i := range s.All {
		if file := &s.All[i]; file.Path == "work.go" {
			if _, err := f.open().WholeFile(context.Background(), s.MergeBase, WorkTree, file); !errors.Is(err, ErrFilesChanged) {
				t.Errorf("got the error %v", err)
			}
		}
	}
}
