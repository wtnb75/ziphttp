package main

import (
	"testing"
	"time"
)

func TestSortEntries(t *testing.T) {
	t.Parallel()
	makeItems := func() []entrySortKey {
		return []entrySortKey{
			{name: "c.txt", modified: time.Unix(200, 0), usize: 200, csize: 10},
			{name: "a.txt", modified: time.Unix(100, 0), usize: 100, csize: 10},
			{name: "b.txt", modified: time.Unix(200, 0), usize: 100, csize: 20},
		}
	}
	names := func(items []entrySortKey) string {
		res := ""
		for _, item := range items {
			res += item.name[:1]
		}
		return res
	}
	tests := []struct {
		name     string
		sortBy   string
		reverse  bool
		expected string
	}{
		{name: "default sorts by name", sortBy: "", expected: "abc"},
		{name: "none sorts by name", sortBy: "none", expected: "abc"},
		{name: "name asc", sortBy: "name", expected: "abc"},
		{name: "default reverse sorts by name desc", sortBy: "", reverse: true, expected: "cba"},
		{name: "none reverse sorts by name desc", sortBy: "none", reverse: true, expected: "cba"},
		{name: "name desc", sortBy: "name", reverse: true, expected: "cba"},
		{name: "time asc ties by name", sortBy: "time", expected: "abc"},
		{name: "time desc ties by name asc", sortBy: "time", reverse: true, expected: "bca"},
		{name: "usize asc ties by name", sortBy: "usize", expected: "abc"},
		{name: "usize desc ties by name asc", sortBy: "usize", reverse: true, expected: "cab"},
		{name: "csize asc ties by name", sortBy: "csize", expected: "acb"},
		{name: "csize desc ties by name asc", sortBy: "csize", reverse: true, expected: "bac"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			items := makeItems()
			sortEntries(items, tc.sortBy, tc.reverse, func(v entrySortKey) entrySortKey { return v })
			if got := names(items); got != tc.expected {
				t.Errorf("order = %q, want %q", got, tc.expected)
			}
		})
	}
}
