package main

import (
	"cmp"
	"sort"
	"time"
)

// entrySortKey is the sort key of an archive entry.
type entrySortKey struct {
	name     string
	modified time.Time
	usize    uint64
	csize    uint64
}

// sortEntries sorts items in place by sortBy. Keys sort ascending and reverse
// flips the order of the main key. An empty or "none" sortBy sorts by name.
// Entries with the same main key are sorted by name in ascending order.
func sortEntries[T any](items []T, sortBy string, reverse bool, key func(T) entrySortKey) {
	var cmpKey func(a, b entrySortKey) int
	switch sortBy {
	case "time":
		cmpKey = func(a, b entrySortKey) int { return a.modified.Compare(b.modified) }
	case "usize":
		cmpKey = func(a, b entrySortKey) int { return cmp.Compare(a.usize, b.usize) }
	case "csize":
		cmpKey = func(a, b entrySortKey) int { return cmp.Compare(a.csize, b.csize) }
	}
	sort.SliceStable(items, func(i, j int) bool {
		ka, kb := key(items[i]), key(items[j])
		if cmpKey == nil {
			if reverse {
				return ka.name > kb.name
			}
			return ka.name < kb.name
		}
		if c := cmpKey(ka, kb); c != 0 {
			if reverse {
				return c > 0
			}
			return c < 0
		}
		return ka.name < kb.name
	})
}
