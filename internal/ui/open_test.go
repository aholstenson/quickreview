package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLineArgs(t *testing.T) {
	t.Parallel()
	tests := map[string][]string{
		"vi":                          {"+7", "/a b.go"},
		"/usr/local/bin/nvim -u x":    {"+7", "/a b.go"},
		"emacsclient -t":              {"+7", "/a b.go"},
		"code --wait":                 {"--goto", "/a b.go:7"},
		`"/My Apps/subl" -w`:          {"/a b.go:7"},
		`/My\ Apps/hx`:                {"/a b.go:7"},
		"idea":                        {"--line", "7", "/a b.go"},
		"'/opt/an editor/mate' --new": {"--line", "7", "/a b.go"},
	}
	for editor, want := range tests {
		if got := lineArgs(editor, "/a b.go", 7); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", editor, got, want)
		}
	}
}

// diskLine returns the line of a file on disk that the editor would show.
func (a *app) diskLine() (name, text string) {
	a.t.Helper()
	name, line, ok := a.fileAtCursor()
	if !ok {
		a.t.Fatal("there is no file at the cursor")
	}
	data, err := os.ReadFile(filepath.Join(a.dir, name))
	if err != nil {
		a.t.Fatal(err)
	}
	return name, strings.TrimSpace(strings.Split(string(data), "\n")[line-1])
}

func TestFileAtCursor(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	check := func(what, want string) {
		t.Helper()
		if name, got := a.diskLine(); name != "internal/server/middleware.go" || got != want {
			t.Errorf("%s: got %q in %s, want %q", what, got, name, want)
		}
	}
	a.goTo("Retry-After")
	check("added line", retryLine)
	a.goTo("throttle.Exceeded")
	check("removed line", "key := clientKey(r)")
	a.goTo("Retry-After")
	a.comment("Move this")
	a.keys("n")
	check("comment", retryLine)
	a.showFile(a.doc.byPath["internal/server/middleware.go"])
	check("file header", `"strconv"`)

	// The commit does not have the two lines that are not committed.
	a.keys("2", "j", "j")
	if a.doc.commit == nil {
		t.Fatal("no commit is on the screen")
	}
	a.goTo("func clientKey")
	check("line of a commit", "func clientKey(r *http.Request) string {")
}

func TestOpenFileThatIsGone(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.showFile(a.doc.byPath["internal/throttle/throttle.go"])
	a.keys("o")
	a.want("Cannot open internal/throttle/throttle.go", "not on disk")
}

func TestEditorChangesShow(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.write("config/default.yaml", "addr: \":7070\"\n")
	a.send(openedMsg{})
	a.want(":7070")
	a.send(openedMsg{os.ErrNotExist})
	a.want("the editor", "failed")
}

// TestEditorCommand runs an editor that only writes its arguments.
func TestEditorCommand(t *testing.T) {
	t.Setenv("VISUAL", "printf '%s|' first")
	out, err := editorCommand("+3", "/a b.go").Output()
	if err != nil || string(out) != "first|+3|/a b.go|" {
		t.Errorf("got %q, %v", out, err)
	}
}
