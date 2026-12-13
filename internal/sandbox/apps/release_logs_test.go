package apps

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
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
	newest, _ := strconv.ParseInt(later.NextCursor, 10, 64)
	previous, _ := strconv.ParseInt(last.Cursor, 10, 64)
	if newest <= previous || later.Lines[0].Timestamp.Before(last.Timestamp.Add(-time.Microsecond)) {
		t.Fatal("poll did not advance")
	}
	if _, err := s.ReleaseLogs(ctx, "x", "main", deployment.Pending, ""); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("cross-tenant read: %v", err)
	}
	if _, err := s.ReleaseLogs(ctx, "t", "replica", deployment.Pending, ""); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("cross-app read: %v", err)
	}
}
