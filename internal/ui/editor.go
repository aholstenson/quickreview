package ui

import (
	"os"
	"os/exec"
	"strings"

	tea "charm.land/bubbletea/v2"

	"charm.land/bubbles/v2/textarea"
	"charm.land/lipgloss/v2"

	"github.com/aholstenson/quickreview/internal/review"
)

type editedMsg struct {
	path string
	err  error
}

// edit opens the editor for a comment. A comment that is not in the store is
// new.
func (m *Model) edit(c review.Comment) tea.Cmd {
	if m.mode == modePreview {
		m.mode = modeNormal
	}
	m.draft, m.draftBody = &c, c.Body
	m.editor = textarea.New()
	m.editor.Prompt = ""
	m.editor.ShowLineNumbers = false
	m.editor.CharLimit = 0
	m.editor.MaxWidth = 0
	m.editor.DynamicHeight = true
	m.editor.MinHeight = 3
	m.editor.MaxHeight = 12
	m.editor.MaxContentHeight = 2000
	m.styleEditor()
	m.mode, m.discardNext = modeEdit, false
	m.sizeEditor()
	m.editor.SetValue(c.Body)
	cmd := m.editor.Focus()
	m.rebuild()
	m.ensureVisible()
	return cmd
}

func (m *Model) styleEditor() {
	if m.draft == nil {
		return
	}
	base := lipgloss.NewStyle().Foreground(m.theme.text.color()).Background(m.theme.field.color())
	state := textarea.StyleState{
		Base: base, Text: base, CursorLine: base, EndOfBuffer: base, Prompt: base,
		Placeholder: base.Foreground(m.theme.faint.color()),
		Selection:   base.Background(m.theme.focus.color()),
	}
	s := m.editor.Styles()
	s.Focused, s.Blurred = state, state
	s.Cursor.Color = m.theme.text.color()
	s.Cursor.Blink = !m.steadyCursor
	m.editor.SetStyles(s)
}

func (m *Model) sizeEditor() {
	w := max(m.rowWidth-gutter-2, 10)
	if m.editor.Width() != w {
		m.editor.SetWidth(w)
	}
}

// editorRows is the height of the editor with the heading and the key hints.
func (m *Model) editorRows() int {
	if m.draft == nil {
		return 0
	}
	return m.editor.Height() + 2
}

func (m *Model) editorKey(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	discard := m.discardNext
	m.discardNext = false
	switch key {
	case "enter", "ctrl+s", "ctrl+enter", "super+enter":
		return m.saveDraft()
	case "shift+enter", "alt+enter", "ctrl+j":
		return m.newLine()
	case "ctrl+o":
		return m.openExternalEditor()
	case "esc", "ctrl+c":
		if m.editor.Value() == m.draftBody || strings.TrimSpace(m.editor.Value()) == "" || discard {
			m.closeEditor()
			return nil
		}
		m.discardNext = true
		return nil
	}
	return m.updateEditor(msg)
}

// newLine gives the text area its own key for a new line.
func (m *Model) newLine() tea.Cmd {
	return m.updateEditor(tea.KeyPressMsg{Code: tea.KeyEnter})
}

// newLineKey returns the key for a new line that works in this terminal. Some
// terminals send the same code for shift+enter and enter.
func (m *Model) newLineKey() string {
	if m.modifiedEnter {
		return "shift+enter"
	}
	return "ctrl+j"
}

func (m *Model) updateEditor(msg tea.Msg) tea.Cmd {
	before := m.editor.Height()
	var cmd tea.Cmd
	m.editor, cmd = m.editor.Update(msg)
	if m.editor.Height() != before {
		m.rebuild()
	}
	return cmd
}

func (m *Model) closeEditor() {
	id := m.draft.ID
	m.draft, m.mode, m.selection = nil, modeNormal, nil
	m.rebuild()
	m.showNote(id)
}

func (m *Model) saveDraft() tea.Cmd {
	body := strings.TrimSpace(m.editor.Value())
	c := *m.draft
	if body == "" {
		m.closeEditor()
		if c.Body != "" {
			return m.say("The comment did not change", "x deletes a comment.")
		}
		return nil
	}
	c.Body = body
	isNew := m.store.Data.Get(c.ID) == nil
	if isNew {
		c = m.anchor(c)
	}
	err := m.store.Update(func(d *review.Data) {
		// A load can move the comment while the user writes.
		if old := d.Get(c.ID); old != nil {
			old.Body = c.Body
			return
		}
		d.Put(c)
	})
	if err != nil {
		// The editor stays open, so that the text is not lost.
		return m.fail(err)
	}
	m.closeEditor()
	return nil
}

// openExternalEditor opens the text in the editor from the environment.
func (m *Model) openExternalEditor() tea.Cmd {
	name := os.Getenv("VISUAL")
	if name == "" {
		name = os.Getenv("EDITOR")
	}
	if name == "" {
		name = "vi"
	}
	f, err := os.CreateTemp("", "quickreview-*.md")
	if err != nil {
		return m.fail(err)
	}
	_, err = f.WriteString(m.editor.Value())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return m.fail(err)
	}
	// The variable can contain arguments, so a shell must read it.
	c := exec.Command("sh", "-c", name+` "$1"`, "sh", f.Name())
	return tea.ExecProcess(c, func(err error) tea.Msg { return editedMsg{f.Name(), err} })
}

func (m *Model) externalEditDone(msg editedMsg) tea.Cmd {
	defer os.Remove(msg.path)
	if m.draft == nil {
		return nil
	}
	if msg.err != nil {
		return m.fail(msg.err)
	}
	text, err := os.ReadFile(msg.path)
	if err != nil {
		return m.fail(err)
	}
	m.editor.SetValue(strings.TrimRight(string(text), "\n"))
	m.rebuild()
	return nil
}
