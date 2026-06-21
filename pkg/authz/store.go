package authz

import (
	"context"
	"sync"
)

// TupleStore persists relationship tuples and answers the one query the engine
// needs: "who are the subjects of object#relation?".
type TupleStore interface {
	// Write inserts tuples (idempotent: re-writing an existing tuple is a no-op).
	Write(ctx context.Context, tuples ...Tuple) error
	// Delete removes tuples (missing tuples are ignored).
	Delete(ctx context.Context, tuples ...Tuple) error
	// ListSubjects returns every subject directly granted relation on object.
	// Userset subjects are returned as-is; the engine expands them.
	ListSubjects(ctx context.Context, object Object, relation string) ([]Subject, error)
}

// MemStore is an in-memory TupleStore for tests, single-tenant defaults, and as
// a cache backing. Safe for concurrent use.
type MemStore struct {
	mu sync.RWMutex
	// key: object#relation -> set of subject strings -> Subject
	m map[string]map[string]Subject
}

// NewMemStore creates an empty in-memory store.
func NewMemStore() *MemStore {
	return &MemStore{m: make(map[string]map[string]Subject)}
}

func memKey(obj Object, rel string) string { return obj.String() + "#" + rel }

// Write implements TupleStore.
func (s *MemStore) Write(_ context.Context, tuples ...Tuple) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range tuples {
		k := memKey(t.Object, t.Relation)
		if s.m[k] == nil {
			s.m[k] = make(map[string]Subject)
		}
		s.m[k][t.Subject.String()] = t.Subject
	}
	return nil
}

// Delete implements TupleStore.
func (s *MemStore) Delete(_ context.Context, tuples ...Tuple) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range tuples {
		k := memKey(t.Object, t.Relation)
		if s.m[k] != nil {
			delete(s.m[k], t.Subject.String())
			if len(s.m[k]) == 0 {
				delete(s.m, k)
			}
		}
	}
	return nil
}

// ListSubjects implements TupleStore.
func (s *MemStore) ListSubjects(_ context.Context, object Object, relation string) ([]Subject, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	set := s.m[memKey(object, relation)]
	out := make([]Subject, 0, len(set))
	for _, subj := range set {
		out = append(out, subj)
	}
	return out, nil
}
