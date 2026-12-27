package ui

import (
	"strings"
	"testing"
)

// colored returns the text with a background on the screen, in one string for
// each row that has such text.
func (a *app) colored(bg rgb) []string {
	c := a.draw()
	var out []string
	for y := range c.h {
		var b strings.Builder
		for x := range c.w {
			if p := c.at(x, y); p.bg == bg {
				b.WriteString(p.text)
			}
		}
		if b.Len() > 0 {
			out = append(out, b.String())
		}
	}
	return out
}

func TestChangedWordsAreMarked(t *testing.T) {
	t.Parallel()
	a := newApp(t, 144, 60)
	a.write("config/default.yaml", "addr: \":9090\"\nstore:\n\t\tpath: ./data\n")
	a.git("commit", "-q", "-a", "-m", "Change the port")
	a.start(144, 60)
	a.keys("j")
	a.goTo("Retry-After")
	old, new := strings.Join(a.colored(darkTheme.removedWord), "|"), strings.Join(a.colored(darkTheme.addedWord), "|")
	if want := "8080|  "; !strings.HasPrefix(old, want) {
		t.Errorf("removed words: got %q, want the start %q", old, want)
	}
	// The tabs are as wide as on the screen.
	if want := "9090|        "; !strings.HasPrefix(new, want) {
		t.Errorf("added words: got %q, want the start %q", new, want)
	}
	if !strings.Contains(old, "throttle") || !strings.Contains(new, "ratelimit") {
		t.Errorf("the changed import has no marks: %q, %q", old, new)
	}
	a.goTo(":9090")
	if got := a.colored(darkTheme.addedWordCursor); len(got) != 1 || got[0] != "9090" {
		t.Errorf("the line with the cursor has the marks %q", got)
	}
}

// TestChangedWordsOfLongLine checks the marks on the second row of a line.
func TestChangedWordsOfLongLine(t *testing.T) {
	t.Parallel()
	a := newApp(t, 100, 40)
	long := strings.Repeat("word ", 30)
	a.write("config/default.yaml", long+"old\n")
	a.git("commit", "-q", "-a", "-m", "Long")
	a.git("branch", "-f", "main")
	a.write("config/default.yaml", long+"new\n")
	a.start(100, 40)
	if got := a.colored(darkTheme.addedWord); len(got) == 0 || got[0] != "new" {
		t.Errorf("got the marks %q", got)
	}
}
