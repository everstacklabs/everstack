package keys

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const expiresFlagHelp = "when the key stops working: never, a duration (7d, 30d, 90d, 1y, 12h), " +
	"a date (2027-01-31, valid through the end of that local day), or an RFC 3339 time. " +
	"Expiry cannot be changed after creation"

// parseExpiry turns an --expires value into the moment the key expires,
// counted from now. nil means the key never expires.
func parseExpiry(value string, now time.Time) (*time.Time, error) {
	raw := strings.TrimSpace(strings.ToLower(value))
	if raw == "" || raw == "never" {
		return nil, nil
	}
	if at, ok, err := parseRelativeExpiry(raw, now); ok || err != nil {
		if err != nil {
			return nil, err
		}
		return &at, nil
	}
	if day, err := time.ParseInLocation("2006-01-02", raw, now.Location()); err == nil {
		// A date lasts to the end of that local day, matching the console.
		// It must be after today, like the console's date picker.
		if !day.After(startOfDay(now)) {
			return nil, fmt.Errorf("--expires date must be after today")
		}
		at := time.Date(day.Year(), day.Month(), day.Day(), 23, 59, 59, 0, now.Location())
		return &at, nil
	}
	if at, err := time.Parse(time.RFC3339, strings.TrimSpace(value)); err == nil {
		if !at.After(now) {
			return nil, fmt.Errorf("--expires time must be in the future")
		}
		return &at, nil
	}
	return nil, fmt.Errorf("--expires %q is not valid: use never, a duration like 30d or 1y, a date like 2027-01-31, or an RFC 3339 time", value)
}

// parseRelativeExpiry reads "<n>h", "<n>d", "<n>w" or "<n>y". Other units are
// refused rather than guessed: "6m" could mean minutes or months, and an
// expiry cannot be corrected after creation. ok is false when the value does
// not look relative at all.
func parseRelativeExpiry(raw string, now time.Time) (time.Time, bool, error) {
	if len(raw) < 2 || strings.ContainsAny(raw, ":T") || strings.Count(raw, "-") > 1 {
		return time.Time{}, false, nil
	}
	n, err := strconv.Atoi(raw[:len(raw)-1])
	if err != nil {
		return time.Time{}, false, nil
	}
	if n <= 0 {
		return time.Time{}, true, fmt.Errorf("--expires must be a positive duration")
	}
	switch raw[len(raw)-1] {
	case 'h':
		return now.Add(time.Duration(n) * time.Hour), true, nil
	case 'd':
		return now.AddDate(0, 0, n), true, nil
	case 'w':
		return now.AddDate(0, 0, 7*n), true, nil
	case 'y':
		return now.AddDate(n, 0, 0), true, nil
	default:
		return time.Time{}, true, fmt.Errorf("--expires unit must be h, d, w or y (for example 12h, 30d, 2w, 1y)")
	}
}

func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// expiryLabel is how a key's expiry reads in tables.
func expiryLabel(view apiKeyView) string {
	switch {
	case view.ExpiresAt == "":
		return "never"
	case view.Expired:
		return view.ExpiresAt + " (expired)"
	default:
		return view.ExpiresAt
	}
}
