package review

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aholstenson/quickreview/internal/diff"
)

const patch = `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1,6 +1,7 @@
 func a() {
-	old()
+	first()
+	second()
 }
 
 func b() {
 	third()
`

const content = "func a() {\n\tfirst()\n\tsecond()\n}\n\nfunc b() {\n\tthird()\n"

func parse(t *testing.T, s string) []diff.File {
	t.Helper()
	files, err := diff.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func source(files []diff.File, text string) Source {
	return Source{All: files, Content: func(side Side, _ string) (string, bool) {
		if side == Old {
			return "func a() {\n\told()\n}\n\nfunc b() {\n\tthird()\n", true
		}
		return text, true
	}}
}

func TestOnDiffLines(t *testing.T) {
	files := parse(t, patch)
	c := OnDiffLines(&files[0], 0, 2, 3)
	if c.Side != New || c.Start != 2 || c.End != 3 || c.Where() != "lines 2–3" || !c.IsFlag() {
		t.Errorf("bad comment: %+v", c)
	}
	if len(c.Before) != 1 || c.Before[0] != "func a() {" || len(c.After) != 3 {
		t.Errorf("the context must skip removed lines: %q %q", c.Before, c.After)
	}
	c = OnDiffLines(&files[0], 0, 1, 1)
	if c.Side != Old || c.Where() != "removed line 2" {
		t.Errorf("bad comment on a removed line: %+v", c)
	}
	c = OnDiffLines(&files[0], 0, 1, 2)
	if c.Side != New || c.Start != 2 || c.End != 2 || len(c.Excerpt) != 2 {
		t.Errorf("bad comment on mixed lines: %+v", c)
	}
}

func TestReanchorFollowsMovedLines(t *testing.T) {
	files := parse(t, patch)
	c := OnDiffLines(&files[0], 0, 3, 3)
	got := Reanchor([]Comment{c}, source(files, "// new\n// lines\n"+content))[0]
	if got.Outdated || got.Start != 5 || got.End != 5 {
		t.Errorf("got line %d, outdated %v", got.Start, got.Outdated)
	}
	got = Reanchor([]Comment{c}, source(files, strings.ReplaceAll(content, "\tsecond", "\t\tsecond")))[0]
	if got.Outdated || got.Start != 3 {
		t.Errorf("a new indent must not make the comment outdated: %+v", got)
	}
}

func TestReanchorMarksChangedLines(t *testing.T) {
	files := parse(t, patch)
	c := OnDiffLines(&files[0], 0, 3, 3)
	got := Reanchor([]Comment{c}, source(files, strings.Replace(content, "second()", "changed()", 1)))[0]
	if !got.Outdated || got.Start != 3 {
		t.Fatalf("got %+v", got)
	}
	got = Reanchor([]Comment{got}, source(files, content))[0]
	if got.Outdated {
		t.Error("the comment must be current again when the code is back")
	}
}

func TestReanchorWeakLine(t *testing.T) {
	files := parse(t, patch)
	c := OnDiffLines(&files[0], 0, 4, 4) // "}"
	got := Reanchor([]Comment{c}, source(files, "x\ny\nz\nq\nr\n}\n"))[0]
	if !got.Outdated {
		t.Errorf("a brace in other code is not the same line: %+v", got)
	}
}

func TestReanchorRemovedLine(t *testing.T) {
	files := parse(t, patch)
	c := OnDiffLines(&files[0], 0, 1, 1)
	if got := Reanchor([]Comment{c}, source(files, content))[0]; got.Outdated {
		t.Error("the line is still removed")
	}
	if got := Reanchor([]Comment{c}, source(nil, content))[0]; !got.Outdated {
		t.Error("the removal is gone, so the comment is outdated")
	}
}

func TestReanchorRename(t *testing.T) {
	files := parse(t, patch)
	c := OnDiffLines(&files[0], 0, 2, 2)
	files[0].Status, files[0].Path = diff.StatusRenamed, "b.go"
	if got := Reanchor([]Comment{c}, source(files, content))[0]; got.Path != "b.go" || got.Outdated {
		t.Errorf("got %+v", got)
	}
}

func TestReanchorCommit(t *testing.T) {
	c := Comment{Path: "a.go", Commit: "abc", Start: 1, End: 1}
	src := Source{Commits: map[string]bool{"abc": true}}
	if Reanchor([]Comment{c}, src)[0].Outdated {
		t.Error("the commit is on the branch")
	}
	if !Reanchor([]Comment{c}, Source{})[0].Outdated {
		t.Error("the commit is gone")
	}
}

func TestPlaceOutdated(t *testing.T) {
	files := parse(t, patch)
	c := OnDiffLines(&files[0], 0, 3, 3)
	c.Outdated, c.Start = true, 40
	c.Excerpt[0].Text = "gone()"
	if at, _, exact := c.Place(&files[0]); exact || at != 3 {
		t.Errorf("got line %d, exact %v, want the line after the context", at, exact)
	}
}

func TestMarkdown(t *testing.T) {
	files := parse(t, patch)
	flag := OnDiffLines(&files[0], 0, 6, 6)
	mixed := OnDiffLines(&files[0], 0, 1, 2)
	mixed.Body = "Why this change?"
	done := OnDiffLines(&files[0], 0, 3, 3)
	done.Body, done.Resolved = "Resolved text", true
	inner := OnDiffLines(&files[0], 0, 2, 3)
	inner.Body, inner.Uncommitted, inner.Start, inner.End = "Join these.", true, 9, 10
	all := Comment{ID: NewID(), Body: "Add a test."}
	file := Comment{ID: NewID(), Path: "a.go", Body: "- One\n- Two"}
	doc := Markdown([]Comment{flag, mixed, done, inner, all, file}, Options{Files: files})
	want := "Add a test.\n\n" +
		"In `a.go`:\n\n- One\n- Two\n\n" +
		"At `a.go` around line 2: Why this change?\n```diff\n-old()\n+first()\n```\n\n" +
		"At `a.go` around line 6: Check this.\n\n" +
		"At `a.go` around lines 9-10: Join these.\n"
	if doc.Text != want {
		t.Errorf("got:\n%s\nwant:\n%s", doc.Text, want)
	}
	if doc.Count != 5 {
		t.Errorf("got %d comments", doc.Count)
	}
	lines := strings.Split(doc.Text, "\n")
	if got := lines[doc.Lines[inner.ID]]; got != "At `a.go` around lines 9-10: Join these." {
		t.Errorf("the line index points to %q", got)
	}
}

func TestMarkdownKeepsCodeThatIsGone(t *testing.T) {
	files := parse(t, patch)
	options := Options{
		Files:     files,
		Language:  func(string) string { return "go" },
		ShortHash: func(h string) string { return h[:3] },
	}
	outdated := OnDiffLines(&files[0], 0, 3, 3)
	outdated.Body, outdated.Outdated = "Round up.", true
	commit := OnDiffLines(&files[0], 0, 3, 3)
	commit.Body, commit.Commit = "Too low.", "abcdef"
	removed := OnDiffLines(&files[0], 0, 1, 1)
	removed.Body = "Why?"
	moved := slices.Clone(files)
	moved[0].Hunks = []diff.Hunk{{OldStart: 2, NewStart: 40, Lines: []diff.Line{
		{Kind: diff.Context, Text: "x", Old: 1, New: 40}, {Kind: diff.Removed, Text: "\told()", Old: int32(removed.Start)},
	}}}
	deleted := slices.Clone(files)
	deleted[0].Status = diff.StatusDeleted
	for _, c := range []struct {
		comment Comment
		files   []diff.File
		want    string
	}{
		{outdated, files, "At `a.go` around line 3, on code that changed after this comment: Round up.\n```go\nsecond()\n```\n"},
		{commit, files, "At `a.go` around line 3, in commit abc: Too low.\n```go\nsecond()\n```\n"},
		{removed, moved, "At `a.go` around line 41, on removed code: Why?\n```diff\n-old()\n```\n"},
		{removed, deleted, "At `a.go`, on removed code: Why?\n```diff\n-old()\n```\n"},
	} {
		options.Files = c.files
		if got := Markdown([]Comment{c.comment}, options).Text; got != c.want {
			t.Errorf("got:\n%s\nwant:\n%s", got, c.want)
		}
	}
}

func TestCodeBlockWithBackticks(t *testing.T) {
	c := Comment{Path: "a.md", Start: 1, End: 1, Excerpt: []ExcerptLine{{"+", "```go"}}}
	if got := codeBlock(&c, Options{}); got != "````\n```go\n````" {
		t.Errorf("got %q", got)
	}
}

func TestStoreKeepsChangesOfSecondProgram(t *testing.T) {
	dir := t.TempDir()
	a, err := OpenStore(dir, "feat/x", false)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := OpenStore(dir, "feat/x", false)
	add := func(s *Store, id string) {
		t.Helper()
		if err := s.Update(func(d *Data) { d.Put(Comment{ID: id, Body: id}) }); err != nil {
			t.Fatal(err)
		}
	}
	add(a, "one")
	add(b, "two")
	if len(b.Data.Comments) != 2 {
		t.Fatalf("got %+v", b.Data.Comments)
	}
	if c, _ := OpenStore(dir, "feat", false); len(c.Data.Comments) != 0 {
		t.Error("each branch must have its own review")
	}
}

func TestStoreDoesNotReplaceDamagedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "quickreview", "branch-x.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := OpenStore(dir, "x", false)
	if err == nil {
		t.Fatal("want an error")
	}
	if err := s.Update(func(*Data) {}); err == nil {
		t.Fatal("want an error, and no write")
	}
	if raw, _ := os.ReadFile(path); string(raw) != "{" {
		t.Error("the file changed")
	}
}

func TestRecent(t *testing.T) {
	dir := t.TempDir()
	save := func(branch, base string, at time.Time) {
		t.Helper()
		s, err := OpenStore(dir, branch, false)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Update(func(d *Data) { d.Base = base }); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(s.path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	old, late := time.Unix(1000, 0), time.Unix(2000, 0)
	save("feat/a", "develop", late)
	save("feat/b", "develop", old)
	save("feat/c", "", late)
	if err := os.WriteFile(filepath.Join(dir, "quickreview", "branch-damaged.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	branches, bases := Recent(dir)
	if len(branches) != 3 || !branches["feat/a"].Equal(late) || !branches["feat/b"].Equal(old) {
		t.Errorf("got the branches %v", branches)
	}
	if len(bases) != 1 || !bases["develop"].Equal(late) {
		t.Errorf("got the bases %v", bases)
	}
}
