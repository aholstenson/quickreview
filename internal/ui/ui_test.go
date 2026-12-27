package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	tea "charm.land/bubbletea/v2"

	"charm.land/bubbles/v2/cursor"

	"github.com/aholstenson/quickreview/internal/diff"
	"github.com/aholstenson/quickreview/internal/git"
	"github.com/aholstenson/quickreview/internal/highlight"
	"github.com/aholstenson/quickreview/internal/review"
)

const middlewareBefore = `package server

import (
	"net/http"

	"github.com/acme/gateway/internal/throttle"
)

// Clients over the limit get status 429.
func withThrottle(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if throttle.Exceeded(r.RemoteAddr) {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}
`

const middlewareCommitted = `package server

import (
	"net/http"

	"github.com/acme/gateway/internal/ratelimit"
)

// Clients over the limit get status 429.
func withRateLimit(l *ratelimit.Limiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := clientKey(r)
		if ok, wait := l.Allow(key); !ok {
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// clientKey identifies the caller by API key, then by address.
func clientKey(r *http.Request) string {
	if k := r.Header.Get("X-API-Key"); k != "" {
		return k
	}
	return r.RemoteAddr
}
`

const retryLine = `w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())))`

var middlewareWork = strings.NewReplacer(
	"\t\"net/http\"\n", "\t\"net/http\"\n\t\"strconv\"\n",
	"\t\t\thttp.Error", "\t\t\t"+retryLine+"\n\t\t\thttp.Error",
).Replace(middlewareCommitted)

func TestMain(m *testing.M) {
	// The git settings of the user must not change the results.
	os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	// The tests must not write to the clipboard of the user.
	os.Setenv("SSH_TTY", "/dev/null")
	os.Exit(m.Run())
}

type app struct {
	*Model
	t   *testing.T
	dir string
}

// newApp starts the program on a branch with two commits and some uncommitted
// work.
func newApp(t *testing.T, w, h int) *app {
	t.Helper()
	a := &app{t: t, dir: t.TempDir()}
	a.git("init", "-q", "-b", "main")
	a.git("config", "user.name", "Mira Lindqvist")
	a.git("config", "user.email", "mira@example.com")
	a.write("config/default.yaml", "addr: \":8080\"\nstore:\n  path: ./data\n")
	a.write("internal/server/middleware.go", middlewareBefore)
	a.write("internal/throttle/throttle.go", "package throttle\n")
	a.git("add", "-A")
	a.git("commit", "-q", "-m", "Start")
	a.git("checkout", "-q", "-b", "feat/rate-limit")
	a.write("config/default.yaml", "addr: \":8080\"\nstore:\n  path: ./data\nlimits:\n  per_minute: 120\n")
	a.git("commit", "-q", "-a", "-m", "Read limits from config")
	a.write("internal/server/middleware.go", middlewareCommitted)
	a.git("rm", "-q", "internal/throttle/throttle.go")
	a.git("commit", "-q", "-a", "-m", "Use limiter in the server")
	a.write("internal/server/middleware.go", middlewareWork)
	a.write("docs/limits.md", "# Limits\n")
	a.start(w, h)
	return a
}

func (a *app) start(w, h int) {
	a.t.Helper()
	repo, err := git.Open(context.Background(), a.dir)
	if err != nil {
		a.t.Fatal(err)
	}
	a.Model = New(context.Background(), repo, Options{Theme: "dark"})
	a.steadyCursor = true
	a.after = func(time.Duration, tea.Msg) tea.Cmd { return nil }
	a.send(tea.WindowSizeMsg{Width: w, Height: h})
	a.run(a.Init())
	if a.snap == nil {
		a.t.Fatalf("the first load failed: %v", a.loadErr)
	}
}

func (a *app) git(args ...string) {
	a.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = a.dir
	if out, err := cmd.CombinedOutput(); err != nil {
		a.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (a *app) write(path, text string) {
	a.t.Helper()
	full := filepath.Join(a.dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		a.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		a.t.Fatal(err)
	}
}

func (a *app) send(msg tea.Msg) {
	_, cmd := a.Update(msg)
	a.run(cmd)
}

// run executes commands until there are none left. It drops the cursor blink,
// because that never ends.
func (a *app) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case nil, cursor.BlinkMsg:
	case tea.BatchMsg:
		for _, c := range msg {
			a.run(c)
		}
	default:
		a.send(msg)
	}
}

func (a *app) keys(keys ...string) {
	a.t.Helper()
	special := map[string]tea.KeyPressMsg{
		"enter": {Code: tea.KeyEnter}, "esc": {Code: tea.KeyEscape}, "tab": {Code: tea.KeyTab},
		"space": {Code: tea.KeySpace, Text: " "}, "ctrl+s": {Code: 's', Mod: tea.ModCtrl},
		"ctrl+d": {Code: 'd', Mod: tea.ModCtrl}, "down": {Code: tea.KeyDown}, "up": {Code: tea.KeyUp},
		"left": {Code: tea.KeyLeft}, "right": {Code: tea.KeyRight},
		"shift+left": {Code: tea.KeyLeft, Mod: tea.ModShift}, "shift+right": {Code: tea.KeyRight, Mod: tea.ModShift},
		"backspace": {Code: tea.KeyBackspace}, "ctrl+j": {Code: 'j', Mod: tea.ModCtrl},
		"shift+enter": {Code: tea.KeyEnter, Mod: tea.ModShift}, "alt+enter": {Code: tea.KeyEnter, Mod: tea.ModAlt},
	}
	for _, k := range keys {
		msg, ok := special[k]
		if !ok {
			msg = tea.KeyPressMsg{Code: []rune(k)[0], Text: k}
		}
		a.send(msg)
		a.View()
	}
}

// typed presses the key for each letter.
func (a *app) typed(text string) {
	a.t.Helper()
	for _, r := range text {
		if r == ' ' {
			a.keys("space")
		} else {
			a.keys(string(r))
		}
	}
}

func (a *app) screen() string {
	c := a.draw()
	var b strings.Builder
	for y := range c.h {
		line := ""
		for x := 0; x < c.w; x++ {
			if s, ok := c.styled[y]; ok && s.x == x {
				line += stripANSI(s.text)
				x += s.w - 1
				continue
			}
			line += c.at(x, y).text
		}
		b.WriteString(strings.TrimRight(line, " ") + "\n")
	}
	return b.String()
}

func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b {
			for i < len(s) && s[i] != 'm' {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func (a *app) want(parts ...string) {
	a.t.Helper()
	s := a.screen()
	for _, p := range parts {
		if !strings.Contains(s, p) {
			a.t.Errorf("the screen does not show %q:\n%s", p, s)
		}
	}
}

func (a *app) wantNot(parts ...string) {
	a.t.Helper()
	s := a.screen()
	for _, p := range parts {
		if strings.Contains(s, p) {
			a.t.Errorf("the screen shows %q:\n%s", p, s)
		}
	}
}

// goTo moves the cursor to the first line with this text.
func (a *app) goTo(text string) {
	a.t.Helper()
	for i, r := range a.rows.rows {
		if r.kind == rowLine && strings.Contains(a.doc.files[r.file].Hunks[r.hunk].Lines[r.line].Text, text) {
			a.focus = panelDiff
			a.moveTo(i)
			return
		}
	}
	a.t.Fatalf("no line contains %q", text)
}

func (a *app) comment(text string) {
	a.t.Helper()
	a.keys("c")
	if a.mode != modeEdit {
		a.t.Fatal("the editor is not open")
	}
	a.send(tea.PasteMsg{Content: text})
	a.keys("ctrl+s")
	if a.mode != modeNormal {
		a.t.Fatal("the editor did not close")
	}
}

func (a *app) locate(text string) (x, y int) {
	a.t.Helper()
	for y, line := range strings.Split(a.screen(), "\n") {
		if i := strings.Index(line, text); i >= 0 {
			return len([]rune(line[:i])), y
		}
	}
	a.t.Fatalf("the screen does not show %q:\n%s", text, a.screen())
	return 0, 0
}

func (a *app) click(text string) {
	a.t.Helper()
	x, y := a.locate(text)
	a.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	a.send(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	// The next click is not part of a double click.
	a.mouse.time = time.Time{}
}

func TestFirstScreen(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.want("feat/rate-limit  compared with  main", "● uncommitted shown", "4 files",
		"0 of 4 viewed  1 ", "2 ahead  2", "0 open  3", "Uncommitted, 2 files", "Use limiter in the server",
		"internal/server/middleware.go  +15 −4  ● 2 lines uncommitted", retryLine+"   uncommitted")
	if a.cursor != 0 || a.top != 0 {
		t.Errorf("cursor %d, top %d", a.cursor, a.top)
	}
}

func TestToggleUncommitted(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.keys("u")
	a.want("○ uncommitted hidden", "3 files")
	a.wantNot(retryLine, "limits.md")
	a.click("○ uncommitted hidden")
	a.want("● uncommitted shown", retryLine)
}

func TestCommitScopes(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.keys("2", "j")
	a.want("uncommitted   2 files", retryLine)
	a.wantNot("per_minute")
	a.keys("j", "j")
	a.want("Read limits from config", "Mira Lindqvist", "per_minute", "1 in commit")
	a.wantNot("withRateLimit")
	a.keys("esc")
	a.want("withRateLimit", "per_minute")
}

func TestCommentRoundTrip(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.goTo("Retry-After")
	a.comment("Round up.")
	a.want("Comment  line 15", "Round up.", "y copies 1 comment", "1 open")
	a.goTo("X-API-Key")
	a.keys("v", "j", "j")
	a.comment("Trim the key.")
	a.want("Comment  lines 25–27")
	a.goTo("return r.RemoteAddr")
	a.keys("f")
	a.want("⚑ Flag  line 28, no comment", "y copies 3 comments")

	// A new start of the program shows the same review.
	a.start(144, 60)
	a.want("Round up.", "Trim the key.", "3 open")

	// The agent changes one line and removes another block.
	text := strings.Replace(middlewareWork, retryLine, "retryAfter(w, wait)", 1)
	a.write("internal/server/middleware.go", text)
	a.send(tea.FocusMsg{})
	a.want("! Outdated comment  the code changed", "was 15  "+retryLine, "retryAfter(w, wait)")

	a.showNote(a.store.Data.Comments[0].ID)
	a.keys("r")
	a.want("✓ Resolved", "2 open, 1 resolved", "y copies 2 comments")
	a.keys("H")
	a.wantNot("✓ Resolved")
	d := a.markdown(a.store.Data.Comments)
	if d.Count != 2 || strings.Contains(d.Text, "Round up.") || !strings.Contains(d.Text, "At `internal/server/middleware.go` around lines 25-27: Trim the key.\n") {
		t.Errorf("bad Markdown:\n%s", d.Text)
	}
}

func TestEditAndDelete(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.goTo("Retry-After")
	a.comment("First text")
	a.keys("e")
	a.send(tea.PasteMsg{Content: " and more"})
	a.want("Edit comment")
	a.keys("esc")
	a.want("Press esc again to discard")
	a.keys("esc")
	a.want("First text")
	a.wantNot("and more")
	a.keys("x")
	a.want("Delete this comment?")
	a.keys("esc")
	a.want("First text")
	a.keys("x", "y")
	a.wantNot("First text")
	if len(a.store.Data.Comments) != 0 {
		t.Error("the comment is still in the store")
	}
}

func TestFlagToggleAndText(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.goTo("Retry-After")
	a.keys("f", "f")
	if n := len(a.store.Data.Comments); n != 0 {
		t.Fatalf("got %d comments, the second f must remove the flag", n)
	}
	a.keys("f")
	a.comment("Now with text")
	if c := a.store.Data.Comments; len(c) != 1 || c[0].Body != "Now with text" {
		t.Errorf("text for a flag must replace the flag: %+v", c)
	}
}

func TestFileAndReviewComments(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.keys("C")
	a.send(tea.PasteMsg{Content: "Explain this file"})
	a.keys("ctrl+s", "R")
	a.send(tea.PasteMsg{Content: "Good split"})
	a.keys("ctrl+s")
	a.want("Comment  whole file", "Comment  whole review", "Whole review", "Good split")
	a.keys("R")
	if !strings.Contains(a.screen(), "Edit comment") {
		t.Error("R must edit the review comment that exists")
	}
	a.keys("esc", "p")
	a.want("Review as Markdown", "Good split", "In `config/default.yaml`: Explain this file")
	a.keys("esc")
	a.wantNot("Review as Markdown")
}

func TestViewedFoldsUntilTheFileChanges(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.keys("space")
	a.want("✓ viewed", "1 viewed", "2 changed lines folded")
	if a.currentFile() != 1 {
		t.Errorf("the cursor is on file %d, want the next file", a.currentFile())
	}
	a.keys("[", "enter")
	a.want("per_minute")
	a.write("config/default.yaml", "addr: \":9090\"\n")
	a.send(tea.FocusMsg{})
	a.wantNot("✓ viewed")
}

func TestCommentOnCommitGoesToWorkTree(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.keys("2", "j", "j", "4") // the newest commit
	a.goTo("http.Error")
	a.comment("Use JSON")
	c := a.store.Data.Comments[0]
	if c.Commit != "" || c.Start != 16 {
		t.Errorf("the line is in the working tree at 16: %+v", c)
	}
	a.want("Use JSON")
	a.keys("esc")
	a.want("Use JSON", "Comment  line 16")
}

func TestCommentOnLineThatExistsOnlyInCommit(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.write("config/default.yaml", "addr: \":8080\"\nstore:\n  path: ./data\nlimits:\n  per_hour: 9\n")
	a.send(tea.FocusMsg{})
	a.keys("2", "G", "4")
	a.goTo("per_minute")
	a.comment("Too low")
	c := a.store.Data.Comments[0]
	if c.Commit == "" || c.Outdated {
		t.Fatalf("the comment must stay on the commit: %+v", c)
	}
	a.send(tea.FocusMsg{})
	a.want("Too low")
	a.keys("esc")
	if a.showNote(c.ID) {
		t.Error("the comment is not part of the branch view")
	}
	a.keys("3", "enter")
	if a.scope.commit != c.Commit {
		t.Error("enter must open the commit of the comment")
	}
	a.want("Comment  line 5")
	if d := a.markdown(a.store.Data.Comments); !strings.Contains(d.Text, "` around line 5, in commit ") {
		t.Errorf("bad Markdown:\n%s", d.Text)
	}
}

func TestMouseDragSelectsLines(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.goTo("X-API-Key")
	x, y := a.locate(`if k := r.Header`)
	a.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	a.send(tea.MouseMotionMsg{X: x, Y: y + 1, Button: tea.MouseLeft})
	a.send(tea.MouseMotionMsg{X: x, Y: y + 2, Button: tea.MouseLeft})
	a.send(tea.MouseReleaseMsg{X: x, Y: y + 2, Button: tea.MouseLeft})
	a.click("c comment")
	a.want("New comment  lines 25–27")
}

func TestMouseClicks(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.click("D throttle.go")
	if a.focus != panelFiles || a.doc.files[a.currentFile()].Path != "internal/throttle/throttle.go" {
		t.Error("a click on a file must select it")
	}
	a.click("Read limits from config")
	if a.scope.commit == "" {
		t.Error("a click on a commit must show it")
	}
	a.click("Every change on the branch")
	x, y := a.locate("path: ./data")
	for range 2 {
		a.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	}
	a.want("New comment  line 3")
}

func TestTopPanel(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 40)
	a.keys("L")
	a.want("Files 4  1 ", "Commits 2  2 ", "Comments 0  3 ", "internal/throttle/throttle.go", "All commits")
	a.click("Commits 2  2 ")
	a.want("Every change on the branch")
	a.keys("j", "j")
	a.want("Use limiter in the server")
}

func TestPanelKeys(t *testing.T) {
	t.Parallel()
	for _, width := range []int{40, 60, 100, 144} {
		a := newApp(t, width, 40)
		a.keys("R")
		a.send(tea.PasteMsg{Content: strings.Repeat("Some long text. ", 20)})
		a.keys("ctrl+s", "2", "G")
		for _, top := range []int{0, 1, 2, 3, 6, 12} {
			a.top = top
			for p := panelFiles; p <= panelDiff; p++ {
				a.keys(fmt.Sprint(p + 1))
				c := a.draw()
				blue := ""
				for i := range c.cells {
					if c.cells[i].bg == a.theme.blue {
						blue += c.cells[i].text
					}
				}
				if want := fmt.Sprintf(" %d ", p+1); a.focus != p || blue != want {
					t.Errorf("width %d, top %d: the blue key is %q, want %q", width, top, blue, want)
				}
			}
		}
	}

	a := newApp(t, 144, 40)
	area := a.layout().diff
	a.keys("1")
	a.send(tea.MouseClickMsg{X: area.x + area.w - 4, Y: area.y, Button: tea.MouseLeft})
	if a.focus != panelDiff || a.isViewed(a.doc.files[0]) {
		t.Error("a click on the 4 must only select the diff")
	}
}

func (a *app) lineAtCursor() string {
	r := a.rows.rows[a.cursor]
	if r.kind != rowLine {
		return ""
	}
	return a.doc.files[r.file].Hunks[r.hunk].Lines[r.line].Text
}

func TestFilterFiles(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	want := a.headings()
	a.keys("1", "/")
	a.typed("server .GO")
	a.want("Files  /server .GO", "No match")
	a.keys("backspace", "backspace")
	a.typed("go")
	a.want("Files  /server .go", "1 of 4", "middleware.go")
	a.wantNot("M default.yaml", "D throttle.go")
	if got := a.headings(); got != want {
		t.Errorf("the headings moved from %v to %v", want, got)
	}
	a.keys("enter")
	if f := a.doc.files[a.currentFile()].Path; f != "internal/server/middleware.go" || a.focus != panelFiles {
		t.Errorf("enter selected %s", f)
	}

	// The first letter replaces the last text.
	a.keys("/")
	a.typed("e")
	a.want("Files  /e", "3 of 4")
	a.typed("rot")
	a.keys("esc")
	a.want("0 of 4 viewed", "M default.yaml", "D throttle.go")
}

func TestFilterLimitsFileKeys(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	path := func() string { return a.doc.files[a.currentFile()].Path }
	a.keys("1", "/")
	a.typed("t")
	a.want("4 of 4")
	a.typed("er")
	a.want("2 of 4")
	a.keys("down", "down", "enter")
	if path() != "internal/throttle/throttle.go" {
		t.Errorf("the file is %s", path())
	}
	a.keys("k")
	if path() != "internal/server/middleware.go" {
		t.Errorf("the file is %s", path())
	}
	first := path()
	a.keys("4", "]")
	if path() != "internal/throttle/throttle.go" {
		t.Errorf("] went to %s", path())
	}
	a.keys("[")
	if path() != first {
		t.Errorf("[ went to %s, want %s", path(), first)
	}
}

func TestFilterCommits(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.keys("2", "/")
	a.typed("limits")
	a.want("Commits  /limits", "1 of 4", "Read limits from config")
	a.wantNot("Use limiter in the server", "Every change on the branch")
	a.keys("enter")
	if a.doc.commit == nil || a.doc.commit.Subject != "Read limits from config" {
		t.Error("enter must show the commit")
	}
	hash := a.doc.commit.Hash
	a.keys("esc")
	a.want("Use limiter in the server", "2 ahead")
	a.keys("esc")
	if !a.doc.whole {
		t.Error("the second esc must show all commits")
	}
	a.keys("/")
	a.typed(hash[:6])
	a.want("1 of 4", "Read limits from config")
}

func TestFilterComments(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.goTo("Retry-After")
	a.comment("Round up")
	a.goTo("X-API-Key")
	a.comment("Trim the key")
	a.keys("3", "/")
	a.typed("trim")
	a.want("Comments  /trim", "1 of 2")
	a.keys("enter", "r")
	if c := a.commentItems(); c[0].Resolved == c[1].Resolved {
		t.Error("r must resolve the comment that the filter shows")
	}
	a.keys("/")
	a.typed("nothing")
	a.keys("enter", "r")
	a.want("No comment here")
}

func TestSearchText(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 30)
	cursor, top := a.cursor, a.top
	a.keys("/")
	a.typed("LIMIT")
	a.want("/LIMIT", "no match")
	for range 5 {
		a.keys("backspace")
	}
	a.typed("ratelimit")
	a.want("/ratelimit", "1 of 2")
	if !strings.Contains(a.lineAtCursor(), "internal/ratelimit") {
		t.Errorf("the cursor is on %q", a.lineAtCursor())
	}
	a.keys("esc")
	if a.cursor != cursor || a.top != top {
		t.Errorf("esc went to %d, %d", a.cursor, a.top)
	}
	a.wantNot("  /ratelimit")

	a.keys("/")
	a.typed("ratelimit")
	a.keys("enter", "n")
	a.want("2 of 2")
	a.keys("n")
	a.want("1 of 2")
	a.keys("N")
	a.want("2 of 2")
	a.keys("j")
	a.want("2 lines")

	// A comment does not end the search.
	a.keys("n", "c")
	a.send(tea.PasteMsg{Content: "Check this"})
	a.keys("ctrl+s", "n")
	a.want("Check this", " of 2")
	a.keys("esc")
	a.wantNot("  /ratelimit")
	a.keys("n")
	if r := a.rows.rows[a.cursor]; r.kind != rowNote {
		t.Error("without a search, n must go to the next comment")
	}
}

func TestSearchOpensFoldedFiles(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	folded := func() bool { return a.isFolded(a.doc.files[0]) }
	a.keys("space")
	if !folded() {
		t.Fatal("a viewed file must be folded")
	}
	a.keys("/")
	a.typed("per_minute")
	a.want("1 of 1", "per_minute: 120")
	a.keys("esc")
	if !folded() {
		t.Error("esc must fold the file again")
	}
	a.keys("/")
	a.typed("limits")
	a.keys("enter")
	for range a.find.matches {
		if a.doc.files[a.currentFile()].Path != "config/default.yaml" {
			break
		}
		a.keys("n")
	}
	if !folded() {
		t.Error("the file must fold when the search leaves it")
	}
}

func TestSearchStaysAfterReload(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.keys("/")
	a.typed("retry-after")
	a.want("1 of 1")
	a.write("docs/limits.md", "# Limits\nRetry-After is in seconds.\n")
	a.send(tea.FocusMsg{})
	a.want("2 of 2")
	a.keys("enter", "n")
	a.want("1 of 2", "Retry-After is in seconds.")
}

func TestJumpKeys(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	path := func() string { return a.doc.files[a.currentFile()].Path }
	for _, k := range [][2]string{{"right", "left"}, {"l", "h"}, {"]", "["}} {
		a.keys("g", k[0], k[0])
		if path() != "internal/server/middleware.go" {
			t.Errorf("%s went to %s", k[0], path())
		}
		a.keys(k[1])
		if path() != "docs/limits.md" {
			t.Errorf("%s went to %s", k[1], path())
		}
	}
	a.keys("g", "d")
	if a.lineAtCursor() != "limits:" {
		t.Errorf("d went to %q", a.lineAtCursor())
	}
	a.keys("d", "D")
	if a.lineAtCursor() != "limits:" {
		t.Errorf("D went to %q", a.lineAtCursor())
	}
	a.click("→ next file")
	if path() != "docs/limits.md" {
		t.Errorf("the key hint went to %s", path())
	}
}

func TestJumpCommits(t *testing.T) {
	t.Parallel()
	for _, k := range [][2]string{{"shift+right", "shift+left"}, {".", ","}} {
		a := newApp(t, 144, 60)
		a.goTo("X-API-Key")
		a.keys(k[0])
		a.want("uncommitted   2 files")
		a.keys(k[0])
		a.want(", 1 of 2   2 files")
		if a.focus != panelDiff || a.doc.files[a.currentFile()].Path != "internal/server/middleware.go" {
			t.Errorf("%s must stay in the diff and in the file", k[0])
		}
		a.keys(k[0], k[0])
		a.want(", 2 of 2   1 file")
		a.keys(k[1])
		a.want(", 1 of 2   2 files")

		// The filter of the commits limits the jumps.
		a.keys("esc", "2", "s")
		a.typed("config")
		a.keys("enter", "4", "g")
		a.want(", 2 of 2   1 file")
		a.keys(k[1])
		a.want(", 2 of 2   1 file")
	}
}

func TestHelpHintStays(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 30)
	a.goTo("Retry-After")
	a.keys("f")
	for _, w := range []int{50, 70, 90, 110, 130, 144} {
		a.send(tea.WindowSizeMsg{Width: w, Height: 30})
		a.want("? help", "y copies 1 comment")
	}
}

func TestEnterSavesComment(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.goTo("Retry-After")
	a.keys("c")
	a.want("enter save   ctrl+j new line   esc cancel")
	a.send(tea.KeyboardEnhancementsMsg{Flags: 1})
	a.want("enter save   shift+enter new line   esc cancel")
	a.typed("one")
	a.keys("shift+enter")
	a.typed("two")
	a.keys("ctrl+j")
	a.typed("three")
	a.keys("alt+enter")
	a.click("shift+enter new line")
	a.send(tea.PasteMsg{Content: "four\nfive"})
	if a.mode != modeEdit {
		t.Fatal("a new line must not save the comment")
	}
	a.keys("enter")
	if a.mode != modeNormal || len(a.store.Data.Comments) != 1 {
		t.Fatalf("enter did not save: %v", a.store.Data.Comments)
	}
	if got := a.store.Data.Comments[0].Body; got != "one\ntwo\nthree\n\nfour\nfive" {
		t.Errorf("the comment is %q", got)
	}

	// Without text, enter closes the editor and changes nothing.
	a.goTo("X-API-Key")
	a.keys("c", "enter")
	if a.mode != modeNormal || len(a.store.Data.Comments) != 1 {
		t.Errorf("an empty comment was saved: %v", a.store.Data.Comments)
	}
	a.goTo("X-API-Key")
	a.keys("c")
	a.typed("k")
	a.keys("enter", "e", "backspace", "enter")
	a.want("The comment did not change")
	if c := a.store.Data.Comments; len(c) != 2 || c[1].Body != "k" {
		t.Errorf("the comments are %v", c)
	}
}

func TestFinder(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		find, text string
		start, end int
	}{
		{"retry", "w.Retry", 2, 7},
		{"Retry", "w.retry", -1, -1},
		{"é", "CAFÉ", 3, 5},
		{"ab", "aab", 1, 3},
		{"[a", "x{a[A", 3, 5},
		{"", "text", -1, -1},
		{"long", "lon", -1, -1},
	} {
		if start, end := newFinder(c.find).next(c.text, 0); start != c.start || end != c.end {
			t.Errorf("%q in %q is at %d to %d, want %d to %d", c.find, c.text, start, end, c.start, c.end)
		}
	}
}

func TestSizes(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.goTo("Retry-After")
	a.comment("Some long text that must break at the edge of a small window, and not run past it.")
	a.keys("e")
	for _, size := range [][2]int{{1, 1}, {20, 5}, {40, 10}, {60, 20}, {99, 24}, {300, 90}} {
		a.send(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for _, k := range []string{"", "esc", "?", "esc", "p", "j", "esc", "/", "e", "enter", "1", "/", "g", "enter", "4", "L", "G", "g", "n", "b", "esc", "3", "2", "1", "4"} {
			if k != "" {
				a.keys(k)
			}
			for i, line := range strings.Split(a.screen(), "\n") {
				if n := len([]rune(line)); n > size[0] {
					t.Fatalf("size %v after %q: row %d has %d cells", size, k, i, n)
				}
			}
		}
	}
}

func TestSmallWindowKeepsEditorInView(t *testing.T) {
	t.Parallel()
	a := newApp(t, 100, 20)
	a.goTo("Retry-After")
	a.keys("c")
	a.want("New comment  line 15", "enter save")
}

func TestControlCharactersAreVisible(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.write("docs/limits.md", "a\x1b[31mred\x07 \u202eabc\n")
	a.send(tea.FocusMsg{})
	a.want("a␛[31mred␇ �abc")
	if strings.Contains(a.draw().String(), "\x1b[31m") {
		t.Error("a code from the file reached the terminal")
	}
}

func TestLongLinesWrap(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.write("docs/limits.md", strings.Repeat("x", 250)+"END\n")
	a.send(tea.FocusMsg{})
	a.want("xEND")
	a.goTo("xEND")
	a.keys("j")
	if r := a.rows.rows[a.cursor]; r.kind != rowFile {
		t.Errorf("a wrapped line must be one stop, the cursor is on %+v", r)
	}
}

func TestSaveKeepsAnchorFromLoad(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.goTo("Retry-After")
	a.comment("Round up.")
	a.keys("e")
	a.write("internal/server/middleware.go", "// first line\n"+middlewareWork)
	a.send(tea.FocusMsg{})
	a.want("Edit comment")
	a.keys("ctrl+s")
	if c := a.store.Data.Comments[0]; c.Start != 16 || c.Outdated {
		t.Errorf("the comment must move with the code: %+v", c)
	}
}

func TestBasePicker(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.git("branch", "older", "HEAD~1")
	a.keys("b")
	a.want("Compare with", "older")
	a.keys("o", "l", "d", "enter")
	a.want("compared with  older")
	a.start(144, 60)
	a.want("compared with  older")
	a.git("branch", "-D", "older")
	a.start(144, 60)
	a.want("compared with  main", "The branch older is gone.")
}

func TestBasePickerOrder(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.git("branch", "earlier-base", "HEAD~1")
	a.git("branch", "unused")
	a.git("worktree", "add", "-q", "-b", "agent", filepath.Join(t.TempDir(), "agent-tree"))
	a.keys("b")
	a.typed("earlier")
	a.keys("enter", "b")
	a.want("compared with  earlier-base")
	var names []string
	for _, b := range a.picker.choices() {
		names = append(names, b.Name)
	}
	if want := []string{"main", "earlier-base", "agent", "unused"}; !slices.Equal(names, want) {
		t.Errorf("got the branches %v, want %v", names, want)
	}
	a.want("default · ", "selected · ", "worktree agent-tree · ")
}

func TestCommentSavedDuringReload(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.goTo("Retry-After")
	load := a.refresh()
	result := load()
	a.comment("Saved during the load")
	a.send(result)
	a.want("Saved during the load", "1 open")
}

func TestReviewCommentIsOnlyInBranchView(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.keys("R")
	a.send(tea.PasteMsg{Content: "First\nSecond"})
	a.keys("ctrl+s")
	a.want("Comment  whole review", "First Second")
	a.keys("2", "G")
	a.wantNot("Comment  whole review")
	a.keys("R")
	a.want("Edit comment  whole review")
}

// manyChanges adds commits that each add one file. It returns the number of
// commits on the branch.
func (a *app) manyChanges(n int) int {
	a.t.Helper()
	var b strings.Builder
	for i := range n {
		from := ""
		if i == 0 {
			from = "from refs/heads/feat/rate-limit^0\n"
		}
		msg, text := fmt.Sprintf("Commit %d\n", i), fmt.Sprintf("package p%d\n", i)
		fmt.Fprintf(&b, "commit refs/heads/many\ncommitter A <a@example.com> %d +0000\ndata %d\n%s%s", 1700000000+i, len(msg), msg, from)
		fmt.Fprintf(&b, "M 100644 inline many/d%02d/f%03d.go\ndata %d\n%s\n", i/10, i, len(text), text)
	}
	cmd := exec.Command("git", "fast-import", "--quiet")
	cmd.Dir, cmd.Stdin = a.dir, strings.NewReader(b.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		a.t.Fatalf("git fast-import: %v\n%s", err, out)
	}
	a.git("symbolic-ref", "HEAD", "refs/heads/many")
	a.git("reset", "-q")
	a.git("checkout", "-q", "--", "many")
	return n + 2
}

// headings returns the rows of the three list headings.
func (a *app) headings() [3]int {
	a.t.Helper()
	var out [3]int
	for i, title := range []string{"  Files  ", "  Commits  ", "  Comments  "} {
		_, out[i] = a.locate(title)
	}
	return out
}

func TestListsStayInPlace(t *testing.T) {
	t.Parallel()
	for _, height := range []int{24, 60} {
		a := newApp(t, 144, height)
		want := a.headings()
		a.keys("2")
		for range 3 {
			a.keys("j")
			if got := a.headings(); got != want {
				t.Errorf("height %d: the headings moved from %v to %v", height, want, got)
			}
		}
		a.keys("g", "4", "u")
		if got := a.headings(); got != want {
			t.Errorf("height %d: u moved the headings from %v to %v", height, want, got)
		}
		a.keys("u")
		a.goTo("X-API-Key")
		a.keys("f")
		if got := a.headings(); got != want {
			t.Errorf("height %d: a flag moved the headings from %v to %v", height, want, got)
		}
	}
}

func TestSections(t *testing.T) {
	t.Parallel()
	for _, height := range []int{12, 24, 60} {
		a := newApp(t, 144, height)
		for p, y := range a.headings() {
			a.keys(fmt.Sprint(p + 1))
			c := a.draw()
			if got := a.panelAt(y); got != panel(p) {
				t.Errorf("height %d: row %d is in panel %d, want %d", height, y, got, p)
			}
			if bg := c.at(0, y).bg; bg != a.theme.active {
				t.Errorf("height %d: the heading of panel %d has the background %06x", height, p, bg)
			}
			if p > 0 && c.at(0, y-1).bg != a.theme.bg {
				t.Errorf("height %d: there is no gap above panel %d", height, p)
			}
		}
		if y := a.headings()[0]; y != a.layout().diff.y {
			t.Errorf("the first heading is on row %d, and the diff starts on row %d", y, a.layout().diff.y)
		}
	}
}

func TestManyCommitsAndFiles(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 48)
	commits := a.manyChanges(120)
	a.start(144, 48)
	want := a.headings()
	a.want(fmt.Sprintf("%d ahead", commits), "▐")

	// The selected commit stays on the screen from the first to the last.
	a.keys("2")
	for i := range commits + 1 {
		a.keys("j")
		if i == 60 {
			a.want("Commit 60", "f060.go")
		}
	}
	a.want("Read limits from config", "per_minute")
	if got := a.headings(); got != want {
		t.Errorf("the headings moved from %v to %v", want, got)
	}
	if n := len(a.commitDocs); n > maxCommitDocs {
		t.Errorf("%d commits are in memory", n)
	}
	a.keys("g")
	a.want("Every change on the branch")

	// The folder of the first file on the screen stays in view.
	a.keys("1", "g")
	for a.doc.files[a.currentFile()].Path != "many/d05/f057.go" {
		a.keys("j")
	}
	a.lists[panelFiles].top += 4
	a.draw()
	_, y := a.locate("  Files  ")
	first := strings.Split(a.screen(), "\n")[y+1]
	if !strings.HasPrefix(first, "  many/d0") {
		t.Errorf("the first row of the list is %q, want a folder", first)
	}

	// The end of the scrollbar shows the last file.
	area := a.layout().diff
	x := area.x + area.w - 1
	a.send(tea.MouseClickMsg{X: x, Y: area.y, Button: tea.MouseLeft})
	a.send(tea.MouseMotionMsg{X: x, Y: area.y + area.h + 5, Button: tea.MouseLeft})
	a.send(tea.MouseReleaseMsg{X: x, Y: area.y + area.h + 5, Button: tea.MouseLeft})
	if a.top != len(a.rows.rows)-area.h {
		t.Errorf("top is %d of %d rows", a.top, len(a.rows.rows))
	}
	a.wantNot("X-API-Key")
}

func TestTopPanelColumnsContinue(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 48)
	a.manyChanges(100)
	a.start(144, 48)
	a.keys("L", "1", "g")
	for range 40 {
		a.keys("j")
	}
	current := a.currentFile()
	a.want(a.doc.files[current].Path, a.doc.files[current-1].Path, a.doc.files[current+1].Path)
	top := a.lists[panelFiles].top
	for i := top; i < top+2*a.layout().side.h-6; i++ {
		a.want(a.doc.files[i].Path)
	}
}

func TestFastMovesLoadOneCommitAtATime(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.manyChanges(20)
	a.start(144, 60)
	// The item before the first commit is the uncommitted work.
	a.keys("2", "j")
	shown := a.doc
	first := a.press("j")
	if first == nil {
		t.Fatal("the first commit must load")
	}
	loads := 0
	for range 10 {
		if a.press("j") != nil {
			loads++
		}
	}
	if loads != 0 {
		t.Errorf("%d more loads started", loads)
	}
	if a.doc != shown {
		t.Error("the document must not change before the commit is ready")
	}
	a.run(first)
	if a.doc.commit == nil || a.doc.commit.Hash != a.scope.commit {
		t.Error("the last selected commit must be on the screen")
	}
}

func TestScrollThumb(t *testing.T) {
	t.Parallel()
	for total := 11; total < 400; total += 7 {
		last := -1
		for top := 0; top <= total-10; top++ {
			pos, size := scrollThumb(10, total, 10, top)
			if pos < last || pos < 0 || pos+size > 10 {
				t.Fatalf("total %d, top %d: position %d, size %d", total, top, pos, size)
			}
			last = pos
		}
		if _, size := scrollThumb(10, total, 10, 0); last+size != 10 {
			t.Fatalf("total %d: the mark does not reach the end", total)
		}
	}
}

func TestNewCommentHasID(t *testing.T) {
	t.Parallel()
	if a, b := review.NewID(), review.NewID(); a == b || len(a) != 12 {
		t.Errorf("got %q and %q", a, b)
	}
}

// TestVeryLongLine opens a file with one long line, as minified code has.
func TestVeryLongLine(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.write("app.min.js", "var x;\n"+strings.Repeat("a=b(1);", 5000)+"\n")
	a.send(tea.FocusMsg{})
	a.want("app.min.js", "This line is too long to show in full.")
	a.keys("/")
	a.typed("=b")
	a.want("1 of 1")
}

// TestColorsOfLongLine uses a line with many colored parts. The time must not
// grow with the square of the length.
func TestColorsOfLongLine(t *testing.T) {
	t.Parallel()
	const parts = 300000
	line := make([]highlight.Span, parts)
	for i := range line {
		line[i].Text = "abc"
	}
	text := strings.Repeat("abc", parts)
	f := &docFile{File: &diff.File{Hunks: []diff.Hunk{{Lines: []diff.Line{{Kind: diff.Added, Text: text, New: 1}}}}}}
	start := time.Now()
	colors := f.lineColors(nil, [][]highlight.Span{line})
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("the colors needed %v", d)
	}
	if len(colors[0][0]) != parts {
		t.Errorf("got %d parts", len(colors[0][0]))
	}
}

// TestFocusLoadsOnlyChanges compares the snapshots: each load makes a new one.
func TestFocusLoadsOnlyChanges(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	// The state of a file is certain only some time after its last change.
	time.Sleep(2200 * time.Millisecond)
	a.send(tea.FocusMsg{})
	loads := func(name string, want bool, do func()) {
		t.Helper()
		before := a.snap
		do()
		if got := a.snap != before; got != want {
			t.Errorf("%s: load is %v, want %v", name, got, want)
		}
		if a.loading {
			t.Errorf("%s: the load did not end", name)
		}
	}
	focus := func() { a.send(tea.FocusMsg{}) }
	loads("no change", false, focus)
	a.goTo("Retry-After")
	a.comment("Round up")
	loads("own comment", false, focus)
	loads("ctrl+r", true, func() { a.send(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}) })
	loads("after ctrl+r", false, focus)

	// ctrl+r during the check must not get lost.
	loads("ctrl+r during the check", true, func() {
		check := a.check(false)
		a.send(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
		a.run(check)
	})
	focus()

	// A second program changes the review.
	b := &app{t: t, dir: a.dir}
	b.start(144, 60)
	b.goTo("X-API-Key")
	b.comment("Trim the key")
	loads("comment of a second program", true, focus)
	a.want("Trim the key")

	loads("edit", true, func() {
		a.write("internal/server/middleware.go", strings.Replace(middlewareWork, retryLine, "retryAfter(w, wait)", 1))
		focus()
	})
	a.want("retryAfter(w, wait)", "Outdated comment")
	loads("commit", true, func() {
		a.git("commit", "-q", "-a", "-m", "Use a helper")
		focus()
	})
	a.want("Use a helper")
}

// steps runs the commands of the first load, and calls each after each part of
// the outline.
func (a *app) steps(each func()) {
	a.t.Helper()
	msg := a.load()()
	for {
		o, ok := msg.(outlineMsg)
		if !ok {
			break
		}
		next := o.next
		o.next = nil
		a.send(o)
		each()
		msg = next()
	}
	a.send(msg)
}

// reviewFile returns the path of the saved review.
func (a *app) reviewFile() string {
	a.t.Helper()
	found, err := filepath.Glob(filepath.Join(a.dir, ".git/quickreview/branch-*.json"))
	if err != nil || len(found) != 1 {
		a.t.Fatalf("got the files %v, %v", found, err)
	}
	return found[0]
}

// again is the program before its first load, on the branch of a.
func (a *app) again() *app {
	a.t.Helper()
	repo, err := git.Open(context.Background(), a.dir)
	if err != nil {
		a.t.Fatal(err)
	}
	b := &app{t: a.t, dir: a.dir, Model: New(context.Background(), repo, Options{Theme: "dark"})}
	b.steadyCursor = true
	b.after = func(time.Duration, tea.Msg) tea.Cmd { return nil }
	b.send(tea.WindowSizeMsg{Width: a.width, Height: a.height})
	return b
}

// outline returns the first parts of the branch that a shows.
func (a *app) outline(detail git.Detail) outlineMsg {
	s := *a.snap
	s.Detail = detail
	bare := func(files []diff.File) []diff.File {
		out := slices.Clone(files)
		for i := range out {
			out[i].Hunks = nil
		}
		return out
	}
	s.All, s.Committed, s.Work, s.Since = bare(s.All), nil, bare(s.Work), nil
	if detail == git.DetailCommits {
		s.All, s.Work = nil, nil
	}
	return outlineMsg{snap: &s, docs: newDocuments(&s, keepParts{lines: smallPart}), store: a.store}
}

func TestOutlineKeepsPlaces(t *testing.T) {
	t.Parallel()
	for _, top := range []bool{false, true} {
		a := newApp(t, 144, 60)
		a.comment("Look here")
		b := a.again()
		b.settings.TopPanel = top
		b.send(a.outline(git.DetailCommits))
		b.want("feat/rate-limit  compared with  main", "reading the changes…")
		if !top {
			b.want("Use limiter in the server")
		}
		b.wantNot("No changes", "No changed files", "nothing uncommitted", "0 files", "Files 0")
		b.send(a.outline(git.DetailFiles))
		b.want("4 files  reading the changes…", "● uncommitted shown", "Reading the changes…", "middleware.go")
		b.wantNot("Empty file", "No changes", "0 of 4", "+0")
		names := []string{"limits.md", "Use limiter in the server", "1 open"}
		if top {
			names = names[:1]
		}
		before := map[string][2]int{}
		for _, n := range names {
			x, y := b.locate(n)
			before[n] = [2]int{x, y}
		}
		b.run(b.load())
		if b.partial() || b.doc.partial {
			t.Fatal("the diff is not there")
		}
		for _, n := range names {
			if x, y := b.locate(n); before[n] != [2]int{x, y} {
				t.Errorf("top panel %v: %q moved from %v to %v", top, n, before[n], [2]int{x, y})
			}
		}
		if b.cursor != 0 || b.top != 0 {
			t.Errorf("cursor %d, top %d", b.cursor, b.top)
		}
	}
}

func TestOutlineKeys(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 20)
	a.comment("Look here")
	raw, err := os.ReadFile(a.reviewFile())
	if err != nil {
		t.Fatal(err)
	}
	for _, focus := range []string{"1", "2", "3", "4"} {
		b := a.again()
		b.send(a.outline(git.DetailCommits))
		all := []string{"space", "c", "f", "C", "R", "e", "r", "x", "u", "b", "y", "Y", "p", "d", "D", "n", "N", "v", "J", "K", "H", "enter", "j", "k", "G", "g", "right", "left", "ctrl+d", "/", "esc", "tab"}
		b.keys(append([]string{focus}, all...)...)
		b.send(a.outline(git.DetailFiles))
		b.keys(append([]string{focus}, all...)...)
		for y := range b.height {
			b.send(tea.MouseClickMsg{X: 90, Y: y, Button: tea.MouseLeft})
			b.send(tea.MouseReleaseMsg{X: 90, Y: y, Button: tea.MouseLeft})
			b.send(tea.MouseWheelMsg{X: 90, Y: y, Button: tea.MouseWheelDown})
			b.View()
			if b.mode != modeNormal && b.mode != modeHelp {
				t.Fatalf("a click in row %d opened mode %d", y, b.mode)
			}
			b.mode = modeNormal
		}
	}
	if now, _ := os.ReadFile(a.reviewFile()); string(now) != string(raw) {
		t.Errorf("a key changed the review:\n%s", now)
	}

	// The diff opens at the file that the user selects.
	b := a.again()
	b.send(a.outline(git.DetailFiles))
	b.keys("1", "/")
	b.typed("middle")
	b.keys("enter")
	b.send(b.load()())
	if f := b.doc.files[b.currentFile()]; f.Path != "internal/server/middleware.go" || b.rows.rows[b.top].kind != rowFile {
		t.Errorf("the diff is at %s, row %d", f.Path, b.top)
	}

	// A commit opens before the rest of the diff is there.
	b = a.again()
	b.send(a.outline(git.DetailFiles))
	b.keys("2", "j", "j")
	b.want("Use limiter in the server", "2 in commit")
	b.keys("4", "j", "j", "j")
	line := b.cursor
	b.send(b.load()())
	if b.doc.commit == nil || b.cursor != line {
		t.Errorf("the cursor moved from %d to %d", line, b.cursor)
	}
}

func TestOutlineThenError(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 30)
	b := a.again()
	b.send(a.outline(git.DetailFiles))
	b.keys("2", "j", "/")
	b.loading = true
	b.send(loadedMsg{repo: b.repo, err: errors.New("the disk is gone")})
	b.want("Cannot show the changes", "the disk is gone")
	b.keys("j", "ctrl+r")
	b.send(tea.FocusMsg{})
	b.want("4 files")
}

func TestFirstLoadHasAllParts(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 30)
	b := a.again()
	b.steps(func() {
		b.want("feat/rate-limit", "reading the changes…")
		b.keys("1", "j")
	})
	b.want("0 of 4 viewed")
}

// watched is a program that is past its first check, with files that did not
// change recently.
func watched(t *testing.T) (a *app, tick func() bool) {
	t.Helper()
	a = newApp(t, 144, 60)
	time.Sleep(2200 * time.Millisecond)
	a.send(tea.FocusMsg{})
	return a, func() bool {
		before := a.snap
		a.send(tickMsg{a.watch.tick})
		if a.loading {
			t.Error("the load did not end")
		}
		return a.snap != before
	}
}

func TestScheduledChecks(t *testing.T) {
	t.Parallel()
	a, tick := watched(t)
	a.send(tea.WindowSizeMsg{Width: 144, Height: 24})
	if tick() || tick() {
		t.Error("a check without a change must not load")
	}
	a.goTo("Retry-After")
	screenY := a.cursor - a.top
	edited := strings.Replace(middlewareWork, "package server\n", "package server\n\n// One more line.\n", 1)
	a.write("internal/server/middleware.go", edited)
	if tick() || tick() {
		t.Error("the load must wait until the files stay the same")
	}
	time.Sleep(2200 * time.Millisecond)
	if !tick() {
		t.Error("the changes are not on the screen")
	}
	if l := a.lineAtCursor(); !strings.Contains(l, "Retry-After") || a.cursor-a.top != screenY {
		t.Errorf("the cursor is on %q, row %d, want row %d", l, a.cursor-a.top, screenY)
	}
	a.goTo("One more line.")
	if tick() {
		t.Error("the changes are already on the screen")
	}

	// A commit needs no wait after the second check.
	a.git("commit", "-q", "-a", "-m", "Say more")
	first, second := tick(), tick()
	if first || !second {
		t.Errorf("loads: %v, %v", first, second)
	}
	a.want("Say more")

	// An old tick has no effect.
	a.write("later.txt", "one\n")
	seen := a.watch.seen
	a.send(tickMsg{a.watch.tick - 1})
	if !a.watch.seen.Looks(seen) {
		t.Error("an old tick started a check")
	}
}

func TestScheduledCheckDoesNotWaitForever(t *testing.T) {
	t.Parallel()
	a, tick := watched(t)
	now := time.Now()
	a.now = func() time.Time { return now }
	loads := 0
	for i := range 11 {
		a.write("busy.txt", strings.Repeat("x\n", i+1))
		if tick() {
			loads++
		}
		now = now.Add(2 * time.Second)
	}
	if loads != 1 {
		t.Errorf("got %d loads in 20 seconds", loads)
	}
}

func TestScheduledCheckDoesNotDisturb(t *testing.T) {
	t.Parallel()
	a, tick := watched(t)
	a.goTo("Retry-After")
	a.write("later.txt", "one\n")
	time.Sleep(2200 * time.Millisecond)
	tick()
	for _, open := range []string{"c", "v", "?", "p", "/"} {
		a.keys(open)
		if tick() || tick() {
			t.Errorf("a load ran after %q", open)
		}
		a.keys("esc")
		if open == "p" {
			a.focus = panelDiff
		}
	}

	// The user starts a selection while the load runs.
	check := a.check(true)
	msg := check().(checkedMsg)
	load := a.checked(msg)
	if load == nil {
		t.Fatal("the check did not start a load")
	}
	a.keys("v")
	before := a.snap
	a.send(load())
	if a.snap != before || a.selection == nil || a.loading {
		t.Error("the load changed the diff during a selection")
	}
	a.keys("esc")
	if !tick() {
		t.Error("the changes got lost")
	}
	a.want("later.txt")
}

func TestScheduledCheckAfterError(t *testing.T) {
	t.Parallel()
	a, tick := watched(t)
	a.goTo("Retry-After")
	a.comment("Look here")
	path := a.reviewFile()
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	tick()
	tick()
	if !a.toast.isError {
		t.Fatal("the load did not fail")
	}
	serial := a.toastSerial
	tick()
	tick()
	if a.toastSerial != serial {
		t.Error("the same error shows again")
	}
	if err := os.WriteFile(path, good, 0o600); err != nil {
		t.Fatal(err)
	}
	a.git("commit", "-q", "-a", "-m", "After the error")
	tick()
	tick()
	a.want("After the error")
}

func TestTimeBetweenChecks(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 30)
	var got time.Duration
	a.after = func(d time.Duration, _ tea.Msg) tea.Cmd { got = d; return nil }
	for _, step := range []struct {
		blurred bool
		since   time.Time
		took    time.Duration
		want    time.Duration
	}{
		{false, time.Time{}, 50 * time.Millisecond, 2 * time.Second},
		{true, time.Time{}, 50 * time.Millisecond, 10 * time.Second},
		{true, time.Now(), 50 * time.Millisecond, 2 * time.Second},
		{false, time.Time{}, time.Second, 20 * time.Second},
	} {
		a.watch.blurred, a.watch.since, a.watch.took = step.blurred, step.since, step.took
		if a.nextTick(); got != step.want {
			t.Errorf("%+v: got %v", step, got)
		}
	}
}

// TestLargeFileStaysOpen changes a large file that the user opened.
func TestLargeFileStaysOpen(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 30)
	lines := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "line %d\n", i)
		}
		return b.String()
	}
	a.write("big.txt", lines(largeFile+100))
	a.send(tea.FocusMsg{})
	a.showFile(a.doc.byPath["big.txt"])
	a.want("folded, enter shows them")
	a.focus = panelDiff
	a.keys("enter")
	a.goTo("line 40")
	a.write("big.txt", lines(largeFile+200))
	a.send(tea.FocusMsg{})
	if l := a.lineAtCursor(); l != "line 40" {
		t.Errorf("the cursor is on %q", l)
	}
}

// TestShownText compares the short ways with the complete text.
func TestShownText(t *testing.T) {
	t.Parallel()
	texts := []string{
		"", "plain", "\tif x {\t// y", "a\x1b[31mb", "wide 漢字", "e\u0301 accent", "bad \xff\xfe bytes", "del\x7f", "\u202eback",
		"mix\t漢\t\x01\t" + strings.Repeat("ab\t漢e\u0301", 200), strings.Repeat("\u2028", 100), strings.Repeat("x", 500),
	}
	for _, text := range texts {
		full := clean(text)
		if got := cleanLen(text); got != len(full) {
			t.Errorf("%.20q: got the length %d, want %d", text, got, len(full))
		}
		if len(full) < len(text) {
			t.Errorf("%.20q: the text on the screen is shorter", text)
		}
		f := newDocFile(&diff.File{Hunks: []diff.Hunk{{Lines: []diff.Line{{Kind: diff.Added, Text: text, New: 1}}}}})
		if f.longest != len(full) {
			t.Errorf("%.20q: longest is %d", text, f.longest)
		}
		for limit := range len(full) + 10 {
			got := f.shown(0, 0, limit)
			if n := min(limit, len(full)); len(got) < n || got[:n] != full[:n] {
				t.Fatalf("%.20q, limit %d: got %q", text, limit, got)
			}
		}
	}
}

// TestRowsStaySmall protects the memory use on large branches.
func TestRowsStaySmall(t *testing.T) {
	t.Parallel()
	if n := unsafe.Sizeof(row{}); n > 40 {
		t.Errorf("a row has %d bytes", n)
	}
	if n := unsafe.Sizeof(diff.Line{}); n > 32 {
		t.Errorf("a line has %d bytes", n)
	}
}

// TestLargePartsLoadOnDemand uses a limit of zero lines, so that no part stays
// in memory.
func TestLargePartsLoadOnDemand(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.smallPart = 0
	a.send(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	if a.docs.committed != nil || a.docs.work != nil || a.snap.Committed != nil || a.snap.Work[0].Hunks != nil {
		t.Fatal("the parts are in memory")
	}
	a.want("Uncommitted, 2 files", "● uncommitted shown", retryLine)
	a.goTo("Retry-After")
	a.keys("u")
	a.want("○ uncommitted hidden", "3 files")
	a.wantNot(retryLine, "limits.md")
	if a.docs.committed == nil {
		t.Error("the part is not in memory after its load")
	}
	a.keys("u")
	a.want("● uncommitted shown", retryLine)
	a.keys("2", "g", "j")
	a.want("uncommitted   2 files", "limits.md", retryLine)

	// A load keeps the part on the screen, so that it does not flicker.
	a.write("docs/limits.md", "# Limits\n\nMore text.\n")
	msg := a.load()()
	a.send(msg)
	if a.docs.work == nil || a.partLoading {
		t.Error("the part on the screen needs a second load")
	}
	a.want("More text.")
	a.keys("4")
	a.comment("Say more")
	a.want("Say more")
}

func TestPartsWithFastKeys(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	reset := func() {
		a.scope, a.hideUncommitted = scope{}, false
		a.smallPart = 0
		a.send(a.load()())
		a.run(a.showScope())
	}
	press := func(k rune) tea.Cmd {
		_, cmd := a.Update(tea.KeyPressMsg{Code: k, Text: string(k)})
		return cmd
	}

	// Hide and show again before git is ready: the selection must stay.
	reset()
	load := press('u')
	press('u')
	a.goTo("Retry-After")
	a.keys("v")
	a.run(load)
	if a.selection == nil || a.doc != a.docs.all {
		t.Error("the late part changed the screen")
	}
	a.keys("esc")

	// Hide, then select the uncommitted changes before git is ready.
	reset()
	load = press('u')
	press('u')
	a.scope = scope{work: true}
	a.run(a.showScope())
	a.run(load)
	if a.doc != a.docs.work || a.docs.work == nil || a.partLoading {
		t.Error("the uncommitted changes are not on the screen")
	}

	// The branch changes before git is ready.
	reset()
	load = press('u')
	a.git("commit", "-q", "-a", "-m", "One more")
	a.smallPart = 0
	a.send(readBranch(a.ctx, a.repo, "", keepParts{}, nil))
	a.run(load)
	a.want("One more", "○ uncommitted hidden", retryLine)
	if a.doc != a.docs.committed || a.doc.at != a.snap.Head {
		t.Error("the committed changes are from the old commit")
	}

	// git cannot read the part.
	reset()
	press('u')
	a.partLoading = false
	a.send(partMsg{snap: a.snap, part: partCommitted, err: errors.New("the disk is gone")})
	a.want("the disk is gone", "● uncommitted shown")
}

func TestPartsAfterCommittingAll(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.smallPart = 0
	a.keys("u")
	a.git("add", "-A")
	a.git("commit", "-q", "-m", "All of it")
	a.send(tea.FocusMsg{})
	a.want("nothing uncommitted", "All of it", retryLine, "4 files")
}
