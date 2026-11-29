// Package recentset provides a bounded FIFO set for streaming deduplication.
package recentset

// Set remembers at most limit recently added IDs.
type Set struct {
	limit int
	seen  map[string]struct{}
	order []string
	next  int
}

// New creates a bounded set.
func New(limit int) *Set {
	return &Set{limit: limit, seen: make(map[string]struct{}, limit), order: make([]string, 0, limit)}
}

// Add records value and reports whether it was not already present.
func (s *Set) Add(value string) bool {
	if _, ok := s.seen[value]; ok {
		return false
	}
	if s.limit <= 0 {
		return true
	}
	if len(s.order) < s.limit {
		s.order = append(s.order, value)
	} else {
		delete(s.seen, s.order[s.next])
		s.order[s.next] = value
		s.next = (s.next + 1) % s.limit
	}
	s.seen[value] = struct{}{}
	return true
}
