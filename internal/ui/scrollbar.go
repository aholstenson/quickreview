package ui

import tea "charm.land/bubbletea/v2"

// scrollThumb returns the position and the size of the mark in a scrollbar. The
// mark touches an end of the bar only when the content is at that end.
func scrollThumb(height, total, visible, top int) (pos, size int) {
	size = max(1, height*visible/total)
	room := height - size
	last := total - visible
	pos = (top*room + last/2) / last
	if top > 0 && room > 1 {
		pos = max(pos, 1)
	}
	if top < last && room > 1 {
		pos = min(pos, room-1)
	}
	return max(0, min(pos, room)), size
}

// drawScrollbar shows the position in the last column of an area, when the
// content does not fit. The user can click it or drag it.
func (m *Model) drawScrollbar(c *canvas, area rect, total, visible, top int, set func(top int)) {
	if total <= visible || area.h < 2 {
		return
	}
	x := area.x + area.w - 1
	pos, size := scrollThumb(area.h, total, visible, top)
	for y := range size {
		c.put(x, area.y+pos+y, c.w, "▐", m.theme.faint, false)
	}
	bar := rect{x, area.y, 1, area.h}
	m.onClick(bar, func() tea.Cmd {
		// Keep the mark under the pointer when the drag starts on it.
		grip := m.mouse.y - area.y - pos
		if grip < 0 || grip >= size {
			grip = size / 2
		}
		room := max(area.h-size, 1)
		m.mouse.scroll = func(y int) {
			at := max(0, min(y-area.y-grip, room))
			set(at * (total - visible) / room)
		}
		if m.mouse.y-area.y-pos != grip {
			m.mouse.scroll(m.mouse.y)
		}
		return nil
	})
}
