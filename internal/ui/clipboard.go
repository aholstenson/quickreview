package ui

import (
	"os"
	"os/exec"
	"runtime"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/aholstenson/quickreview/internal/git"
	"github.com/aholstenson/quickreview/internal/review"
)

// copiedMsg tells that the text went to the system clipboard. When direct is
// false, the terminal must do it, and the program cannot know if it did.
type copiedMsg struct {
	comments []review.Comment
	direct   bool
	// seen is the state of the branch that the user reviewed.
	seen *git.Snapshot
}

// copyText puts text on the clipboard. It uses the clipboard program of the
// system, because many terminals block the clipboard code by default. In an SSH
// session only the terminal can reach the clipboard of the user.
func copyText(text string, comments []review.Comment, seen *git.Snapshot) tea.Cmd {
	return func() tea.Msg {
		if c := clipboardCommand(); c != nil {
			c.Stdin = strings.NewReader(text)
			if c.Run() == nil {
				return copiedMsg{comments, true, seen}
			}
		}
		return tea.BatchMsg{
			tea.SetClipboard(text),
			func() tea.Msg { return copiedMsg{comments, false, seen} },
		}
	}
}

func clipboardCommand() *exec.Cmd {
	if os.Getenv("SSH_TTY") != "" || os.Getenv("SSH_CONNECTION") != "" {
		return nil
	}
	var options [][]string
	switch {
	case runtime.GOOS == "darwin":
		options = [][]string{{"pbcopy"}}
	case runtime.GOOS == "windows":
		options = [][]string{{"clip.exe"}}
	case os.Getenv("WAYLAND_DISPLAY") != "":
		options = [][]string{{"wl-copy"}}
	case os.Getenv("DISPLAY") != "":
		options = [][]string{{"xclip", "-selection", "clipboard"}, {"xsel", "--input", "--clipboard"}}
	}
	for _, o := range options {
		if path, err := exec.LookPath(o[0]); err == nil {
			c := exec.Command(path, o[1:]...)
			// pbcopy reads the text as ASCII when no locale is set.
			c.Env = append(os.Environ(), "LC_CTYPE=UTF-8")
			return c
		}
	}
	return nil
}
