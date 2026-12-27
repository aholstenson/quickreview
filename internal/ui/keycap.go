package ui

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
)

const (
	keycapWidth = 3
	// keycapRoom is the width of a keycap and the gap before it.
	keycapRoom = keycapWidth + 1
)

// drawKeycap draws the number key of a panel, and returns the next x. The
// background shows that the number is a key and not a count. It is blue when
// the panel has the focus.
func (m *Model) drawKeycap(c *canvas, x, y int, p panel) int {
	t := m.theme
	color, bg := t.text, t.keycap
	if m.focus == p {
		color, bg = t.bg, t.blue
	}
	end := c.put(x, y, x+keycapWidth, fmt.Sprintf(" %d ", p+1), color, true)
	for i := x; i < end; i++ {
		if cell := c.at(i, y); cell != nil {
			cell.bg = bg
		}
	}
	m.onClick(rect{x, y, keycapWidth, 1}, func() tea.Cmd { m.setFocus(p); return nil })
	return end
}
