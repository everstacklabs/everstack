package issues

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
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
	got, more := buildTimeline(acts, comments, at(1), &regressed, me, nil)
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
	got, _ = buildTimeline(nil, comments[:1], time.Time{}, nil, Caller{UserID: "u-admin", Admin: true}, nil)
	if !got[0].Editable || got[0].CanEdit {
		t.Fatalf("admin view %+v", got[0])
	}
	// Without a user (an API key), nothing is editable even with Admin set,
	// and nobody is "You".
	got, _ = buildTimeline(acts[:1], comments[:2], time.Time{}, nil, Caller{Admin: true}, nil)
	for _, e := range got {
		if e.Editable || e.CanEdit || e.ActorDisplay == "You" {
			t.Fatalf("no-user view %+v", e)
		}
	}
	// Nothing at all: an empty timeline, not derived events at zero time.
	if got, more := buildTimeline(nil, nil, time.Time{}, nil, me, nil); len(got) != 0 || more {
		t.Fatalf("empty %+v", got)
	}
}

// fakeNames is a DisplayResolver over a fixed map.
type fakeNames map[string]string

func (f fakeNames) Displays(_ context.Context, _ string, ids []string) (map[string]string, error) {
	out := map[string]string{}
	for _, id := range ids {
		if d, ok := f[id]; ok {
			out[id] = d
		}
	}
	return out, nil
}

// The timeline names people by resolving their ids; a stored snapshot is
// only the fallback for people the resolver no longer finds, so a forged or
// stale snapshot never shows for a current member.
func TestBuildTimeline_ResolvedNames(t *testing.T) {
	t0 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	acts := []IssueActivity{
		{ID: 3, Actor: "u-sam", ActorDisplay: "ceo@example.com", Action: StatusResolved, CreatedAt: t0},
		{ID: 2, Actor: "u-gone", ActorDisplay: "old@example.com", Action: StatusIgnored, CreatedAt: t0},
		{ID: 1, Actor: "u-nobody", Action: StatusIgnored, CreatedAt: t0},
	}
	comments := []Comment{{ID: "c", AuthorID: "u-sam", AuthorDisplay: "ceo@example.com", Body: "b", CreatedAt: t0, UpdatedAt: t0}}
	names := map[string]string{"u-sam": "sam@example.com"}
	got, _ := buildTimeline(acts, comments, time.Time{}, nil, Caller{UserID: "u-me"}, names)
	want := map[string]string{"activity:3": "sam@example.com", "activity:2": "old@example.com", "activity:1": "A teammate", "comment:c": "sam@example.com"}
	for _, e := range got {
		if e.ActorDisplay != want[e.ID] {
			t.Fatalf("%s reads as %q, want %q", e.ID, e.ActorDisplay, want[e.ID])
		}
	}
	if ids := timelineActors(acts, comments); len(ids) != 4 || ids[3] != "u-sam" {
		t.Fatalf("actors %v", ids)
	}
	// A snapshot with invisible characters is cleaned before it shows.
	got, _ = buildTimeline([]IssueActivity{{ID: 1, Actor: "u-x", ActorDisplay: "s\u200bam@example.com\u202e", CreatedAt: t0}}, nil, time.Time{}, nil, Caller{}, nil)
	if got[0].ActorDisplay != "sam@example.com" {
		t.Fatalf("snapshot %q", got[0].ActorDisplay)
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
	got, more := buildTimeline(acts, comments, t0.Add(-time.Hour), nil, Caller{}, nil)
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
	if _, more := buildTimeline(full[:10], nil, time.Time{}, nil, Caller{}, nil); more {
		t.Fatal("10 rows is not more")
	}
	if _, more := buildTimeline(full, nil, time.Time{}, nil, Caller{}, nil); !more {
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
	apiKey := "sk-" + strings.Repeat("AbCdEf0123456789", 3)
	in := "Traceback (most recent call last):\n  File \"/app/pay.py\", line 3, in charge\n" +
		"requests.exceptions.HTTPError: 401 for url: https://api.example.com/v1?token=abc123&x=1\n" +
		"psycopg.OperationalError: postgres://app:hunter2@db:5432/main\n" +
		"openai.AuthenticationError: Incorrect API key provided: " + apiKey + "\n\n"
	got := ScrubStacktrace(in)
	for _, secret := range []string{"abc123", "hunter2", "AbCdEf0123456789"} {
		if strings.Contains(got, secret) {
			t.Fatalf("%q left in %q", secret, got)
		}
	}
	if !strings.Contains(got, "token=[redacted]&x=1") || strings.HasSuffix(got, "\n") {
		t.Fatalf("scrubbed %q", got)
	}
	if ScrubStacktrace("") != "" || ScrubStacktrace("\n\n") != "" {
		t.Fatal("empty")
	}
	if got := ScrubMessage("dial postgres://u:pw@h/db"); got != "dial postgres://u:[redacted]@h/db" {
		t.Fatalf("message %q", got)
	}
}

func TestScrubStacktrace_KeepsBothEnds(t *testing.T) {
	var b strings.Builder
	b.WriteString("RuntimeError: outer\n")
	for i := 0; i < 4000; i++ {
		fmt.Fprintf(&b, "  at frame%05d (/srv/app.js:%d:1)\n", i, i)
	}
	b.WriteString("Caused by: ValueError: innermost")
	in := b.String()
	got := ScrubStacktrace(in)
	if len(got) > maxStacktrace+64 {
		t.Fatalf("len %d", len(got))
	}
	if !strings.HasPrefix(got, "RuntimeError: outer\n  at frame00000 ") || !strings.HasSuffix(got, "Caused by: ValueError: innermost") {
		t.Fatalf("ends: %q ... %q", got[:40], got[len(got)-40:])
	}
	marker := regexp.MustCompile(`\n\[\.\.\. (\d+) bytes truncated \.\.\.\]\n`)
	m := marker.FindStringSubmatch(got)
	if m == nil {
		t.Fatal("no marker")
	}
	parts := marker.Split(got, 2)
	n, _ := strconv.Atoi(m[1])
	if len(parts[0])+len(parts[1])+n != len(in) {
		t.Fatalf("head %d + tail %d + dropped %d != %d", len(parts[0]), len(parts[1]), n, len(in))
	}
	// Both cuts land on a line: the head ends with a whole frame and the
	// tail starts with one.
	if !strings.HasSuffix(parts[0], ":1)") || !strings.HasPrefix(parts[1], "  at frame") {
		t.Fatalf("cuts: %q | %q", parts[0][len(parts[0])-20:], parts[1][:20])
	}
	if len(parts[0]) > stackHeadBytes || len(parts[1]) > stackTailBytes {
		t.Fatalf("head %d tail %d", len(parts[0]), len(parts[1]))
	}
}

func TestScrubStacktrace_HugeLine(t *testing.T) {
	got := ScrubStacktrace(strings.Repeat("z", 50000) + "\nValueError: x")
	if len(got) < maxStacktrace-64 || !strings.HasSuffix(got, "ValueError: x") || !strings.HasPrefix(got, "zzzz") {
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
	// Cc and Cf are both dropped: zero-width space, bidi override, BOM.
	if got := SanitizeDisplay(" a\u200bb\x00\n\u202e\ufeff "); got != "ab" {
		t.Fatalf("display %q", got)
	}
}
