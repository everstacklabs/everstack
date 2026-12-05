package issues

import (
	"strings"
	"testing"
	"time"
)

// The registry moves first seen back (an occurrence aged out of the trace
// store), never forward, and leaves groups it does not hold alone; is_new
// follows the moved first seen.
func TestApplyRegistryFirstSeen(t *testing.T) {
	t0 := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	aggs := []IssueAgg{
		{Fingerprint: "aa", FirstSeen: t0},
		{Fingerprint: "bb", FirstSeen: t0},
		{Fingerprint: "cc", FirstSeen: t0},
	}
	applyRegistryFirstSeen(aggs, map[string]time.Time{
		"aa": t0.Add(-40 * 24 * time.Hour), // past the retention
		"bb": t0.Add(time.Hour),            // later: ignored
	})
	if !aggs[0].FirstSeen.Equal(t0.Add(-40*24*time.Hour)) || !aggs[1].FirstSeen.Equal(t0) || !aggs[2].FirstSeen.Equal(t0) {
		t.Fatalf("first seen = %v %v %v", aggs[0].FirstSeen, aggs[1].FirstSeen, aggs[2].FirstSeen)
	}
	retention := t0.Add(-Retention)
	from := t0.Add(-time.Hour)
	iss := mergeIssue(aggs[0], nil)
	windowSignals(&iss, from, t0.Add(time.Hour), retention)
	if iss.IsNew {
		t.Fatal("an issue the registry has seen 40 days ago reads as new")
	}
	iss = mergeIssue(aggs[2], nil)
	windowSignals(&iss, from, t0.Add(time.Hour), retention)
	if !iss.IsNew {
		t.Fatal("without a registry row the lookback still decides")
	}
}

// The alert's spike rule is the list's, with the rule's minimum.
func TestSpikeAlertMatchesTheListRule(t *testing.T) {
	for _, c := range []struct {
		count, prev int64
		isNew       bool
	}{{9, 0, false}, {10, 0, false}, {10, 0, true}, {30, 10, false}, {29, 10, false}, {300, 99, true}, {0, 0, false}} {
		if got, want := SpikeAlert(c.count, c.prev, 0, c.isNew), isSpiking(c.count, c.prev, c.isNew, true, true); got != want {
			t.Fatalf("%+v: alert %v, list %v", c, got, want)
		}
	}
	if SpikeAlert(15, 0, 20, false) || !SpikeAlert(25, 0, 20, false) || !SpikeAlert(4, 1, 3, false) {
		t.Fatal("the rule's minimum is not applied")
	}
}

func TestNotificationText(t *testing.T) {
	testAPIKey := "sk-" + strings.Repeat("x", 48)
	in := "auth failed for key " + testAPIKey + "\nfrom 10.1.2.3, call +1 415 555 0100"
	out := NotificationText(in)
	for _, leak := range []string{testAPIKey, "10.1.2.3", "415 555 0100", "\n"} {
		if strings.Contains(out, leak) {
			t.Fatalf("%q kept %q", out, leak)
		}
	}
	long := NotificationText(strings.Repeat("x", 500))
	if len([]rune(long)) != maxNotificationTitle+3 || !strings.HasSuffix(long, "...") {
		t.Fatalf("long title: %d runes", len([]rune(long)))
	}
}

func TestMuted(t *testing.T) {
	now := time.Now()
	later, earlier := now.Add(time.Hour), now.Add(-time.Hour)
	for _, c := range []struct {
		st   *IssueState
		want bool
	}{
		{nil, false},
		{&IssueState{Status: StatusUnresolved}, false},
		{&IssueState{Status: StatusIgnored}, true},
		{&IssueState{Status: StatusUnresolved, SnoozeUntil: &later}, true},
		{&IssueState{Status: StatusUnresolved, SnoozeUntil: &earlier}, false},
		{&IssueState{Status: StatusResolved}, false},
	} {
		if got := Muted(c.st, now); got != c.want {
			t.Fatalf("%+v: %v", c.st, got)
		}
	}
}

// Alert notifications are timeline entries of their own kind, named after
// the rule, and stay out of the legacy activity field.
func TestTimelineAlertEntries(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	acts := []IssueActivity{
		{ID: 1, Actor: "system", Action: ActionAlertNew, Note: "New issue", CreatedAt: at},
		{ID: 2, Actor: "system", Action: ActionAlertSpike, Note: "Issue spiking", CreatedAt: at.Add(time.Minute)},
		{ID: 3, Actor: "u1", Action: StatusResolved, FromStatus: "unresolved", ToStatus: "resolved", CreatedAt: at.Add(2 * time.Minute)},
	}
	entries, _ := buildTimeline(acts, nil, time.Time{}, nil, Caller{}, nil)
	var alertsSeen []string
	for _, e := range entries {
		if e.Kind == KindAlert {
			if e.ActorDisplay != displaySystem {
				t.Fatalf("alert actor = %q", e.ActorDisplay)
			}
			alertsSeen = append(alertsSeen, e.Action+":"+e.AlertRuleName)
		}
	}
	if strings.Join(alertsSeen, ",") != "spike:Issue spiking,new:New issue" {
		t.Fatalf("alert entries = %v", alertsSeen)
	}
	if legacy := legacyActivity(acts); len(legacy) != 1 || legacy[0].ID != 3 {
		t.Fatalf("legacy activity = %+v", legacy)
	}
}
