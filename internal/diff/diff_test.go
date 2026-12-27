package diff

import (
	"testing"
)

const sample = `diff --git a/a b.txt b/a b.txt
index 111..222 100644
--- a/a b.txt	
+++ b/a b.txt	
@@ -1,3 +1,3 @@ func main() {
 one
--- not a header
++++ also not a header
 three
@@ -10 +10,2 @@
 ten
+eleven
\ No newline at end of file
diff --git a/old name.go b/new name.go
similarity index 90%
rename from old name.go
rename to new name.go
index 1..2 100644
--- a/old name.go	
+++ b/new name.go	
@@ -1 +1 @@
-x
+y
diff --git a/empty.txt b/empty.txt
new file mode 100644
index 000..e69
diff --git a/run.sh b/run.sh
old mode 100644
new mode 100755
diff --git a/pic.png b/pic.png
deleted file mode 100644
index 1..0
Binary files a/pic.png and /dev/null differ
diff --git "a/tab\there" "b/tab\there"
new file mode 100644
index 0..1
--- /dev/null
+++ "b/tab\there"
@@ -0,0 +1 @@
+z
`

func TestParse(t *testing.T) {
	files, err := Parse(sample)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		path, old string
		status    Status
		hunks     int
	}{
		{"a b.txt", "a b.txt", StatusModified, 2},
		{"new name.go", "old name.go", StatusRenamed, 1},
		{"empty.txt", "empty.txt", StatusAdded, 0},
		{"run.sh", "run.sh", StatusModified, 0},
		{"pic.png", "pic.png", StatusDeleted, 0},
		{"tab\there", "tab\there", StatusAdded, 1},
	}
	if len(files) != len(want) {
		t.Fatalf("got %d files, want %d", len(files), len(want))
	}
	for i, w := range want {
		f := files[i]
		if f.Path != w.path || f.OldPath != w.old || f.Status != w.status || len(f.Hunks) != w.hunks {
			t.Errorf("file %d: got %q %q %c %d hunks, want %+v", i, f.Path, f.OldPath, f.Status, len(f.Hunks), w)
		}
	}
	h := files[0].Hunks[0]
	if h.Section != "func main() {" || len(h.Lines) != 4 {
		t.Fatalf("bad first hunk: %+v", h)
	}
	if l := h.Lines[1]; l.Kind != Removed || l.Text != "-- not a header" || l.Old != 2 {
		t.Errorf("bad removed line: %+v", l)
	}
	if l := h.Lines[3]; l.Old != 3 || l.New != 3 {
		t.Errorf("bad line numbers: %+v", l)
	}
	if l := files[0].Hunks[1].Lines[1]; !l.NoNewline || l.New != 11 {
		t.Errorf("bad last line: %+v", l)
	}
	if files[3].NewMode != "100755" || !files[4].Binary {
		t.Errorf("mode or binary mark is missing")
	}
}

func TestParseReportsShortHunk(t *testing.T) {
	if _, err := Parse("diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1,2 +1,2 @@\n a\n"); err == nil {
		t.Fatal("want an error for a hunk that ends too early")
	}
}

func TestFingerprintIgnoresLineNumbers(t *testing.T) {
	a := File{Path: "x", Hunks: []Hunk{{Lines: []Line{{Kind: Added, New: 1, Text: "a"}}}}}
	b := File{Path: "x", Hunks: []Hunk{{Lines: []Line{{Kind: Added, New: 9, Text: "a"}}}}}
	c := File{Path: "x", Hunks: []Hunk{{Lines: []Line{{Kind: Added, New: 1, Text: "b"}}}}}
	if a.Fingerprint() != b.Fingerprint() || a.Fingerprint() == c.Fingerprint() {
		t.Fatal("the fingerprint must follow the text and not the line numbers")
	}
}
