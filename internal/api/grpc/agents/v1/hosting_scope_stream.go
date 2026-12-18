package v1

import (
	"context"
	"encoding/json"
	"errors"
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

// One poll reads pages by the ingestion keyset until it has every line
// ingested since the last poll. A scope that writes more new lines than
// scopeStreamMaxFresh in one poll, or needs more than scopeStreamMaxPages
// pages (repeats from the overlap included), ends with gap: the console
// reads history instead of this stream falling behind. seen holds at most
// scopeStreamMaxSeen line IDs.
var (
	scopeStreamMaxFresh = 5000
	scopeStreamMaxPages = 20
	scopeStreamMaxSeen  = 50000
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
// stream is fenced: after every poll the whole view is decided again (zero
// retention, session and membership, scope, members, private right) before
// the poll's lines are delivered. It ends with access_lost when the caller
// lost the right to read (refusal, membership, private right, retention)
// and with scope_changed when the scope's members or hidden machines moved.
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
	st := s.scopeState()
	start := time.Now().UTC()
	floor := start.Add(-scopeDefaultWindow)
	build := func() (scopeLogVisible, error) {
		check, cancel := context.WithTimeout(ctx, scopeReadTimeout)
		defer cancel()
		if scopeRetentionRefused(check, tenant) {
			return scopeLogVisible{}, errScopeRetention
		}
		return s.scopeLogVisible(check, r, tenant, svc, req, floor, time.Time{}, false, scopes.MaxWindows, days)
	}
	v, err := build()
	if err != nil {
		writeScopeError(w, err)
		return
	}
	// The slot is taken after the reader check, so a refused caller never
	// holds one, and released on every exit.
	release, err := st.openStream(tenant, v.view.user)
	if err != nil {
		writeScopeError(w, err)
		return
	}
	defer release()
	bound := scopeStreamRequest(req)
	watermark := start
	if req.Resume != "" {
		t, err := decodeScopeToken(req.Resume)
		if err != nil || t.M != "" || t.B != "" || t.From != 0 || t.At != t.Anchor {
			writeScopeError(w, projects.ErrInvalid)
			return
		}
		if !t.valid(st, tenant, v.access, bound, "resume") {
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
		fresh, gap, err := s.scopePoll(ctx, tenant, reader, v, req, floor, watermark.Add(-scopeOverlap), through, seen)
		if ctx.Err() != nil {
			return
		}
		next, verr := build()
		if events == nil {
			if err == nil {
				err = verr
			}
			if err == nil && (next.access != v.access || next.members != v.members) {
				err = errScopeChanged
			}
			if err != nil {
				writeScopeError(w, err)
				return
			}
			events = scopeEventStream(w)
		}
		switch {
		case verr != nil:
			events.finish("end", scopeEndReason(verr))
			return
		case next.access != v.access:
			events.finish("end", "access_lost")
			return
		case next.members != v.members:
			events.finish("end", "scope_changed")
			return
		case err != nil:
			events.finish("end", "unavailable")
			return
		case gap:
			// More new lines arrived within a poll than a stream carries:
			// the client resyncs from history rather than falling behind.
			events.finish("gap", "resync")
			return
		}
		v = next
		for id, at := range seen {
			if at.Before(through.Add(-2 * scopeOverlap)) {
				delete(seen, id)
			}
		}
		watermark = through
		resume := encodeScopeToken(st, tenant, v.access, bound, "resume", scopeToken{Anchor: through.UnixNano(), At: through.UnixNano()})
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

// scopePoll reads every line ingested in (since, through] for one view, page
// by page on the ingestion keyset, each page under its own history slot. It
// returns the lines not yet seen and marks them seen. gap is true when the
// poll had more new lines than a stream carries.
func (s *Server) scopePoll(ctx context.Context, tenant string, reader loghistory.ScopeReader, v scopeLogVisible,
	req scopeReadRequest, floor, since, through time.Time, seen map[string]time.Time) ([]loghistory.ScopeLine, bool, error) {
	var fresh []loghistory.ScopeLine
	var after *loghistory.ScopeLiveCursor
	windows := logWindows(v.visible)
	for pages := 1; ; pages++ {
		q := loghistory.ScopeQuery{Windows: windows, From: floor, To: through, Since: since, Through: through,
			LiveAfter: after, Search: req.Search, ErrorsOnly: req.ErrorsOnly}
		var page loghistory.ScopePage
		read, cancel := context.WithTimeout(ctx, scopeReadTimeout)
		err := s.scopeRead(read, tenant, func(ctx context.Context) error {
			var err error
			page, err = reader.QueryScope(ctx, q)
			return err
		})
		cancel()
		if err != nil {
			return nil, false, err
		}
		for _, l := range page.Rows {
			if _, ok := seen[l.ID]; ok {
				continue
			}
			seen[l.ID] = l.IngestedAt
			fresh = append(fresh, l)
		}
		if len(fresh) > scopeStreamMaxFresh || len(seen) > scopeStreamMaxSeen {
			return nil, true, nil
		}
		if !page.More || len(page.Rows) == 0 {
			return fresh, false, nil
		}
		if pages >= scopeStreamMaxPages {
			return nil, true, nil
		}
		c := page.Rows[len(page.Rows)-1].LiveCursor()
		after = &c
	}
}

// scopeEndReason maps a failed re-decision to a stream's end reason. Only a
// refusal is access_lost; a transient failure is unavailable.
func scopeEndReason(err error) string {
	switch {
	case errors.Is(err, scopes.ErrNotFound), errors.Is(err, projects.ErrNotFound), errors.Is(err, projects.ErrForbidden),
		errors.Is(err, errScopeRetention):
		return "access_lost"
	case errors.Is(err, scopes.ErrTooLarge):
		return "scope_changed"
	default:
		return "unavailable"
	}
}
