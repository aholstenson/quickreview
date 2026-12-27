package diff

import "slices"

// maxSpaceEdits is the number of changed lines in the largest hunk that can
// hide its whitespace changes. The search in larger hunks is too slow.
const maxSpaceEdits = 1500

// ignoreSpace returns the lines of a hunk with the lines that changed only
// their whitespace as context. Context lines have the new text. The result can
// be lines.
func ignoreSpace(lines []Line) []Line {
	var old, new []Line
	changed, allUncommitted := 0, true
	for _, l := range lines {
		if l.Kind != Added {
			old = append(old, l)
		}
		if l.Kind != Removed {
			new = append(new, l)
		}
		if l.Kind != Context {
			changed++
			allUncommitted = allUncommitted && l.Uncommitted
		}
	}
	if len(old)+changed == len(lines) || len(new)+changed == len(lines) {
		// There are only added or only removed lines.
		return lines
	}
	ids := map[string]int32{}
	pairs, ok := match(spaceless(old, ids), spaceless(new, ids), maxSpaceEdits)
	if !ok || len(old)+len(new)-2*len(pairs) >= changed {
		return lines
	}
	out := make([]Line, 0, len(old)+len(new)-len(pairs))
	add := func(l Line, kind Kind) {
		if l.Kind == Context {
			// This line was equal to a line that has a different partner now.
			l.Uncommitted = allUncommitted
		}
		if l.Kind = kind; kind == Removed {
			l.New = 0
		} else {
			l.Old = 0
		}
		out = append(out, l)
	}
	i, j := 0, 0
	for _, p := range append(pairs, [2]int{len(old), len(new)}) {
		for ; i < p[0]; i++ {
			add(old[i], Removed)
		}
		for ; j < p[1]; j++ {
			add(new[j], Added)
		}
		if i < len(old) && j < len(new) {
			l := new[j]
			l.Kind, l.Old, l.Uncommitted = Context, old[i].Old, false
			out = append(out, l)
			i, j = i+1, j+1
		}
	}
	return slices.Clip(out)
}

// spaceless returns a number for each line. Lines that are different only in
// their whitespace have the same number.
func spaceless(lines []Line, ids map[string]int32) []int32 {
	out := make([]int32, len(lines))
	var buf []byte
	for i, l := range lines {
		buf = buf[:0]
		for j := range len(l.Text) {
			// These are the characters that git diff -w ignores.
			if c := l.Text[j]; c != ' ' && (c < '\t' || c > '\r') {
				buf = append(buf, c)
			}
		}
		id, ok := ids[string(buf)]
		if !ok {
			id = int32(len(ids))
			ids[string(buf)] = id
		}
		out[i] = id
	}
	return out
}
