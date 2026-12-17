package v1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/scopes"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
)

const (
	scopePoll         = 2 * time.Second
	scopeHeartbeat    = 15 * time.Second
	scopeWriteTimeout = 3 * time.Second
	// Lines are read by ingestion time; the overlap re-reads inserts still
	// in flight at the last poll, and seen IDs drop the repeats.
	scopeOverlap      = 30 * time.Second
	scopeMaxResumeAge = 5 * time.Minute
)

type scopeEvents struct {
	writer     http.ResponseWriter
	controller *http.ResponseController
}

func scopeEventStream(w http.ResponseWriter) *scopeEvents {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	return &scopeEvents{writer: w, controller: http.NewResponseController(w)}
}

func (e *scopeEvents) event(name string, data any) error {
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(e.writer, "event: %s\ndata: %s\n\n", name, b)
	return err
}

func (e *scopeEvents) finish(name, reason string) {
	_ = e.controller.SetWriteDeadline(time.Now().Add(scopeWriteTimeout))
	if e.event(name, map[string]string{"reason": reason}) == nil {
		_ = e.controller.Flush()
	}
	_ = e.controller.SetWriteDeadline(time.Time{})
}

func (e *scopeEvents) deliver(ctx context.Context, rows []scopeLine, resume string) bool {
	deadline := time.Now().Add(scopeWriteTimeout)
	_ = e.controller.SetWriteDeadline(deadline)
	defer e.controller.SetWriteDeadline(time.Time{})
	for _, line := range rows {
		if ctx.Err() != nil || time.Now().After(deadline) || e.event("line", line) != nil {
			return false
		}
	}
	return ctx.Err() == nil && e.event("checkpoint", map[string]string{"resume": resume}) == nil && e.controller.Flush() == nil
}

func (e *scopeEvents) wait(ctx context.Context, heartbeat <-chan time.Time) bool {
	timer := time.NewTimer(scopePoll)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			return true
		case <-heartbeat:
			_ = e.controller.SetWriteDeadline(time.Now().Add(scopeWriteTimeout))
			_, err := fmt.Fprint(e.writer, ": heartbeat\n\n")
			if err != nil || e.controller.Flush() != nil {
				return false
			}
			_ = e.controller.SetWriteDeadline(time.Time{})
		}
	}
}

// serveScopeStream follows new machine output at a narrow scope. All work
// happens in the request goroutine; no producer goroutine holds lines. The
// stream is fenced: after every read the whole view is decided again (zero
// retention, session and membership, scope, members, private right) and a
// changed fence ends it before the page is delivered.
func (s *Server) serveScopeStream(w http.ResponseWriter, r *http.Request, tenant string, svc *scopes.Service, req scopeReadRequest) {
	ctx := r.Context()
	if _, ok := w.(http.Flusher); !ok {
		writeScopeError(w, errScopeUnavailable)
		return
	}
	if scopeRetentionRefused(ctx, tenant) {
		writeScopeError(w, errScopeRetention)
		return
	}
	check, cancel := context.WithTimeout(ctx, scopeReadTimeout)
	reader, days, err := s.scopeLogs(check, tenant)
	cancel()
	if err != nil {
		writeScopeError(w, err)
		return
	}
	start := time.Now().UTC()
	floor := start.Add(-scopeDefaultWindow)
	build := func() (scopeLogVisible, error) {
		check, cancel := context.WithTimeout(ctx, scopeReadTimeout)
		defer cancel()
		if scopeRetentionRefused(check, tenant) {
			return scopeLogVisible{}, errScopeRetention
		}
		return s.scopeLogVisible(check, r, tenant, svc, req, floor, time.Time{}, false, days)
	}
	v, err := build()
	if err != nil {
		writeScopeError(w, err)
		return
	}
	bound := scopeStreamRequest(req)
	watermark := start
	if req.Resume != "" {
		t, err := decodeScopeToken(req.Resume)
		if err != nil || t.M != "" || t.B != "" || t.At != t.Anchor {
			writeScopeError(w, projects.ErrInvalid)
			return
		}
		if !t.valid(v.fence, bound, "resume") {
			writeScopeError(w, errScopeChanged)
			return
		}
		watermark = time.Unix(0, t.Anchor).UTC()
		if watermark.After(start) || watermark.Before(start.Add(-scopeMaxResumeAge)) {
			scopeEventStream(w).finish("gap", "resync")
			return
		}
	}
	heartbeat := time.NewTicker(scopeHeartbeat)
	defer heartbeat.Stop()
	seen := map[string]time.Time{}
	var events *scopeEvents
	for ctx.Err() == nil {
		through := time.Now().UTC()
		q := loghistory.ScopeQuery{Windows: logWindows(v.visible), From: floor, To: through,
			Since: watermark.Add(-scopeOverlap), Through: through, Search: req.Search, ErrorsOnly: req.ErrorsOnly}
		var page loghistory.ScopePage
		read, cancel := context.WithTimeout(ctx, scopeReadTimeout)
		err := s.scopeRead(read, tenant, func(ctx context.Context) error {
			var err error
			page, err = reader.QueryScope(ctx, q)
			return err
		})
		cancel()
		if ctx.Err() != nil {
			return
		}
		next, verr := build()
		if events == nil {
			if err == nil {
				err = verr
			}
			if err == nil && next.fence != v.fence {
				err = errScopeChanged
			}
			if err != nil {
				writeScopeError(w, err)
				return
			}
			events = scopeEventStream(w)
		}
		switch {
		case verr != nil || next.fence != v.fence:
			events.finish("end", "access_lost")
			return
		case err != nil:
			events.finish("end", "unavailable")
			return
		case page.More:
			// More than one page arrived within a poll: the client resyncs
			// from history rather than this stream paging behind.
			events.finish("gap", "resync")
			return
		}
		v = next
		var fresh []loghistory.ScopeLine
		for _, l := range page.Rows {
			if _, ok := seen[l.ID]; ok {
				continue
			}
			seen[l.ID] = l.IngestedAt
			fresh = append(fresh, l)
		}
		for id, at := range seen {
			if at.Before(through.Add(-2 * scopeOverlap)) {
				delete(seen, id)
			}
		}
		watermark = through
		resume := encodeScopeToken(v.fence, bound, "resume", scopeToken{Anchor: through.UnixNano(), At: through.UnixNano()})
		if !events.deliver(ctx, attributeScopeLines(fresh, v.visible), resume) {
			if ctx.Err() == nil {
				events.finish("gap", "resync")
			}
			return
		}
		if !events.wait(ctx, heartbeat.C) {
			return
		}
	}
}
