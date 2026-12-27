package ui

import (
	"image/color"

	"github.com/aholstenson/quickreview/internal/diff"
	"github.com/aholstenson/quickreview/internal/highlight"
)

// theme gives each color one meaning: blue is the focus, pink is a comment of
// the user, amber is work that is not committed, and teal is text that the user
// looks for.
type theme struct {
	bg, field, bar             rgb
	heading, keycap            rgb
	active, focus, cursor      rgb
	text, soft, faint          rgb
	blue, pink, amber          rgb
	teal, match                rgb
	green, red                 rgb
	added, removed             rgb
	addedCursor, removedCursor rgb
	// The words are the changed parts of a line.
	addedWord, removedWord             rgb
	addedWordCursor, removedWordCursor rgb
	keyword, str, fn, number           rgb
}

var darkTheme = theme{
	bg: 0x17171c, field: 0x1f1f26, bar: 0x2a2a34,
	heading: 0x363643, keycap: 0x505064,
	active: 0x3c5488, focus: 0x2d3d5e, cursor: 0x272832,
	text: 0xdedee6, soft: 0xb0b0be, faint: 0x9292a2,
	blue: 0x8ab0ff, pink: 0xf09ac6, amber: 0xe3ae5c,
	teal: 0x7fd3d8, match: 0x1d5f68,
	green: 0x7fcf9a, red: 0xf0908c,
	added: 0x1b3026, removed: 0x3b2327,
	addedCursor: 0x28455a, removedCursor: 0x4a3150,
	addedWord: 0x25533a, removedWord: 0x6b3038,
	addedWordCursor: 0x2a6063, removedWordCursor: 0x78405f,
	keyword: 0xc0a8f0, str: 0x93cfc0, fn: 0xa9c7f5, number: 0xe0b890,
}

var lightTheme = theme{
	bg: 0xfbfbfc, field: 0xf0f0f4, bar: 0xe4e4eb,
	heading: 0xd6d6e1, keycap: 0xbcbccd,
	active: 0xb0c8f8, focus: 0xc9d9fa, cursor: 0xe7e8f0,
	text: 0x22222a, soft: 0x4a4a55, faint: 0x5f5f6c,
	blue: 0x2353b8, pink: 0xa01f61, amber: 0x7d4e00,
	teal: 0x0b616b, match: 0x9fdce2,
	green: 0x17613a, red: 0xa02a27,
	added: 0xdcf2e3, removed: 0xfae0de,
	addedCursor: 0xbfe0ea, removedCursor: 0xe6cfe4,
	addedWord: 0xa9e0ba, removedWord: 0xf5b9b5,
	addedWordCursor: 0x8fd0c4, removedWordCursor: 0xeaaabf,
	keyword: 0x6a3fb8, str: 0x13604f, fn: 0x24528f, number: 0x7f4710,
}

func (t *theme) class(c highlight.Class) rgb {
	switch c {
	case highlight.Keyword:
		return t.keyword
	case highlight.String:
		return t.str
	case highlight.Number:
		return t.number
	case highlight.Function:
		return t.fn
	case highlight.Comment:
		return t.faint
	case highlight.Punctuation:
		return t.soft
	}
	return t.text
}

// line returns the background of a diff line.
func (t *theme) line(kind diff.Kind, selected bool) rgb {
	switch {
	case kind == diff.Added && selected:
		return t.addedCursor
	case kind == diff.Added:
		return t.added
	case kind == diff.Removed && selected:
		return t.removedCursor
	case kind == diff.Removed:
		return t.removed
	case selected:
		return t.focus
	}
	return t.bg
}

// word returns the background of a changed part of a diff line.
func (t *theme) word(kind diff.Kind, selected bool) rgb {
	switch {
	case kind == diff.Added && selected:
		return t.addedWordCursor
	case kind == diff.Added:
		return t.addedWord
	case selected:
		return t.removedWordCursor
	}
	return t.removedWord
}

func (t *theme) status(s diff.Status) rgb {
	switch s {
	case diff.StatusAdded, diff.StatusCopied:
		return t.green
	case diff.StatusDeleted:
		return t.red
	}
	return t.soft
}

func (c rgb) color() color.Color {
	return color.RGBA{uint8(c >> 16), uint8(c >> 8), uint8(c), 0xff}
}
