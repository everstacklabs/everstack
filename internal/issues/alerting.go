package issues

import (
	"context"
	"time"
)

// Helpers the issue alerts loop (internal/issues/issuealerts) uses, kept
// here so it applies the list's own rules.

// CH returns the trace store reads.
func (s *Service) CH() *CHStore { return s.ch }

// PG returns the Postgres store.
func (s *Service) PG() *PGStore { return s.pg }

// GroupUsersIn counts distinct end users per group over [from, to), through
// the list's users cache.
func (s *Service) GroupUsersIn(ctx context.Context, tenantID string, from, to time.Time, fingerprints []string) (map[string]int64, error) {
	if len(fingerprints) == 0 {
		return map[string]int64{}, nil
	}
	r, err := s.readUsers(ctx, tenantID, UsersQuery{From: from, To: to}, fingerprints)
	if err != nil {
		return nil, err
	}
	return r.perGroup, nil
}

// SpikeAlert is the list's spike rule (isSpiking) for an alert over a
// window whose previous window lies inside the retention, with the rule's
// minimum events (the list's 10 when minCount is not positive): at least
// minCount events and at least 3 times the previous window, and a previous
// window of 0 only for an issue that is not new.
func SpikeAlert(count, previous, minCount int64, isNew bool) bool {
	if minCount <= 0 {
		minCount = spikeMinCount
	}
	if count < minCount {
		return false
	}
	if previous == 0 {
		return !isNew
	}
	return count >= spikeRatio*previous
}

// maxNotificationTitle caps an issue title in a notification.
const maxNotificationTitle = 200

// NotificationText prepares error text for a notification sent outside
// Everstack (Slack, Discord, Telegram, a webhook): the scrub applied to
// GitHub issue bodies (credentials, personal data, IP addresses, phone
// numbers), on one line, at most 200 characters.
func NotificationText(s string) string {
	s = singleLine(scrubText(s))
	if r := []rune(s); len(r) > maxNotificationTitle {
		s = string(r[:maxNotificationTitle]) + "..."
	}
	return s
}

// Muted reports whether triage state silences alerts for an issue: ignored,
// or snoozed until after now.
func Muted(st *IssueState, now time.Time) bool {
	if st == nil {
		return false
	}
	if st.Status == StatusIgnored {
		return true
	}
	return st.SnoozeUntil != nil && st.SnoozeUntil.After(now)
}
