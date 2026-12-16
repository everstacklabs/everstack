package usage

import (
	"database/sql"
	"math/big"
	"math/rand/v2"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestStartedSecondsAndSignedSlices(t *testing.T) {
	start := time.Date(2026, time.December, 31, 23, 59, 59, 650000000, time.UTC)
	rng := rand.New(rand.NewPCG(1, 2))
	for i := 0; i < 1000; i++ {
		end := start.Add(time.Duration(2 + rng.Int64N(int64(24*time.Hour))))
		split := start.Add(time.Duration(rng.Int64N(int64(end.Sub(start)))))
		duration := startedSeconds(start, end)
		a := allocation{ID: "run", Meter: "raw", Machine: "m", Inc: "old", Class: "linux-cpu", CPU: 1000, Memory: 1024,
			Start: start, End: sql.NullTime{Time: end, Valid: true}, Duration: duration, Record: 9, Gross: "123.456789"}
		base := member{owner: owner{Machine: "m", Inc: "old"}, Meter: "raw"}
		wrong := base
		wrong.Inc = "replacement"
		other := base
		other.Meter = "other"
		var p postings
		a.measure(&p, []binding{
			{member: base, ID: "a", From: start, Through: split},
			{member: base, ID: "b", From: split, Through: end},
			{member: wrong, ID: "c", From: start, Through: end},
			{member: other, ID: "d", From: start, Through: end},
		}, end, monthStart(start))
		total := map[string]int64{}
		for _, row := range p.rows {
			require.Contains(t, []string{"a", "b"}, row.Binding)
			require.Equal(t, monthStart(row.Start).Format(time.DateOnly), row.Month)
			require.True(t, !row.End.After(monthStart(row.Start).AddDate(0, 1, 0)))
			n, err := strconv.ParseInt(row.Quantity, 10, 64)
			require.NoError(t, err)
			total[row.Metric] += n
		}
		require.Equal(t, duration, total["compute"])
		require.Equal(t, 1000*duration, total["compute.cpu"])
		require.Equal(t, 1024*duration, total["compute.memory"])
		require.EqualValues(t, 34294, total["compute.sandbox_charge"])
	}
}

func TestUTCMonthLengthsAndDST(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	for _, tt := range []struct {
		date string
		days int
	}{
		{"2027-02", 28}, {"2028-02", 29}, {"2028-04", 30}, {"2027-03", 31}, {"2027-11", 30},
	} {
		start, err := time.Parse(monthLayout, tt.date)
		require.NoError(t, err)
		end := start.AddDate(0, 1, 0)
		calls := 0
		splitMonths(start.In(loc), end.In(loc), func(m, from, to time.Time) {
			calls++
			require.Equal(t, start, m)
			require.Equal(t, int64(tt.days*86400), startedSeconds(from, to))
		})
		require.Equal(t, 1, calls)
	}
	for _, span := range []struct {
		month      time.Month
		day, hours int
	}{{time.March, 14, 23}, {time.November, 7, 25}} {
		from := time.Date(2027, span.month, span.day, 0, 0, 0, 0, loc)
		require.Equal(t, int64(span.hours*3600), startedSeconds(from, from.AddDate(0, 0, 1)))
	}
}

func TestProportionalBuildMillisecondsAndBoundaryOrder(t *testing.T) {
	start := time.Date(2028, time.February, 29, 23, 59, 59, 500000000, time.UTC)
	b := build{ID: "attempt", Start: start, End: start.Add(3 * time.Second), Elapsed: 2501, Verified: true}
	var p postings
	b.measure(&p, nil, monthStart(start))
	require.Len(t, p.rows, 2)
	require.Equal(t, "416", p.rows[0].Quantity)
	require.Equal(t, "2085", p.rows[1].Quantity)
	require.Equal(t, "2028-02-01", p.rows[0].Month)
	require.Equal(t, "2028-03-01", p.rows[1].Month)
	require.Equal(t, 1, peak([]edge{{start, 1}, {start.Add(time.Second), 1}, {start.Add(time.Second), -1}, {start.Add(2 * time.Second), -1}}))
}

func TestLargestRemainderAndReversal(t *testing.T) {
	for _, sign := range []int64{1, -1} {
		one, two := &Row{}, &Row{}
		total := &estimate{total: *big.NewRat(sign, 1)}
		for _, line := range []*Row{one, two} {
			total.children = append(total.children, &estimate{total: *big.NewRat(sign, 2), line: line})
		}
		total.assign(big.NewInt(sign))
		require.Equal(t, strconv.FormatInt(sign, 10), *one.EstimateMicros)
		require.Equal(t, "0", *two.EstimateMicros)
	}
}

func TestCustomAndUnknownMachineShapes(t *testing.T) {
	for _, tc := range []struct {
		cpu, mem   int64
		class, dim string
	}{
		{500, 512, "linux-cpu", "nano"}, {1000, 1024, "linux-cpu", "small"}, {2000, 2048, "linux-cpu", "medium"},
		{4000, 4096, "linux-cpu", "large"}, {8000, 8192, "linux-cpu", "xlarge"}, {1000, 512, "linux-cpu", "custom-1000-512"},
		{0, 1024, "linux-cpu", "unknown"}, {1000, 1024, "", "unknown"},
	} {
		a := allocation{CPU: tc.cpu, Memory: tc.mem, Class: tc.class}
		require.Equal(t, tc.dim, a.dimension())
	}
	require.EqualValues(t, 0, milliCPU(.1234))
	require.Nil(t, shape("custom-0-512"))
	require.Nil(t, shape("custom-1000-not-a-number"))
	require.EqualValues(t, 1000, shape("custom-1000-512").CPUMillis)
}
