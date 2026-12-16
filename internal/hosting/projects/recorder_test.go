package projects

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestHostingOverviewLateCompletionAndGap(t *testing.T) {
	s, ids, end := overviewFixture(t)
	// Drive the flushes explicitly to keep the test independent of the clock.
	r := &RequestRecorder{store: s, replica: uuid.NewString(), minutes: make(map[minuteKey]*requestMinute)}
	at := end.Add(-time.Minute)
	read := func() *Traffic {
		return environmentTraffic(t.Context(), s.DB, "one", &Environment{ID: "p", Project: Project{ID: "p"}}, end)
	}
	r.RecordRequest("one", ids["web"], at, 20*time.Millisecond, 499)
	r.flush(false)
	r.RecordRequest("one", ids["web"], at, 40*time.Millisecond, 503)
	r.RecordRequest("one", ids["web"], at, 20*time.Millisecond, 200)
	r.flush(false)
	v := read()
	require.NotNil(t, v)
	require.False(t, v.Partial)
	require.Equal(t, 20.0, v.P50ResponseMS)
	require.Equal(t, 1.0/3, v.FailureFraction)
	require.EqualValues(t, 3, *v.Minutes[59].Requests)
	var n int
	require.NoError(t, s.DB.Get(&n, "SELECT count(*) FROM hosting_request_minutes"))
	require.Equal(t, 1, n)

	pgscratch.MustExec(t, s.DB, "ALTER TABLE hosting_request_minutes RENAME TO offline")
	r.RecordRequest("one", ids["web"], at, time.Second, 504)
	r.flush(false)
	pgscratch.MustExec(t, s.DB, "ALTER TABLE offline RENAME TO hosting_request_minutes")
	r.RecordRequest("two", ids["foreign"], at, time.Second, 200)
	r.flush(true)
	v = read()
	require.NotNil(t, v)
	require.True(t, v.Partial)
	require.EqualValues(t, 3, *v.Minutes[59].Requests)
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	require.Contains(t, string(raw), `"partial":true`)
	other := environmentTraffic(t.Context(), s.DB, "two", &Environment{ID: "foreign", Project: Project{ID: "foreign"}}, end)
	require.NotNil(t, other)
	require.False(t, other.Partial)
}

func TestHostingResponseBins(t *testing.T) {
	require.Equal(t, 0.1, responseMS(responseBin(100*time.Microsecond)))
	for d := time.Millisecond; d <= time.Hour; d += d / 20 {
		ms := float64(d) / float64(time.Millisecond)
		require.InDelta(t, ms, responseMS(responseBin(d)), max(.5, .045*ms))
	}
	require.Equal(t, 255, responseBin(24*time.Hour))
}
