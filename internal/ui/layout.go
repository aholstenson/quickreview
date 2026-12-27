package ui

const (
	defaultSideWidth = 38
	defaultTopHeight = 7
	minSideWidth     = 26
	minTopHeight     = 5
	// minDiffWidth is the smallest diff that can have a column beside it.
	minDiffWidth = 60
)

type layout struct {
	// top is true when the panels are above the diff.
	top  bool
	side rect
	diff rect
}

// layout returns the areas of the screen. The first row is the title bar and
// the last row has the key hints.
func (m *Model) layout() layout {
	body := rect{0, 1, m.width, max(m.height-2, 0)}
	w := m.settings.SideWidth
	if w == 0 {
		w = defaultSideWidth
	}
	w = max(minSideWidth, min(w, m.width/2))
	if m.settings.TopPanel || m.width < w+minDiffWidth {
		h := m.settings.TopHeight
		if h == 0 {
			h = defaultTopHeight
		}
		h = min(max(minTopHeight, h), body.h/2)
		return layout{
			top:  true,
			side: rect{0, body.y, body.w, h},
			diff: rect{0, body.y + h, body.w, body.h - h},
		}
	}
	return layout{
		side: rect{0, body.y, w, body.h},
		diff: rect{w + 1, body.y, body.w - w - 1, body.h},
	}
}

func (m *Model) resizePanel(dir int) {
	l := m.layout()
	if l.top {
		m.settings.TopHeight = max(minTopHeight, min(l.side.h+dir, m.height/2-1))
	} else {
		m.settings.SideWidth = max(minSideWidth, min(l.side.w+2*dir, m.width/2, m.width-minDiffWidth))
	}
	m.settings.save()
	m.rebuild()
}

// columnParts divides the rows of the column. The files get half of the rows,
// and the commits and the comments get a quarter each.
func columnParts(total int) []int {
	quarter := (total + 1) / 4
	return []int{total - 2*quarter, quarter, quarter}
}

// borrow changes the parts so that a list that is too long gets the rows that
// the other lists do not need. The sum of the parts stays the same.
func borrow(needs, parts []int) []int {
	short, spare := make([]int, len(needs)), make([]int, len(needs))
	missing, free := 0, 0
	for i, n := range needs {
		short[i], spare[i] = max(n-parts[i], 0), max(parts[i]-n, 0)
		missing += short[i]
		free += spare[i]
	}
	moved := min(missing, free)
	get, give := share(short, moved), share(spare, moved)
	out := make([]int, len(needs))
	for i := range needs {
		out[i] = parts[i] + get[i] - give[i]
	}
	return out
}

// share divides rows between lists. A list that needs less than its part gives
// the remainder to the other lists.
func share(needs []int, total int) []int {
	out := make([]int, len(needs))
	open := len(needs)
	done := make([]bool, len(needs))
	for open > 0 {
		part, changed := total/open, false
		for i, n := range needs {
			if !done[i] && n <= part {
				out[i], done[i], changed = n, true, true
				total -= n
				open--
			}
		}
		if changed {
			continue
		}
		for i := range needs {
			if !done[i] {
				out[i] = total / open
				total -= out[i]
				open--
			}
		}
		break
	}
	return out
}
