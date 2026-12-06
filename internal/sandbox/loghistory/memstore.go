package loghistory

import (
	"context"
	"sort"
	"sync"
	"time"
)

// MemStore is an in-memory Store with the same semantics as the ClickHouse
// store (scoping, plan clamp, keyset paging, block-level filters). It backs
// tests; production uses ClickHouseStore.
type MemStore struct {
	mu   sync.Mutex
	rows []Row
	// Now overrides the clock in tests.
	Now func() time.Time
}

// Insert stores rows.
func (m *MemStore) Insert(_ context.Context, rows []Row) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range rows {
		if r.TenantID == "" || r.SandboxID == "" {
			return ErrUnscoped
		}
	}
	m.rows = append(m.rows, rows...)
	return nil
}

// Rows returns a copy of everything stored.
func (m *MemStore) Rows() []Row {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Row(nil), m.rows...)
}

// Query returns one page.
func (m *MemStore) Query(_ context.Context, q Query) (*Page, error) {
	now := time.Now()
	if m.Now != nil {
		now = m.Now()
	}
	q, err := normalize(q, now)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	var scoped []Row
	for _, r := range m.rows {
		if r.TenantID != q.TenantID || r.SandboxID != q.SandboxID {
			continue
		}
		if !r.ExpiresAt.After(now) || r.TS.After(q.To) || (!q.From.IsZero() && r.TS.Before(q.From)) {
			continue
		}
		scoped = append(scoped, r)
	}
	m.mu.Unlock()

	if len(q.Filter) > 0 {
		blocks := map[string][]Row{}
		for _, r := range scoped {
			blocks[r.BlockID] = append(blocks[r.BlockID], r)
		}
		kept := scoped[:0]
		for _, r := range scoped {
			if q.Filter.matchesBlock(blocks[r.BlockID]) {
				kept = append(kept, r)
			}
		}
		scoped = kept
	}

	sort.Slice(scoped, func(i, j int) bool {
		a, b := CursorOf(scoped[i]), CursorOf(scoped[j])
		if q.Direction == Newer {
			return less(a, b)
		}
		return less(b, a)
	})
	var out []Row
	for _, r := range scoped {
		if q.Cursor != nil {
			c := CursorOf(r)
			if q.Direction == Newer && !less(*q.Cursor, c) {
				continue
			}
			if q.Direction == Older && !less(c, *q.Cursor) {
				continue
			}
		}
		out = append(out, r)
		if len(out) > q.Limit {
			break
		}
	}
	return pageOf(out, q.Limit), nil
}
