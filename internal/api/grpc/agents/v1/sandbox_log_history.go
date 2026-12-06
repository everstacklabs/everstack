package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
)

const (
	maxConcurrentHistoryQueries = 2
	maxHistoryQueriesPerTenant  = 1
)

type sandboxLogHistory struct {
	reader    loghistory.Reader
	retention loghistory.RetentionResolver

	mu       sync.Mutex
	inFlight int
	byTenant map[string]int
}

func (h *sandboxLogHistory) tryAcquire(tenantID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.inFlight >= maxConcurrentHistoryQueries || h.byTenant[tenantID] >= maxHistoryQueriesPerTenant {
		return false
	}
	h.inFlight++
	h.byTenant[tenantID]++
	return true
}

func (h *sandboxLogHistory) release(tenantID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.inFlight--
	h.byTenant[tenantID]--
	if h.byTenant[tenantID] == 0 {
		delete(h.byTenant, tenantID)
	}
}

// SetSandboxLogHistory enables history during gateway startup. A nil reader
// means that the feature is on but its database is unavailable.
func (s *Server) SetSandboxLogHistory(reader loghistory.Reader, days loghistory.RetentionResolver) {
	s.sandboxLogHistory = &sandboxLogHistory{reader: reader, retention: days, byTenant: make(map[string]int)}
}

type sandboxLogHistoryResponse struct {
	Enabled       bool             `json:"enabled"`
	RetentionDays int              `json:"retention_days"`
	Rows          []loghistory.Row `json:"rows"`
	NextCursor    string           `json:"next_cursor"`
	HasMore       bool             `json:"has_more"`
}

// HandleSandboxLogHistoryHTTP queries the sandbox verified by rawSandboxOwned.
func (s *Server) HandleSandboxLogHistoryHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	tenantID, ok := s.requireVerifiedTenantHTTP(w, r)
	if !ok {
		return
	}
	inst, ok := ResolvedSandboxFromContext(r.Context())
	if !ok || inst.ID == "" || inst.Config.TenantID != tenantID {
		writeJSONError(w, http.StatusNotFound, "sandbox not found")
		return
	}

	resp := sandboxLogHistoryResponse{Rows: []loghistory.Row{}}
	if history := s.sandboxLogHistory; history != nil {
		params, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid query parameters")
			return
		}
		q, invalid := parseSandboxHistoryQuery(params)
		if invalid != "" {
			writeJSONError(w, http.StatusBadRequest, "invalid "+invalid+" parameter")
			return
		}
		if history.reader == nil {
			writeJSONError(w, http.StatusServiceUnavailable, "sandbox log history unavailable")
			return
		}

		if !history.tryAcquire(tenantID) {
			w.Header().Set("Retry-After", "1")
			writeJSONError(w, http.StatusTooManyRequests, "too many sandbox log history requests")
			return
		}
		defer history.release(tenantID)

		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		days, known := history.retention(ctx, tenantID)
		if !known || days <= 0 {
			writeJSONError(w, http.StatusServiceUnavailable, "sandbox log retention unavailable")
			return
		}
		q.TenantID = tenantID
		q.SandboxID = inst.ID
		q.NotBefore = time.Now().UTC().AddDate(0, 0, -days)
		page, err := history.reader.Query(ctx, q)
		if err != nil {
			writeJSONError(w, http.StatusServiceUnavailable, "sandbox log history unavailable")
			return
		}
		resp.Enabled, resp.RetentionDays = true, days
		resp.Rows, resp.HasMore = page.Rows, page.HasMore
		if page.NextCursor != nil {
			resp.NextCursor = page.NextCursor.Encode()
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// parseSandboxHistoryQuery returns the name of the first invalid parameter, if any.
func parseSandboxHistoryQuery(values url.Values) (loghistory.Query, string) {
	var q loghistory.Query
	var err error
	if from := values.Get("from"); from != "" {
		q.From, err = time.Parse(time.RFC3339Nano, from)
		if err != nil {
			return q, "from"
		}
	}
	if to := values.Get("to"); to != "" {
		q.To, err = time.Parse(time.RFC3339Nano, to)
		if err != nil || (!q.From.IsZero() && q.To.Before(q.From)) {
			return q, "to"
		}
	}
	q.Direction = loghistory.Direction(values.Get("direction"))
	if q.Direction != "" && q.Direction != loghistory.Older && q.Direction != loghistory.Newer {
		return q, "direction"
	}
	if cursor := values.Get("cursor"); cursor != "" {
		q.Cursor, err = loghistory.DecodeCursor(cursor)
		if err != nil {
			return q, "cursor"
		}
	}
	if limit := values.Get("limit"); limit != "" {
		q.Limit, err = strconv.Atoi(limit)
		if err != nil || q.Limit < 1 || q.Limit > loghistory.MaxPageLimit {
			return q, "limit"
		}
	}
	if filter := values.Get("filter"); filter != "" {
		const maxEncodedFilterBytes = 64 << 10
		decoder := json.NewDecoder(strings.NewReader(filter))
		decoder.DisallowUnknownFields()
		if len(filter) > maxEncodedFilterBytes || !json.Valid([]byte(filter)) ||
			decoder.Decode(&q.Filter) != nil || q.Filter.Validate() != nil {
			return q, "filter"
		}
	}
	return q, ""
}
