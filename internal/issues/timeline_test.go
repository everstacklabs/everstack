package issues

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestBuildTimeline(t *testing.T) {
	t0 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	deleted := at(9)
	acts := []IssueActivity{
		{ID: 7, Actor: "u-me", Action: StatusResolved, FromStatus: StatusUnresolved, ToStatus: StatusResolved, CreatedAt: at(5)},
		{ID: 6, Actor: "u-other", ActorDisplay: "sam@example.com", Action: ActionAssigned, Note: "sam@example.com", CreatedAt: at(4)},
		{ID: 5, Actor: "u-old", Action: ActionLabeled, Note: "p1", CreatedAt: at(3)},
		{ID: 4, Actor: "system", Action: ActionUnlabeled, Note: "p2", CreatedAt: at(3)},
	}
	comments := []Comment{
		{ID: "c2", AuthorID: "u-other", AuthorDisplay: "sam@example.com", Body: "theirs", CreatedAt: at(8), UpdatedAt: at(8)},
		{ID: "c1", AuthorID: "u-me", Body: "mine", CreatedAt: at(6), UpdatedAt: at(7)},
		{ID: "c0", AuthorID: "u-other", Body: "", CreatedAt: at(2), UpdatedAt: deleted, DeletedAt: &deleted},
	}
	regressed := at(10)
	me := Caller{UserID: "u-me"}
	got, more := buildTimeline(acts, comments, at(1), &regressed, me)
	if more {
		t.Fatal("has more")
	}
	var order []string
	for _, e := range got {
		order = append(order, e.ID)
	}
	want := "[regressed comment:c2 comment:c1 activity:7 activity:6 activity:5 activity:4 comment:c0 first_seen]"
	if fmt.Sprint(order) != want {
		t.Fatalf("order %v\nwant  %s", order, want)
	}
	byID := map[string]TimelineEntry{}
	for _, e := range got {
		byID[e.ID] = e
	}
	check := func(id string, ok bool, what string) {
		t.Helper()
		if !ok {
			t.Fatalf("%s: %s: %+v", id, what, byID[id])
		}
	}
	e := byID["activity:7"]
	check("activity:7", e.Kind == KindStatus && e.ActorDisplay == "You" && e.ToStatus == StatusResolved && e.Action == StatusResolved, "status by me")
	e = byID["activity:6"]
	check("activity:6", e.Kind == KindAssignment && e.ActorDisplay == "sam@example.com" && e.Assignee == "sam@example.com", "assignment snapshot")
	e = byID["activity:5"]
	check("activity:5", e.Kind == KindLabel && e.Action == "added" && e.Label == "p1" && e.ActorDisplay == "A teammate", "old row, no snapshot")
	e = byID["activity:4"]
	check("activity:4", e.Action == "removed" && e.ActorDisplay == "System", "system unlabel")
	e = byID["comment:c1"]
	check("comment:c1", e.CanEdit && e.Editable && e.Edited && e.ActorDisplay == "You" && e.CommentID == "c1", "own edited comment")
	e = byID["comment:c2"]
	check("comment:c2", !e.CanEdit && !e.Editable && !e.Edited && e.Body == "theirs", "teammate comment for a member")
	e = byID["comment:c0"]
	check("comment:c0", e.Deleted && e.Body == "" && !e.Editable && !e.CanEdit && !e.Edited, "deleted marker")
	check("regressed", byID["regressed"].Kind == KindRegressed && byID["regressed"].At.Equal(regressed), "regressed")
	check("first_seen", byID["first_seen"].Kind == KindFirstSeen, "first seen")

	// An admin may delete (editable) but not edit someone else's comment.
	got, _ = buildTimeline(nil, comments[:1], time.Time{}, nil, Caller{UserID: "u-admin", Admin: true})
	if !got[0].Editable || got[0].CanEdit {
		t.Fatalf("admin view %+v", got[0])
	}
	// Without a user (an API key), nothing is editable even with Admin set,
	// and nobody is "You".
	got, _ = buildTimeline(acts[:1], comments[:2], time.Time{}, nil, Caller{Admin: true})
	for _, e := range got {
		if e.Editable || e.CanEdit || e.ActorDisplay == "You" {
			t.Fatalf("no-user view %+v", e)
		}
	}
	// Nothing at all: an empty timeline, not derived events at zero time.
	if got, more := buildTimeline(nil, nil, time.Time{}, nil, me); len(got) != 0 || more {
		t.Fatalf("empty %+v", got)
	}
}

func TestBuildTimeline_Cap(t *testing.T) {
	t0 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	acts := make([]IssueActivity, 150)
	for i := range acts {
		acts[i] = IssueActivity{ID: int64(i), Actor: "u", Action: StatusResolved, CreatedAt: t0.Add(time.Duration(i) * time.Minute)}
	}
	comments := make([]Comment, 100)
	for i := range comments {
		at := t0.Add(time.Duration(i)*time.Minute + 30*time.Second)
		comments[i] = Comment{ID: fmt.Sprintf("c%03d", i), AuthorID: "u", Body: "b", CreatedAt: at, UpdatedAt: at}
	}
	got, more := buildTimeline(acts, comments, t0.Add(-time.Hour), nil, Caller{})
	if len(got) != MaxTimeline || !more {
		t.Fatalf("len %d more %v", len(got), more)
	}
	// The newest are kept; first seen (the oldest) is what falls off.
	for _, e := range got {
		if e.Kind == KindFirstSeen {
			t.Fatal("first seen kept over newer entries")
		}
	}
	// A source at its read cap means there may be more even under the cap.
	full := make([]IssueActivity, MaxActivityRead)
	if _, more := buildTimeline(full[:10], nil, time.Time{}, nil, Caller{}); more {
		t.Fatal("10 rows is not more")
	}
	if _, more := buildTimeline(full, nil, time.Time{}, nil, Caller{}); !more {
		t.Fatal("a read at its cap has more")
	}
}

func TestLegacyActivityDropsLabels(t *testing.T) {
	got := legacyActivity([]IssueActivity{{Action: StatusResolved}, {Action: ActionLabeled}, {Action: ActionAssigned}, {Action: ActionUnlabeled}})
	if len(got) != 2 || got[0].Action != StatusResolved || got[1].Action != ActionAssigned {
		t.Fatalf("%+v", got)
	}
}

func TestScrubStacktrace(t *testing.T) {
	in := "Traceback (most recent call last):\n  File \"/app/pay.py\", line 3, in charge\n" +
		"requests.exceptions.HTTPError: 401 for url: https://api.example.com/v1?token=abc123&x=1\n\n"
	got := ScrubStacktrace(in)
	if strings.Contains(got, "abc123") || !strings.Contains(got, "token=[redacted]&x=1") || strings.HasSuffix(got, "\n") {
		t.Fatalf("scrubbed %q", got)
	}
	if ScrubStacktrace("") != "" || ScrubStacktrace("\n\n") != "" {
		t.Fatal("empty")
	}
	// Over the cap: the tail (the failing frame) is kept, cut at a line.
	long := strings.Repeat("  frame line\n", 5000) + "ValueError: last"
	got = ScrubStacktrace(long)
	if len(got) > maxStacktrace+4 || !strings.HasPrefix(got, "...\n  frame line") || !strings.HasSuffix(got, "ValueError: last") {
		t.Fatalf("long: len %d prefix %q", len(got), got[:20])
	}
}

func TestScrubStacktrace_HugeLine(t *testing.T) {
	got := ScrubStacktrace(strings.Repeat("z", 50000) + "\nValueError: x")
	if len(got) < maxStacktrace-16 || !strings.HasSuffix(got, "ValueError: x") {
		t.Fatalf("huge line: len %d", len(got))
	}
}

func TestValidateCommentBodyAndDisplay(t *testing.T) {
	if got, err := ValidateCommentBody("a\r\nb\rc"); err != nil || got != "a\nb\nc" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := ValidateCommentBody("\xff\xfe"); err == nil {
		t.Fatal("invalid utf-8 accepted")
	}
	if got := SanitizeDisplay(" a​b\x00\n "); got != "a​b" {
		t.Fatalf("display %q", got)
	}
}
