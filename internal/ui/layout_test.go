package ui

import (
	"slices"
	"testing"
)

func TestColumnHeights(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		needs []int
		total int
		want  []int
	}{
		{"all lists fit", []int{3, 2, 6}, 40, []int{20, 10, 10}},
		{"the files take the free rows", []int{100, 2, 6}, 40, []int{32, 2, 6}},
		{"the files take only the rows that they need", []int{24, 2, 6}, 40, []int{24, 8, 8}},
		{"the commits take the free rows of the files", []int{3, 14, 6}, 40, []int{18, 14, 8}},
		{"two lists divide the free rows", []int{4, 50, 50}, 40, []int{4, 18, 18}},
		{"all lists are too long", []int{100, 100, 100}, 40, []int{20, 10, 10}},
		{"short window", []int{100, 100, 100}, 3, []int{1, 1, 1}},
		{"no rows", []int{3, 2, 6}, 0, []int{0, 0, 0}},
	}
	for _, tt := range tests {
		if got := borrow(tt.needs, columnParts(tt.total)); !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestColumnIsFull(t *testing.T) {
	t.Parallel()
	for _, height := range []int{12, 24, 60} {
		a := newApp(t, 144, height)
		area := a.layout().side
		rows := 2*3 - 1
		for _, h := range a.listHeights(area) {
			rows += h
		}
		if rows != area.h {
			t.Errorf("height %d: the lists use %d rows of %d", height, rows, area.h)
		}
	}
}
