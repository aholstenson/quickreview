package ui

import (
	"cmp"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/aholstenson/quickreview/internal/diff"
	"github.com/aholstenson/quickreview/internal/git"
	"github.com/aholstenson/quickreview/internal/review"
)

// openedMsg tells that the editor for a file closed.
type openedMsg struct{ err error }

// editorName returns the editor from the environment. The text can contain
// arguments.
func editorName() string {
	return cmp.Or(strings.TrimSpace(os.Getenv("VISUAL")), strings.TrimSpace(os.Getenv("EDITOR")), "vi")
}

// editorCommand makes a command that opens the editor.
func editorCommand(args ...string) *exec.Cmd {
	// The name can contain arguments, so a shell must read it.
	return exec.Command("sh", append([]string{"-c", editorName() + ` "$@"`, "sh"}, args...)...)
}

// lineArgs returns the arguments that open a file at a line. Most editors
// understand the form of vi.
func lineArgs(editor, file string, line int) []string {
	at := fmt.Sprintf("%s:%d", file, line)
	switch name := path.Base(program(editor)); name {
	case "code", "code-insiders", "codium", "vscodium", "cursor", "windsurf":
		return []string{"--goto", at}
	case "hx", "helix", "subl", "sublime_text", "zed", "zeditor":
		return []string{at}
	case "mate":
		return []string{"--line", fmt.Sprint(line), file}
	case "idea", "goland", "pycharm", "webstorm", "phpstorm", "rubymine", "clion", "rider", "rustrover":
		return []string{"--line", fmt.Sprint(line), file}
	}
	return []string{fmt.Sprintf("+%d", line), file}
}

// program returns the first word of a shell command.
func program(command string) string {
	var b strings.Builder
	var quote rune
	escaped := false
	for _, r := range strings.TrimSpace(command) {
		switch {
		case escaped:
			b.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			escaped = true
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '"' || r == '\''):
			quote = r
		case quote == 0 && (r == ' ' || r == '\t'):
			return b.String()
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// openFile opens the file under the cursor in the editor of the user.
func (m *Model) openFile() tea.Cmd {
	name, line, ok := m.fileAtCursor()
	if !ok {
		return m.say("No file here", "Move to a line or a file to open it.")
	}
	if !m.repo.OnDisk() {
		return m.say("Cannot open "+clean(name), "The branch "+clean(m.snap.Branch)+" is not checked out.")
	}
	full := filepath.Join(m.repo.Root, filepath.FromSlash(name))
	if info, err := os.Stat(full); err != nil || info.IsDir() {
		return m.say("Cannot open "+clean(name), "The file is not on disk now.")
	}
	m.selection = nil
	return tea.ExecProcess(editorCommand(lineArgs(editorName(), full, line)...), func(err error) tea.Msg { return openedMsg{err} })
}

// opened looks for the changes that the user made in the editor.
func (m *Model) opened(msg openedMsg) tea.Cmd {
	if msg.err != nil {
		return tea.Batch(m.fail(fmt.Errorf("the editor %q failed: %w", editorName(), msg.err)), m.check(false))
	}
	return m.check(false)
}

// fileAtCursor returns the file under the cursor, and the line in the version
// on disk.
func (m *Model) fileAtCursor() (name string, line int, ok bool) {
	if m.cursor >= len(m.rows.rows) {
		return "", 0, false
	}
	r := m.rows.rows[m.cursor]
	f := m.fileOf(r)
	if f == nil {
		return "", 0, false
	}
	hunk, at, ok := f.nearestNew(int(r.hunk), int(r.line))
	if !ok {
		return f.Path, 1, true
	}
	line = int(f.Hunks[hunk].Lines[at].New)
	if m.doc.newRev == git.WorkTree {
		return f.Path, line, true
	}
	// Later changes can move the line, and rename the file.
	c := review.Reanchor([]review.Comment{review.OnDiffLines(f.File, hunk, at, at)}, source(m.ctx, m.repo, m.snap, nil))[0]
	if !c.Outdated {
		line = c.Start
	}
	return c.Path, line, true
}

// nearestNew returns the nearest line that is in the new version of the file.
// Without a line it starts at the first change.
func (f *docFile) nearestNew(hunk, line int) (int, int, bool) {
	if len(f.Hunks) == 0 {
		return 0, 0, false
	}
	if hunk < 0 {
		hunk, line = 0, 0
		for i, l := range f.Hunks[0].Lines {
			if l.Kind != diff.Context {
				line = i
				break
			}
		}
	}
	lines := f.Hunks[hunk].Lines
	// The header of a hunk is before its first line.
	for i := max(line, 0); i < len(lines); i++ {
		if lines[i].New > 0 {
			return hunk, i, true
		}
	}
	for i := min(line, len(lines)) - 1; i >= 0; i-- {
		if lines[i].New > 0 {
			return hunk, i, true
		}
	}
	return 0, 0, false
}
