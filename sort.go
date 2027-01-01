package main

import (
	"log/slog"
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

// sortEntries sorts items in place by sortBy. All keys sort ascending and
// reverse flips the order. An empty or unknown sortBy keeps the order.
func sortEntries[T any](items []T, sortBy string, reverse bool, key func(T) entrySortKey) {
	var less func(a, b entrySortKey) bool
	switch sortBy {
	case "name":
		less = func(a, b entrySortKey) bool { return a.name < b.name }
	case "time":
		less = func(a, b entrySortKey) bool { return a.modified.Before(b.modified) }
	case "usize":
		less = func(a, b entrySortKey) bool { return a.usize < b.usize }
	case "csize":
		less = func(a, b entrySortKey) bool { return a.csize < b.csize }
	default: // "", "none"
		slog.Info("no sort")
		return
	}
	sort.SliceStable(items, func(i, j int) bool {
		ka, kb := key(items[i]), key(items[j])
		if reverse {
			return less(kb, ka)
		}
		return less(ka, kb)
	})
}
