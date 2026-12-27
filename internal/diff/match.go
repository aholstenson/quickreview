package diff

import "slices"

// match returns the index pairs of the longest list of equal items that a and
// b have in the same order. ok is false when the lists have more than maxEdits
// different items, because the search then needs too much time and memory.
//
// This is the algorithm of Myers, "An O(ND) Difference Algorithm and Its
// Variations".
func match(a, b []int32, maxEdits int) (pairs [][2]int, ok bool) {
	lead := 0
	for lead < len(a) && lead < len(b) && a[lead] == b[lead] {
		pairs = append(pairs, [2]int{lead, lead})
		lead++
	}
	endA, endB := len(a), len(b)
	for endA > lead && endB > lead && a[endA-1] == b[endB-1] {
		endA, endB = endA-1, endB-1
	}
	if endA > lead && endB > lead {
		middle, ok := matchMiddle(a[lead:endA], b[lead:endB], maxEdits)
		if !ok {
			return nil, false
		}
		for _, p := range middle {
			pairs = append(pairs, [2]int{p[0] + lead, p[1] + lead})
		}
	} else if endA-lead+endB-lead > maxEdits {
		return nil, false
	}
	for i := range len(a) - endA {
		pairs = append(pairs, [2]int{endA + i, endB + i})
	}
	return pairs, true
}

func matchMiddle(a, b []int32, maxEdits int) (pairs [][2]int, ok bool) {
	n, m := len(a), len(b)
	limit := min(maxEdits, n+m)
	// far has the largest x for each diagonal x-y, and mid is the index of
	// diagonal 0. trace has the part of far that each round used.
	mid := limit + 1
	far := make([]int32, 2*limit+3)
	var trace [][]int32
	// from returns the diagonal of the step before, for diagonal k in round d.
	from := func(far []int32, mid, d, k int) int {
		if k == -d || k != d && far[mid+k-1] < far[mid+k+1] {
			return k + 1
		}
		return k - 1
	}
	rounds := -1
search:
	for d := 0; d <= limit; d++ {
		for k := -d; k <= d; k += 2 {
			x := 0
			if d > 0 {
				prev := from(far, mid, d, k)
				x = int(far[mid+prev])
				if prev < k {
					x++
				}
			}
			for x < n && x-k < m && a[x] == b[x-k] {
				x++
			}
			far[mid+k] = int32(x)
			if k == n-m && x >= n {
				rounds = d
				break search
			}
		}
		trace = append(trace, slices.Clone(far[mid-d:mid+d+1]))
	}
	if rounds < 0 {
		return nil, false
	}
	x, k := n, n-m
	for d := rounds; d > 0; d-- {
		before := trace[d-1]
		prev := from(before, d-1, d, k)
		start := int(before[d-1+prev])
		if prev < k {
			start++
		}
		for ; x > start; x-- {
			pairs = append(pairs, [2]int{x - 1, x - 1 - k})
		}
		x, k = int(before[d-1+prev]), prev
	}
	for ; x > 0; x-- {
		pairs = append(pairs, [2]int{x - 1, x - 1})
	}
	slices.Reverse(pairs)
	return pairs, true
}
