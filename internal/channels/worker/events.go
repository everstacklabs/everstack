package worker

import (
	"crypto/sha256"
	"time"
)

const localWindow = 10 * time.Minute

type eventWindow struct {
	seen    map[[32]byte]time.Time
	order   [][32]byte
	expires time.Time
}

// Each configuration has an independent replay window, retained across
// reconnects. A noisy channel only evicts its own oldest entries.
func (s *Supervisor) admitLocal(key, event string) bool {
	if event == "" {
		return true
	}
	id := sha256.Sum256([]byte(event))
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if now.After(s.nextSweep) {
		for key, w := range s.events {
			if !w.expires.After(now) {
				delete(s.events, key)
			}
		}
		s.nextSweep = now.Add(time.Minute)
	}
	if s.events == nil {
		s.events = map[string]*eventWindow{}
	}
	w := s.events[key]
	if w == nil {
		w = &eventWindow{seen: map[[32]byte]time.Time{}}
		s.events[key] = w
	}
	if w.seen[id].After(now) {
		return false
	}
	for len(w.order) > 0 && (len(w.order) >= 4096 || !w.seen[w.order[0]].After(now)) {
		delete(w.seen, w.order[0])
		w.order = w.order[1:]
	}
	w.expires = now.Add(localWindow)
	w.seen[id] = w.expires
	w.order = append(w.order, id)
	return true
}
