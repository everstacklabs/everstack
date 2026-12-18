package egress

import (
	"sync"
	"time"

	"github.com/google/uuid"
)

// Keep recent minute totals so the gateway can retry a sample without consuming it.
type LookupCount struct {
	Domain, Action             string
	Count, FirstUnix, LastUnix int64
}

type lookupKey struct {
	domain, action string
}

type LookupHistory struct {
	mu      sync.Mutex
	source  string
	minutes map[int64]map[lookupKey]*LookupCount
}

func NewLookupHistory() *LookupHistory {
	return &LookupHistory{source: uuid.NewString(), minutes: make(map[int64]map[lookupKey]*LookupCount)}
}

func (h *LookupHistory) Emit(e AuditEvent) {
	h.record(e, time.Now().Unix())
}

func (h *LookupHistory) record(e AuditEvent, now int64) {
	if len(e.Domain) == 0 || len(e.Domain) > 253 {
		return
	}
	minute := now / 60
	h.mu.Lock()
	defer h.mu.Unlock()
	bucket := h.minutes[minute]
	if bucket == nil {
		for k := range h.minutes {
			if k < minute-2 || k > minute {
				delete(h.minutes, k)
			}
		}
		bucket = make(map[lookupKey]*LookupCount)
		h.minutes[minute] = bucket
	}
	key := lookupKey{e.Domain, e.Action}
	row := bucket[key]
	if row == nil {
		// Preserve the number and outcome of overflow lookups at bounded cardinality.
		if len(bucket) >= 256 {
			key.domain = "(other hosts)"
		}
		row = bucket[key]
		if row == nil {
			row = &LookupCount{Domain: key.domain, Action: key.action, FirstUnix: now}
			bucket[key] = row
		}
	}
	row.Count++
	row.FirstUnix = min(row.FirstUnix, now)
	row.LastUnix = max(row.LastUnix, now)
}

func (p *DNSProxy) LookupSnapshot() (string, []LookupCount) {
	if p == nil {
		return "", nil
	}
	h, ok := p.audit.(*LookupHistory)
	if !ok {
		return "", nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var rows []LookupCount
	minute := time.Now().Unix() / 60
	for k, bucket := range h.minutes {
		if k < minute-2 || k > minute {
			delete(h.minutes, k)
			continue
		}
		for _, row := range bucket {
			rows = append(rows, *row)
		}
	}
	return h.source, rows
}
