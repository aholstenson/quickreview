package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// rgb is a color as 0xRRGGBB.
type rgb uint32

type rect struct{ x, y, w, h int }

func (r rect) contains(x, y int) bool {
	return x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h
}

type cell struct {
	text string
	// width is 0 for the second half of a wide character.
	width  uint8
	bold   bool
	fg, bg rgb
}

// canvas is a grid of terminal cells. All views draw into one canvas, so that
// text can never move the text beside it.
type canvas struct {
	w, h  int
	cells []cell
	// styled has text that is already styled, by row. It replaces the cells
	// from x to x+w.
	styled map[int]styledText
}

type styledText struct {
	x, w int
	text string
}

func newCanvas(w, h int, fg, bg rgb) *canvas {
	c := &canvas{w: w, h: h, cells: make([]cell, w*h), styled: map[int]styledText{}}
	for i := range c.cells {
		c.cells[i] = cell{text: " ", width: 1, fg: fg, bg: bg}
	}
	return c
}

func (c *canvas) at(x, y int) *cell {
	if x < 0 || y < 0 || x >= c.w || y >= c.h {
		return nil
	}
	return &c.cells[y*c.w+x]
}

// fill clears an area and gives it a background.
func (c *canvas) fill(r rect, bg rgb) {
	for y := r.y; y < r.y+r.h; y++ {
		delete(c.styled, y)
		for x := r.x; x < r.x+r.w; x++ {
			if p := c.at(x, y); p != nil {
				c.release(x, y)
				*p = cell{text: " ", width: 1, fg: p.fg, bg: bg}
			}
		}
	}
}

// release clears the other half of a wide character before one half gets new
// text.
func (c *canvas) release(x, y int) {
	p := c.at(x, y)
	if p.width == 0 {
		if q := c.at(x-1, y); q != nil && q.width == 2 {
			q.text, q.width = " ", 1
		}
	}
	if p.width == 2 {
		if q := c.at(x+1, y); q != nil && q.width == 0 {
			q.text, q.width = " ", 1
		}
	}
}

// put writes text on the current background and returns the next x. It stops
// before maxX. The text must not contain control characters.
func (c *canvas) put(x, y, maxX int, s string, fg rgb, bold bool) int {
	maxX = min(maxX, c.w)
	for len(s) > 0 {
		cluster, w := nextCluster(s)
		s = s[len(cluster):]
		if w == 0 {
			continue
		}
		if x+w > maxX {
			return x
		}
		if p := c.at(x, y); p != nil {
			c.release(x, y)
			p.text, p.width, p.fg, p.bold = cluster, uint8(w), fg, bold
			if w == 2 {
				c.release(x+1, y)
				q := c.at(x+1, y)
				q.text, q.width, q.bg = "", 0, p.bg
			}
		}
		x += w
	}
	return x
}

// right writes text that ends before x and returns the x where it starts.
func (c *canvas) right(x, y int, s string, fg rgb, bold bool) int {
	start := x - ansi.StringWidth(s)
	c.put(start, y, x, s, fg, bold)
	return start
}

// block writes one line of text that is already styled. The text must be w
// cells wide.
func (c *canvas) block(x, y, w int, text string) {
	if y >= 0 && y < c.h {
		c.styled[y] = styledText{x, w, text}
	}
}

func nextCluster(s string) (string, int) {
	if s[0] < 0x80 && (len(s) == 1 || s[1] < 0x80) {
		return s[:1], 1
	}
	return ansi.FirstGraphemeCluster(s, ansi.GraphemeWidth)
}

// String returns the canvas with ANSI codes.
func (c *canvas) String() string {
	var b strings.Builder
	b.Grow(c.w * c.h * 3)
	for y := range c.h {
		if y > 0 {
			b.WriteByte('\n')
		}
		raw, hasRaw := c.styled[y]
		var last cell
		started := false
		for x := 0; x < c.w; x++ {
			if hasRaw && x == raw.x {
				b.WriteString("\x1b[m")
				b.WriteString(raw.text)
				started = false
				x += raw.w - 1
				continue
			}
			p := &c.cells[y*c.w+x]
			if p.width == 0 {
				continue
			}
			if !started || p.fg != last.fg || p.bg != last.bg || p.bold != last.bold {
				weight := 22
				if p.bold {
					weight = 1
				}
				fmt.Fprintf(&b, "\x1b[%d;38;2;%d;%d;%d;48;2;%d;%d;%dm", weight,
					p.fg>>16, p.fg>>8&0xff, p.fg&0xff, p.bg>>16, p.bg>>8&0xff, p.bg&0xff)
				last, started = *p, true
			}
			b.WriteString(p.text)
		}
		b.WriteString("\x1b[m")
	}
	return b.String()
}
