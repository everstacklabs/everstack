package apps

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
)

func TestPGReleaseLogsTailCursorAndOwnership(t *testing.T) {
	s, _ := setup(t)
	ctx := t.Context()
	deployment, err := s.Deploy(ctx, "t", "main", deployment())
	if err != nil {
		t.Fatal(err)
	}
	j, err := s.claim(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	for i := range 300 {
		fmt.Fprintf(&output, "%03d %s\n", i, strings.Repeat("x", 4070))
	}
	credential := "ghp_" + strings.Repeat("x", 36)
	output.WriteString("token=" + credential)
	s.captureReleaseOutput(ctx, j, "main", "build", output.String())
	first, err := s.ReleaseLogs(ctx, "t", "main", deployment.Pending, "")
	if err != nil || len(first.Lines) != releaseLogPageSize || !first.HasMore || strings.HasPrefix(first.Lines[0].Text, "000") {
		t.Fatalf("first page: %d lines, more=%t, error=%v", len(first.Lines), first.HasMore, err)
	}
	second, err := s.ReleaseLogs(ctx, "t", "main", deployment.Pending, first.NextCursor)
	if err != nil || len(second.Lines) == 0 || second.HasMore {
		t.Fatalf("second page: %d lines, more=%t, error=%v", len(second.Lines), second.HasMore, err)
	}
	last := second.Lines[len(second.Lines)-1]
	if last.Text != "token=[REDACTED]" || last.Phase != "build" || last.Timestamp.IsZero() || last.Cursor != second.NextCursor {
		t.Fatalf("last line: %+v", last)
	}
	later, err := s.ReleaseLogs(ctx, "t", "main", deployment.Pending, last.Cursor)
	if err != nil || len(later.Lines) != 0 || later.NextCursor != last.Cursor {
		t.Fatalf("empty poll: %+v, %v", later, err)
	}
	s.captureReleaseOutput(ctx, j, "main", "start", "ready")
	later, err = s.ReleaseLogs(ctx, "t", "main", deployment.Pending, last.Cursor)
	if err != nil || len(later.Lines) != 1 || later.Lines[0].Text != "ready" {
		t.Fatalf("new line poll: %+v, %v", later, err)
	}
	if last.Cursor != "v1:301" || later.NextCursor != "v1:302" ||
		later.Lines[0].Timestamp.Before(last.Timestamp.Add(-time.Microsecond)) {
		t.Fatalf("poll did not advance by one: %q to %q", last.Cursor, later.NextCursor)
	}
	if _, err := s.ReleaseLogs(ctx, "x", "main", deployment.Pending, ""); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("cross-tenant read: %v", err)
	}
	if _, err := s.ReleaseLogs(ctx, "t", "replica", deployment.Pending, ""); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("cross-app read: %v", err)
	}
}

func TestPGReleaseLogOrdinalsAreLocalAndSurviveTrimming(t *testing.T) {
	s, _ := setup(t)
	ctx := t.Context()
	a, err := s.Deploy(ctx, "t", "main", deployment())
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Deploy(ctx, "x", "other", deployment())
	if err != nil {
		t.Fatal(err)
	}
	// Use the legacy insert shape, with other tenant traffic between lines.
	insert := func(release, line string) {
		t.Helper()
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO sandbox_app_release_logs(release_id,phase,timestamp,text)
 VALUES ($1,'build',now(),$2)`, release, line); err != nil {
			t.Fatal(err)
		}
	}
	insert(a.Pending, "first")
	insert(b.Pending, "other tenant")
	insert(a.Pending, "second")
	aPage, err := s.ReleaseLogs(ctx, "t", "main", a.Pending, "")
	if err != nil || len(aPage.Lines) != 2 || aPage.Lines[0].Cursor != "v1:1" || aPage.NextCursor != "v1:2" {
		t.Fatalf("first app cursors: %+v, %v", aPage, err)
	}
	bPage, err := s.ReleaseLogs(ctx, "x", "other", b.Pending, "")
	if err != nil || len(bPage.Lines) != 1 || bPage.NextCursor != "v1:1" {
		t.Fatalf("second app cursor: %+v, %v", bPage, err)
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM sandbox_app_release_logs
 WHERE release_id=$1 AND text='first'`, a.Pending); err != nil {
		t.Fatal(err)
	}
	insert(a.Pending, "third")
	afterRemoved, err := s.ReleaseLogs(ctx, "t", "main", a.Pending, aPage.Lines[0].Cursor)
	if err != nil || len(afterRemoved.Lines) != 2 || afterRemoved.Lines[0].Text != "second" ||
		afterRemoved.Lines[0].Cursor != "v1:2" || afterRemoved.NextCursor != "v1:3" {
		t.Fatalf("poll after removed line: %+v, %v", afterRemoved, err)
	}
	afterRetained, err := s.ReleaseLogs(ctx, "t", "main", a.Pending, aPage.NextCursor)
	if err != nil || len(afterRetained.Lines) != 1 || afterRetained.Lines[0].Text != "third" || afterRetained.NextCursor != "v1:3" {
		t.Fatalf("poll after retained line: %+v, %v", afterRetained, err)
	}
	legacy, err := s.ReleaseLogs(ctx, "t", "main", a.Pending, "123456")
	if err != nil || !slices.Equal(legacy.Lines, afterRemoved.Lines) {
		t.Fatalf("legacy cursor did not replay the retained tail: %+v, %v", legacy, err)
	}
}

func TestPGReleaseHistoryRetention(t *testing.T) {
	for _, managed := range []bool{true, false} {
		name := "running port"
		if managed {
			name = "managed"
		}
		t.Run(name, func(t *testing.T) {
			s, g := setup(t)
			ctx := t.Context()
			req := deployment()
			if !managed {
				req.Source = nil
			}
			active, err := s.Deploy(ctx, "t", "main", req)
			if err != nil {
				t.Fatal(err)
			}
			if managed {
				active = cycle(t, s)
			}
			for _, peer := range []struct{ tenant, id string }{{"t", "replica"}, {"x", "other"}} {
				if _, err := s.Deploy(ctx, peer.tenant, peer.id, Request{Public: true, Port: 3000}); err != nil {
					t.Fatal(err)
				}
			}
			pgscratch.MustExec(t, s.DB,
				`UPDATE sandbox_app_releases SET created_at=now()-interval '2 days'`,
				// Future timestamps put the managed pending release outside the
				// newest 20 and exercise its protection as well as the active one.
				`INSERT INTO sandbox_app_releases(id,app_label,spec,state,created_at)
 SELECT sandbox_id||'-'||lpad(n::text,2,'0'),label,'{}','failed',now()+interval '1 day'
 FROM sandbox_apps CROSS JOIN generate_series(1,23) n`,
				`INSERT INTO sandbox_app_release_logs(release_id,phase,timestamp,text)
 SELECT id,'build',now(),'test output' FROM sandbox_app_releases`)

			req.Port++
			g.broken["main"] = !managed
			pending, err := s.Deploy(ctx, "t", "main", req)
			if managed && (err != nil || pending.Pending == "") || !managed && !errors.Is(err, ErrUnhealthy) {
				t.Fatalf("redeploy: %+v, %v", pending, err)
			}
			want := []string{active.Active}
			if managed {
				want = append(want, pending.Pending)
			}
			for n := 24 - releaseHistoryLimit; n <= 23; n++ {
				want = append(want, fmt.Sprintf("main-%02d", n))
			}
			var ids []string
			if err := s.DB.Select(&ids, `SELECT id FROM sandbox_app_releases WHERE app_label=$1 ORDER BY id`, active.Label); err != nil {
				t.Fatal(err)
			}
			slices.Sort(want)
			if !slices.Equal(ids, want) {
				t.Fatalf("retained releases = %v, want %v", ids, want)
			}
			var logCount int
			if err := s.DB.Get(&logCount, `SELECT count(*) FROM sandbox_app_release_logs l
 JOIN sandbox_app_releases r ON r.id=l.release_id
 WHERE r.app_label=$1 AND l.text='test output'`, active.Label); err != nil || logCount != releaseHistoryLimit+1 {
				t.Fatalf("retained logs = %d, error %v", logCount, err)
			}
			for _, id := range []string{"replica", "other"} {
				var releases, logs int
				if err := s.DB.QueryRow(`SELECT count(*),count(l.seq) FROM sandbox_apps a
 JOIN sandbox_app_releases r ON r.app_label=a.label LEFT JOIN sandbox_app_release_logs l ON l.release_id=r.id
 WHERE a.sandbox_id=$1`, id).Scan(&releases, &logs); err != nil || releases != 24 || logs != 24 {
					t.Fatalf("neighbor %s: %d releases, %d logs, error %v", id, releases, logs, err)
				}
			}
		})
	}
}
