package diff

import (
	"unicode"
	"unicode/utf8"
)

// Span is a part of a line, in bytes.
type Span struct{ From, To int }

const (
	// minSimilar is the part of the text that two lines must have in common to
	// be versions of the same line. Marks in lines with less in common do not
	// help the reader.
	minSimilar = 0.5
	// maxPairWork limits the time to find the lines that belong together.
	maxPairWork = 2_000_000
	// maxWordEdits limits the time to compare two lines.
	maxWordEdits = 400
)

// ChangedWords finds the words that changed in one block of a diff. removed and
// added are the lines of the block. The results have the changed parts of each
// line. A line has no parts when it is not a new version of a different line.
func ChangedWords(removed, added []string) (old, new [][]Span) {
	old, new = make([][]Span, len(removed)), make([][]Span, len(added))
	if len(removed) == 0 || len(added) == 0 {
		return old, new
	}
	w := wordIndex{ids: map[string]int32{}}
	a, b := w.lines(removed), w.lines(added)
	for _, p := range w.pairLines(a, b) {
		x, y := &a[p[0]], &b[p[1]]
		same, ok := match(x.ids, y.ids, maxWordEdits)
		if !ok {
			continue
		}
		sameX, sameY := make([]bool, len(x.ids)), make([]bool, len(y.ids))
		for _, s := range same {
			sameX[s[0]], sameY[s[1]] = true, true
		}
		old[p[0]], new[p[1]] = w.changed(x, sameX), w.changed(y, sameY)
	}
	return old, new
}

// wordIndex gives each different word a number.
type wordIndex struct {
	ids map[string]int32
	// weight has the length of each word by its number, or 0 for spaces.
	weight []int
}

// wordLine is a line as a list of words. The word i starts at the byte at[i].
type wordLine struct {
	ids    []int32
	at     []int
	weight int
}

func (w *wordIndex) lines(texts []string) []wordLine {
	out := make([]wordLine, len(texts))
	for i, text := range texts {
		l := &out[i]
		for at := 0; at < len(text); {
			n, space := nextWord(text[at:])
			word := text[at : at+n]
			id, ok := w.ids[word]
			if !ok {
				id = int32(len(w.weight))
				w.ids[word] = id
				if space {
					n = 0
				}
				w.weight = append(w.weight, n)
			}
			l.ids, l.at = append(l.ids, id), append(l.at, at)
			l.weight += w.weight[id]
			at += len(word)
		}
		l.at = append(l.at, len(text))
	}
	return out
}

// nextWord returns the length of the word at the start of s. A word is a name,
// a number, some spaces, or one other character.
func nextWord(s string) (n int, space bool) {
	first, size := utf8.DecodeRuneInString(s)
	class := unicode.IsSpace
	switch {
	case unicode.IsSpace(first):
	case isWordRune(first):
		class = isWordRune
	default:
		// The marks after a character belong to it.
		class = unicode.IsMark
	}
	n = size
	for n < len(s) {
		r, size := utf8.DecodeRuneInString(s[n:])
		if !class(r) {
			break
		}
		n += size
	}
	return n, unicode.IsSpace(first)
}

func isWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)
}

// pairLines returns the lines that are versions of the same line. The pairs
// have the same order in a and b.
func (w *wordIndex) pairLines(a, b []wordLine) [][2]int {
	var pairs [][2]int
	left := make([]int, len(w.weight))
	words := 0
	for i := range b {
		words += len(b[i].ids) + 1
	}
	if words*len(a) > maxPairWork {
		if len(a) != len(b) {
			return nil
		}
		for i := range a {
			if w.similar(&a[i], &b[i], left) >= minSimilar {
				pairs = append(pairs, [2]int{i, i})
			}
		}
		return pairs
	}
	// best has the largest sum of similarity for the lines from i and from j.
	width := len(b) + 1
	similar, best := make([]float32, len(a)*width), make([]float32, (len(a)+1)*width)
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			at := i*width + j
			best[at] = max(best[at+width], best[at+1])
			if s := w.similar(&a[i], &b[j], left); s >= minSimilar {
				similar[at] = s
				best[at] = max(best[at], s+best[at+width+1])
			}
		}
	}
	for i, j := 0, 0; i < len(a) && j < len(b); {
		at := i*width + j
		switch s := similar[at]; {
		case s > 0 && best[at] == s+best[at+width+1]:
			pairs = append(pairs, [2]int{i, j})
			i, j = i+1, j+1
		case best[at] == best[at+width]:
			i++
		default:
			j++
		}
	}
	return pairs
}

// similar returns how much text two lines have in common, from 0 to 1. It does
// not look at spaces and at the order of the words. left is a buffer with a
// zero for each word.
func (w *wordIndex) similar(a, b *wordLine, left []int) float32 {
	total := a.weight + b.weight
	if total == 0 {
		return minSimilar
	}
	if float32(2*min(a.weight, b.weight)) < minSimilar*float32(total) {
		return 0
	}
	for _, id := range a.ids {
		left[id]++
	}
	same := 0
	for _, id := range b.ids {
		if left[id] > 0 {
			same += w.weight[id]
		}
		left[id]--
	}
	for _, id := range a.ids {
		left[id] = 0
	}
	for _, id := range b.ids {
		left[id] = 0
	}
	return float32(2*same) / float32(total)
}

// changed returns the parts of a line that are not the same. Two changed words
// with only spaces between them are one part.
func (w *wordIndex) changed(l *wordLine, same []bool) []Span {
	var out []Span
	last := -1
	for i := range l.ids {
		if same[i] {
			continue
		}
		if last >= 0 && (last == i-1 || last == i-2 && w.weight[l.ids[i-1]] == 0) {
			out[len(out)-1].To = l.at[i+1]
		} else {
			out = append(out, Span{l.at[i], l.at[i+1]})
		}
		last = i
	}
	return out
}
