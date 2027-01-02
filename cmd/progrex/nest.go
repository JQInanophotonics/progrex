package main

import "math"

// Lists inside lists, in the plan and in the todo.

// nesting is the lists a line can be in: the column each one's items start at.
type nesting []int

// at is how many lists the one that line starts an item of is inside of.
func (n *nesting) at(line string) int {
	col := 0
	for _, c := range line {
		if c == ' ' {
			col++
		} else if c == '\t' {
			col += 4 - col%4
		} else {
			break
		}
	}
	for len(*n) > 0 && col < (*n)[len(*n)-1]+2 { // a space more is the same list
		*n = (*n)[:len(*n)-1]
	}
	*n = append(*n, col)
	return len(*n) - 1
}

// isIndented says whether the line can belong to the item above it.
func isIndented(line string) bool {
	return line != "" && (line[0] == ' ' || line[0] == '\t')
}

// nestedBy is how much further in an item is drawn in a column w wide: never
// so far that no room is left for its text.
func nestedBy(depth int, w float64) float64 {
	return math.Min(float64(depth)*indent, math.Max(0, w/3))
}

// subs is how many of the items after the one at i are inside it.
func subs(items []Item, i int) int {
	n := 0
	for i+n+1 < len(items) && items[i+n+1].Depth > items[i].Depth {
		n++
	}
	return n
}

// openSubs says whether a task inside the one at i isn't done.
func openSubs(items []Item, i int) bool {
	for _, it := range items[i+1 : i+1+subs(items, i)] {
		if !it.Note && it.Status != StatusDone {
			return true
		}
	}
	return false
}
