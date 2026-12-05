package issues

import (
	"context"
	"errors"
	"testing"
	"time"
)

const (
	fpA = "f1f1f1f1f1f1f1f1"
	fpB = "e2e2e2e2e2e2e2e2"
)

var timeZero time.Time

func sampleLink(tenant, fp string, repoID int64, number int, state string) GitHubLink {
	return GitHubLink{
		TenantID: tenant, Fingerprint: fp, InstallationID: 501, AppID: 11, RepositoryID: repoID,
		RepositoryFullName: "acme/api", IssueID: int64(9000 + number), Number: number, Kind: GitHubKindIssue,
		URL: GitHubItemURL("acme/api", GitHubKindIssue, number), Title: "t", State: state, CreatedBy: "u1",
	}
}

func TestGitHubLinksTenantIsolation_Postgres(t *testing.T) {
	s := NewPGStore(testPGDB(t))
	ctx := context.Background()
	actor := IssueActivity{Actor: "u1", ActorDisplay: "u1@example.com"}

	a, created, err := s.InsertGitHubLink(ctx, sampleLink("tA", fpA, 1, 5, GitHubStateClosed), ActionGitHubLinked, actor)
	if err != nil || !created {
		t.Fatalf("insert %v %v", created, err)
	}
	// The same item again: the existing link, nothing recorded.
	again, created, err := s.InsertGitHubLink(ctx, sampleLink("tA", fpA, 1, 5, GitHubStateOpen), ActionGitHubLinked, actor)
	if err != nil || created || again.ID != a.ID {
		t.Fatalf("duplicate %v %v %v", again, created, err)
	}
	// Tenant B links the very same item to its own issue of the same
	// fingerprint: a separate row.
	b, created, err := s.InsertGitHubLink(ctx, sampleLink("tB", fpA, 1, 5, GitHubStateOpen), ActionGitHubLinked, actor)
	if err != nil || !created || b.ID == a.ID {
		t.Fatalf("tenant B %v %v", created, err)
	}
	open, _, err := s.InsertGitHubLink(ctx, sampleLink("tA", fpA, 1, 6, GitHubStateOpen), ActionGitHubCreated, actor)
	if err != nil {
		t.Fatal(err)
	}

	if links, err := s.ListGitHubLinks(ctx, "tA", fpA); err != nil || len(links) != 2 {
		t.Fatalf("A links %d %v", len(links), err)
	}
	if links, err := s.ListGitHubLinks(ctx, "tB", fpA); err != nil || len(links) != 1 || links[0].ID != b.ID {
		t.Fatalf("B links %v %v", links, err)
	}
	// Primary: the open link wins over the closed one.
	prim, err := s.PrimaryGitHubLinks(ctx, "tA", []string{fpA, fpB})
	if err != nil || prim[fpA].ID != open.ID || len(prim) != 1 {
		t.Fatalf("primary %v %v", prim, err)
	}

	// Lookups by id are tenant-scoped: B cannot read, refresh or unlink A's.
	if _, err := s.GetGitHubLink(ctx, "tB", a.ID); !errors.Is(err, ErrGitHubLinkNotFound) {
		t.Fatalf("B reads A's link: %v", err)
	}
	if _, err := s.UpdateGitHubLinkState(ctx, "tB", a.ID, "x", GitHubStateOpen, ""); !errors.Is(err, ErrGitHubLinkNotFound) {
		t.Fatalf("B refreshes A's link: %v", err)
	}
	if _, err := s.DeleteGitHubLink(ctx, "tB", a.ID, actor); !errors.Is(err, ErrGitHubLinkNotFound) {
		t.Fatalf("B unlinks A's link: %v", err)
	}
	if _, err := s.DeleteGitHubLink(ctx, "tA", "not-a-uuid", actor); !errors.Is(err, ErrGitHubLinkNotFound) {
		t.Fatalf("malformed id: %v", err)
	}

	// A refresh that changes nothing keeps updated_at.
	same, err := s.UpdateGitHubLinkState(ctx, "tA", a.ID, "t", GitHubStateClosed, "")
	if err != nil || !same.UpdatedAt.Equal(a.UpdatedAt) || !same.LastSyncedAt.After(a.LastSyncedAt) {
		t.Fatalf("unchanged refresh %v %v", same, err)
	}
	changed, err := s.UpdateGitHubLinkState(ctx, "tA", a.ID, "t2", GitHubStateOpen, "reopened")
	if err != nil || !changed.UpdatedAt.After(a.UpdatedAt) || changed.State != GitHubStateOpen {
		t.Fatalf("changed refresh %v %v", changed, err)
	}

	if _, err := s.DeleteGitHubLink(ctx, "tA", a.ID, actor); err != nil {
		t.Fatal(err)
	}
	acts, err := s.ListActivity(ctx, "tA", fpA, 10)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, x := range acts {
		got[x.Action]++
		if x.Note == "" {
			t.Fatalf("activity without the URL: %+v", x)
		}
	}
	if got[ActionGitHubLinked] != 1 || got[ActionGitHubCreated] != 1 || got[ActionGitHubUnlinked] != 1 {
		t.Fatalf("activity %v", got)
	}
	if acts, _ := s.ListActivity(ctx, "tB", fpA, 10); len(acts) != 1 {
		t.Fatalf("B activity %v", acts)
	}
}

func TestGitHubLinkCap_Postgres(t *testing.T) {
	s := NewPGStore(testPGDB(t))
	ctx := context.Background()
	for i := 1; i <= MaxGitHubLinksPerIssue; i++ {
		if _, _, err := s.InsertGitHubLink(ctx, sampleLink("tA", fpA, 1, i, GitHubStateOpen), ActionGitHubLinked, IssueActivity{Actor: "u1"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.InsertGitHubLink(ctx, sampleLink("tA", fpA, 1, 99, GitHubStateOpen), ActionGitHubLinked, IssueActivity{Actor: "u1"}); !errors.Is(err, ErrGitHubLinkLimit) {
		t.Fatalf("cap: %v", err)
	}
	// Re-linking an existing item at the cap is not an error.
	if _, created, err := s.InsertGitHubLink(ctx, sampleLink("tA", fpA, 1, 3, GitHubStateOpen), ActionGitHubLinked, IssueActivity{Actor: "u1"}); err != nil || created {
		t.Fatalf("existing at cap %v %v", created, err)
	}
}

func TestGitHubTimelineEntries(t *testing.T) {
	acts := []IssueActivity{
		{ID: 1, Actor: "u1", Action: ActionGitHubCreated, Note: "https://github.com/acme/api/issues/6"},
		{ID: 2, Actor: "u1", Action: ActionGitHubUnlinked, Note: "https://github.com/acme/api/issues/5"},
		{ID: 3, Actor: "u1", Action: "resolved", FromStatus: "unresolved", ToStatus: "resolved"},
	}
	entries, _ := buildTimeline(acts, nil, timeZero, nil, Caller{UserID: "u1"}, nil)
	kinds := map[string]TimelineEntry{}
	for _, e := range entries {
		kinds[e.Action] = e
	}
	if e := kinds["created"]; e.Kind != KindGitHub || e.URL != "https://github.com/acme/api/issues/6" || e.ActorDisplay != "You" {
		t.Fatalf("created %+v", e)
	}
	if e := kinds["unlinked"]; e.Kind != KindGitHub || e.URL == "" {
		t.Fatalf("unlinked %+v", e)
	}
	if legacy := legacyActivity(acts); len(legacy) != 1 || legacy[0].Action != "resolved" {
		t.Fatalf("legacy activity carries GitHub rows: %+v", legacy)
	}
}
