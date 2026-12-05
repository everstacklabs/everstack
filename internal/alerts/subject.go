package alerts

import (
	"strconv"
	"strings"
	"time"
)

// Event subjects for event-driven rules. A subject names one episode: the
// rule notifies it once (uq_alert_events_keyed_subject).

// IssueSubjectNew keys an issue's "new" alert: once per fingerprint.
func IssueSubjectNew(fingerprint string) string { return "new:" + fingerprint }

// IssueSubjectRegressed keys a regression episode: once per fingerprint and
// resolution. Resolving the issue again starts a new episode.
func IssueSubjectRegressed(fingerprint string, resolvedAt time.Time) string {
	return "regressed:" + fingerprint + ":" + strconv.FormatInt(resolvedAt.UTC().UnixMicro(), 10)
}

// IssueSubjectSpike keys a spike: at most once per fingerprint and hour.
func IssueSubjectSpike(fingerprint string, at time.Time) string {
	return "spike:" + fingerprint + ":" + at.UTC().Truncate(time.Hour).Format("2006-01-02T15")
}

// EvalRunSubject keys an eval regression: once per run.
func EvalRunSubject(runID string) string { return "eval_run:" + runID }

// IssueFingerprintFromSubject returns the issue fingerprint an issue alert
// subject is about, or "" for any other subject.
func IssueFingerprintFromSubject(subject string) string {
	kind, rest, ok := strings.Cut(subject, ":")
	if !ok {
		return ""
	}
	switch kind {
	case "new":
		return rest
	case "regressed", "spike":
		fp, _, ok := strings.Cut(rest, ":")
		if !ok {
			return ""
		}
		return fp
	}
	return ""
}
