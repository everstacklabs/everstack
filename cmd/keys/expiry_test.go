package keys

import (
	"testing"
	"time"
)

func TestParseExpiry(t *testing.T) {
	loc := time.FixedZone("IST", 5*3600+1800)
	now := time.Date(2026, 12, 2, 15, 30, 0, 0, loc)
	at := func(t time.Time) *time.Time { return &t }

	for _, tc := range []struct {
		in      string
		want    *time.Time
		wantErr bool
	}{
		{in: "", want: nil},
		{in: "never", want: nil},
		{in: "NEVER", want: nil},
		{in: "7d", want: at(now.AddDate(0, 0, 7))},
		{in: "30d", want: at(now.AddDate(0, 0, 30))},
		{in: "2w", want: at(now.AddDate(0, 0, 14))},
		{in: "1y", want: at(now.AddDate(1, 0, 0))},
		{in: "12h", want: at(now.Add(12 * time.Hour))},
		{in: "2026-12-03", want: at(time.Date(2026, 12, 3, 23, 59, 59, 0, loc))},
		{in: "2027-01-31T10:00:00Z", want: at(time.Date(2027, 1, 31, 10, 0, 0, 0, time.UTC))},
		{in: "2026-12-02", wantErr: true}, // today: the console requires a later date
		{in: "2026-11-30", wantErr: true},
		{in: "2020-01-01T00:00:00Z", wantErr: true},
		{in: "0d", wantErr: true},
		{in: "-5d", wantErr: true},
		{in: "-1h", wantErr: true},
		{in: "tomorrow", wantErr: true},
		{in: "30", wantErr: true},
		{in: "6m", wantErr: true}, // minutes or months: refused, not guessed
		{in: "90s", wantErr: true},
		{in: "1h30m", wantErr: true},
		{in: "2027-1-31", wantErr: true},
	} {
		got, err := parseExpiry(tc.in, now)
		if tc.wantErr {
			if err == nil {
				t.Errorf("parseExpiry(%q) = %v, want error", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseExpiry(%q) error = %v", tc.in, err)
			continue
		}
		if (got == nil) != (tc.want == nil) || (got != nil && !got.Equal(*tc.want)) {
			t.Errorf("parseExpiry(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
