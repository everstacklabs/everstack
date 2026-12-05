package issues

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

// testPGDB opens an isolated schema with the issues migrations applied:
//
//	EVS_TEST_POSTGRES_DSN=postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable \
//	  go test -run Postgres ./internal/issues/
func testPGDB(t *testing.T) *sqlx.DB {
	t.Helper()
	dsn := os.Getenv("EVS_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set EVS_TEST_POSTGRES_DSN for PostgreSQL integration tests")
	}
	return openTestSchema(t, dsn, migrationsDir(t))
}

func migrationsDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller")
	}
	return filepath.Join(filepath.Dir(file), "..", "database", "migrations", "sql", "postgres")
}

// issueMigrations are the gateway migrations the issues tables need, in
// order.
var issueMigrations = []string{
	"issue_states_2*",
	"issue_activity_2*",
	"issue_activity_actor_display_*",
	"issue_labels_*",
	"issue_comments_*",
	"issue_github_links_*",
}

// openTestSchema creates a throwaway schema on dsn, applies the issues
// migrations from dir and drops the schema when the test ends.
func openTestSchema(t *testing.T, dsn, dir string) *sqlx.DB {
	t.Helper()
	base, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "issues_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := base.Exec(`CREATE SCHEMA ` + schema); err != nil {
		base.Close()
		t.Fatal(err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sqlx.Connect("pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		_, _ = base.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
		base.Close()
	})
	for _, pattern := range issueMigrations {
		matches, err := filepath.Glob(filepath.Join(dir, pattern, "up.sql"))
		if err != nil || len(matches) != 1 {
			t.Fatalf("migration %s: %v %v", pattern, matches, err)
		}
		data, err := os.ReadFile(matches[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(data)); err != nil {
			t.Fatalf("migration %s: %v", pattern, err)
		}
	}
	return db
}

func TestLabels_Postgres(t *testing.T) {
	db := testPGDB(t)
	ctx := context.Background()
	svc := &Service{pg: NewPGStore(db), names: fakeNames{"u-alice": "alice@example.com"}}
	pg := svc.pg
	alice := Caller{UserID: "u-alice"}

	added, labels, err := svc.AddLabel(ctx, "tA", alice, "f1f1f1f1f1f1f1f1", "  Checkout ")
	if err != nil || !added || fmt.Sprint(labels) != "[checkout]" {
		t.Fatalf("add: %v %v %v", added, labels, err)
	}
	// The same label again changes nothing and logs nothing.
	added, labels, err = svc.AddLabel(ctx, "tA", alice, "f1f1f1f1f1f1f1f1", "checkout")
	if err != nil || added || fmt.Sprint(labels) != "[checkout]" {
		t.Fatalf("re-add: %v %v %v", added, labels, err)
	}
	if _, _, err := svc.AddLabel(ctx, "tA", alice, "f1f1f1f1f1f1f1f1", "p1"); err != nil {
		t.Fatal(err)
	}

	// Validation.
	for _, bad := range []string{"", " ", "-lead", ".lead", "has space", "emoji✨", strings.Repeat("a", 41), "semi;colon", "a/b"} {
		if _, _, err := svc.AddLabel(ctx, "tA", alice, "f1f1f1f1f1f1f1f1", bad); !IsClientError(err) {
			t.Fatalf("label %q: want a validation error, got %v", bad, err)
		}
	}
	for _, good := range []string{"a", strings.Repeat("b", 40), "team:payments", "v1.2_rc-3"} {
		if _, err := NormalizeLabel(good); err != nil {
			t.Fatalf("label %q: %v", good, err)
		}
	}
	// Fingerprints have the form lower(hex(cityHash64)): 1 to 8 bytes of
	// lowercase hex.
	for _, bad := range []string{"", "fp1", "F1F1F1F1", "abc", "a1b2c3d4e5f60718a9", "zz", "f1f1 f1f1", "f1f1\nf1"} {
		if _, _, err := svc.AddLabel(ctx, "tA", alice, bad, "x"); !IsClientError(err) {
			t.Fatalf("fingerprint %q: %v", bad, err)
		}
		if _, err := svc.AddComment(ctx, "tA", alice, bad, "x"); !IsClientError(err) {
			t.Fatalf("comment on fingerprint %q: %v", bad, err)
		}
		if _, _, err := svc.RemoveLabel(ctx, "tA", alice, bad, "x"); !IsClientError(err) {
			t.Fatalf("unlabel fingerprint %q: %v", bad, err)
		}
	}
	for _, good := range []string{"ff", "0a1b", "a1b2c3d4e5f60718"} {
		if !ValidFingerprint(good) {
			t.Fatalf("fingerprint %q rejected", good)
		}
	}

	// Activity records each real change with the actor and display.
	acts, err := pg.ListActivity(ctx, "tA", "f1f1f1f1f1f1f1f1", 50)
	if err != nil || len(acts) != 2 {
		t.Fatalf("activity %+v err %v", acts, err)
	}
	if acts[0].Action != ActionLabeled || acts[0].Note != "p1" || acts[0].Actor != "u-alice" || acts[0].ActorDisplay != "alice@example.com" {
		t.Fatalf("label activity %+v", acts[0])
	}

	// An API key (no user) may label; the actor is "system".
	if _, _, err := svc.AddLabel(ctx, "tA", Caller{}, "f1f1f1f1f1f1f1f1", "from-ci"); err != nil {
		t.Fatal(err)
	}
	if acts, _ := pg.ListActivity(ctx, "tA", "f1f1f1f1f1f1f1f1", 1); acts[0].Actor != "system" {
		t.Fatalf("api key actor %+v", acts[0])
	}

	// Remove.
	removed, labels, err := svc.RemoveLabel(ctx, "tA", alice, "f1f1f1f1f1f1f1f1", "P1")
	if err != nil || !removed || fmt.Sprint(labels) != "[checkout from-ci]" {
		t.Fatalf("remove: %v %v %v", removed, labels, err)
	}
	removed, _, err = svc.RemoveLabel(ctx, "tA", alice, "f1f1f1f1f1f1f1f1", "p1")
	if err != nil || removed {
		t.Fatalf("remove missing: %v %v", removed, err)
	}
	if acts, _ := pg.ListActivity(ctx, "tA", "f1f1f1f1f1f1f1f1", 50); len(acts) != 4 || acts[0].Action != ActionUnlabeled || acts[0].Note != "p1" {
		t.Fatalf("unlabel activity %+v", acts)
	}

	// Tenant isolation: B labels and unlabels the same fingerprint in its
	// own workspace only, and never sees A's labels.
	if _, _, err := svc.AddLabel(ctx, "tB", alice, "f1f1f1f1f1f1f1f1", "b-only"); err != nil {
		t.Fatal(err)
	}
	if removed, _, err := svc.RemoveLabel(ctx, "tB", alice, "f1f1f1f1f1f1f1f1", "checkout"); err != nil || removed {
		t.Fatalf("B removed A's label: %v %v", removed, err)
	}
	a, _ := pg.GetLabels(ctx, "tA", []string{"f1f1f1f1f1f1f1f1"})
	b, _ := pg.GetLabels(ctx, "tB", []string{"f1f1f1f1f1f1f1f1"})
	if fmt.Sprint(a["f1f1f1f1f1f1f1f1"]) != "[checkout from-ci]" || fmt.Sprint(b["f1f1f1f1f1f1f1f1"]) != "[b-only]" {
		t.Fatalf("isolation: A %v B %v", a, b)
	}
	if acts, _ := pg.ListActivity(ctx, "tB", "f1f1f1f1f1f1f1f1", 50); len(acts) != 1 {
		t.Fatalf("B activity %+v", acts)
	}
	wb, _ := svc.WorkspaceLabels(ctx, "tB")
	if len(wb) != 1 || wb[0].Label != "b-only" {
		t.Fatalf("B workspace labels %+v", wb)
	}

	// The per-issue cap holds, also under concurrent adds.
	for i := 0; i < MaxLabelsPerIssue; i++ {
		if _, _, err := svc.AddLabel(ctx, "tA", alice, "f2f2f2f2f2f2f2f2", fmt.Sprintf("l%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := svc.AddLabel(ctx, "tA", alice, "f2f2f2f2f2f2f2f2", "one-more"); !errors.Is(err, ErrLabelLimit) {
		t.Fatalf("11th label: %v", err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _, _ = svc.AddLabel(ctx, "tA", alice, "f3f3f3f3f3f3f3f3", fmt.Sprintf("c%d", i))
		}(i)
	}
	wg.Wait()
	if got, _ := pg.GetLabels(ctx, "tA", []string{"f3f3f3f3f3f3f3f3"}); len(got["f3f3f3f3f3f3f3f3"]) != MaxLabelsPerIssue {
		t.Fatalf("concurrent adds kept %d labels", len(got["f3f3f3f3f3f3f3f3"]))
	}

	// Workspace labels: by use, then name.
	if _, _, err := svc.AddLabel(ctx, "tA", alice, "f2f2f2f2f2f2f2f2", "x"); !errors.Is(err, ErrLabelLimit) {
		t.Fatal("cap")
	}
	if _, _, err := svc.AddLabel(ctx, "tA", alice, "f4f4f4f4f4f4f4f4", "l3"); err != nil {
		t.Fatal(err)
	}
	wa, err := svc.WorkspaceLabels(ctx, "tA")
	if err != nil || len(wa) == 0 || wa[0].Label != "l3" || wa[0].Count != 2 {
		t.Fatalf("A workspace labels %+v err %v", wa, err)
	}
	for _, l := range wa {
		if l.Label == "b-only" {
			t.Fatal("A sees B's label")
		}
	}
	// At most 50.
	for i := 0; i < 60; i++ {
		if _, _, err := svc.AddLabel(ctx, "tC", alice, fmt.Sprintf("%016x", i+1), fmt.Sprintf("w%02d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if wc, _ := svc.WorkspaceLabels(ctx, "tC"); len(wc) != MaxWorkspaceLabels {
		t.Fatalf("workspace labels cap: %d", len(wc))
	}
}

func TestComments_Postgres(t *testing.T) {
	db := testPGDB(t)
	ctx := context.Background()
	names := fakeNames{"u-alice": "alice@example.com", "u-bob": "bob@example.com", "u-admin": "admin@example.com"}
	svc := &Service{pg: NewPGStore(db), names: names}
	pg := svc.pg
	alice := Caller{UserID: "u-alice"}
	bob := Caller{UserID: "u-bob"}
	admin := Caller{UserID: "u-admin", Admin: true}
	apiKey := Caller{}

	// A plain API key (no user) cannot write, at the service or the store.
	if _, err := svc.AddComment(ctx, "tA", apiKey, "f1f1f1f1f1f1f1f1", "hi"); !errors.Is(err, ErrNoUser) {
		t.Fatalf("api key add: %v", err)
	}
	if _, err := pg.AddComment(ctx, "tA", "f1f1f1f1f1f1f1f1", "", "", "hi"); !errors.Is(err, ErrNoUser) {
		t.Fatalf("store add without author: %v", err)
	}

	// Body rules.
	for _, bad := range []string{"", "  \n\t ", "nul\x00here", "bell\x07", strings.Repeat("x", MaxCommentLength+1)} {
		if _, err := svc.AddComment(ctx, "tA", alice, "f1f1f1f1f1f1f1f1", bad); !IsClientError(err) {
			t.Fatalf("body %q: %v", bad[:min(len(bad), 12)], err)
		}
	}
	if _, err := svc.AddComment(ctx, "tA", alice, "f1f1f1f1f1f1f1f1", strings.Repeat("é", MaxCommentLength)); err != nil {
		t.Fatalf("10,000 characters (multi-byte) must fit: %v", err)
	}
	e, err := svc.AddComment(ctx, "tA", alice, "f1f1f1f1f1f1f1f1", "  line one\r\n<b>two</b>\n\n\tthree  ")
	if err != nil {
		t.Fatal(err)
	}
	if e.Body != "line one\n<b>two</b>\n\n\tthree" || e.ActorDisplay != "You" || !e.CanEdit || !e.Editable || e.Edited || e.CommentID == "" {
		t.Fatalf("added entry %+v", e)
	}
	id := e.CommentID

	// Edit: author only.
	if _, err := svc.UpdateComment(ctx, "tA", bob, id, "hijack"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-author edit: %v", err)
	}
	if _, err := svc.UpdateComment(ctx, "tA", admin, id, "admin rewrite"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("admin edit: %v", err)
	}
	if _, err := svc.UpdateComment(ctx, "tA", apiKey, id, "x"); !errors.Is(err, ErrNoUser) {
		t.Fatalf("api key edit: %v", err)
	}
	if _, err := pg.UpdateComment(ctx, "tA", id, "", "x"); !errors.Is(err, ErrNoUser) {
		t.Fatalf("store edit with empty author: %v", err)
	}
	if _, err := svc.UpdateComment(ctx, "tA", alice, "not-a-uuid", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("malformed id: %v", err)
	}
	if _, err := svc.UpdateComment(ctx, "tA", alice, uuid.NewString(), "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown id: %v", err)
	}
	e, err = svc.UpdateComment(ctx, "tA", alice, id, "edited body")
	if err != nil || e.Body != "edited body" || !e.Edited {
		t.Fatalf("author edit %+v err %v", e, err)
	}

	// Tenant isolation: B, even as the same user id or an admin, cannot
	// read, edit or delete A's comment, and B's comment on the same
	// fingerprint stays in B.
	if _, err := svc.UpdateComment(ctx, "tB", alice, id, "cross"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-tenant edit: %v", err)
	}
	if _, err := svc.DeleteComment(ctx, "tB", admin, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-tenant delete: %v", err)
	}
	if c, err := pg.GetComment(ctx, "tB", id); err != nil || c != nil {
		t.Fatalf("cross-tenant read: %+v %v", c, err)
	}
	if _, err := svc.AddComment(ctx, "tB", bob, "f1f1f1f1f1f1f1f1", "b's own"); err != nil {
		t.Fatal(err)
	}
	ca, _ := pg.ListComments(ctx, "tA", "f1f1f1f1f1f1f1f1", 50)
	cb, _ := pg.ListComments(ctx, "tB", "f1f1f1f1f1f1f1f1", 50)
	if len(ca) != 2 || len(cb) != 1 || cb[0].Body != "b's own" {
		t.Fatalf("lists A %d B %d", len(ca), len(cb))
	}
	if c, _ := pg.GetComment(ctx, "tA", id); c == nil || c.Body != "edited body" {
		t.Fatalf("A's comment changed: %+v", c)
	}

	// Delete: a non-author non-admin cannot; an admin can; the body is gone
	// for good and the marker stays.
	if _, err := svc.DeleteComment(ctx, "tA", bob, id); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer delete: %v", err)
	}
	if _, err := svc.DeleteComment(ctx, "tA", apiKey, id); !errors.Is(err, ErrNoUser) {
		t.Fatalf("api key delete: %v", err)
	}
	// Admin without a user id is no admin.
	if _, err := pg.DeleteComment(ctx, "tA", id, "", true); !errors.Is(err, ErrNoUser) {
		t.Fatalf("store delete with empty caller: %v", err)
	}
	e, err = svc.DeleteComment(ctx, "tA", admin, id)
	if err != nil || !e.Deleted || e.Body != "" || e.Editable || e.CanEdit || e.Edited {
		t.Fatalf("admin delete %+v err %v", e, err)
	}
	var raw struct {
		Body    string `db:"body"`
		Deleted bool   `db:"deleted"`
	}
	if err := db.Get(&raw, `SELECT body, deleted_at IS NOT NULL AS deleted FROM issue_comments WHERE id = $1`, id); err != nil || raw.Body != "" || !raw.Deleted {
		t.Fatalf("stored after delete %+v err %v", raw, err)
	}
	// Deleting again returns the marker; editing a deleted comment fails.
	if e, err := svc.DeleteComment(ctx, "tA", alice, id); err != nil || !e.Deleted {
		t.Fatalf("re-delete %+v err %v", e, err)
	}
	if _, err := svc.UpdateComment(ctx, "tA", alice, id, "revive"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("edit deleted: %v", err)
	}

	// The author may delete their own.
	own, err := svc.AddComment(ctx, "tA", bob, "f1f1f1f1f1f1f1f1", "mine")
	if err != nil {
		t.Fatal(err)
	}
	if e, err := svc.DeleteComment(ctx, "tA", bob, own.CommentID); err != nil || !e.Deleted {
		t.Fatalf("author delete %+v err %v", e, err)
	}

	// The snapshot stored with a comment is the server's resolution of the
	// author, never anything the caller said: bob's comment stores bob's
	// email, and reads as bob to alice.
	e, err = svc.AddComment(ctx, "tA", bob, "f9f9f9f9f9f9f9f9", "hello")
	if err != nil {
		t.Fatal(err)
	}
	c, _ := pg.GetComment(ctx, "tA", e.CommentID)
	if c == nil || c.AuthorDisplay != "bob@example.com" {
		t.Fatalf("snapshot %+v", c)
	}
	tl, _ := buildTimeline(nil, []Comment{*c}, time.Time{}, nil, alice, svc.displays(ctx, "tA", []string{c.AuthorID}))
	if tl[0].ActorDisplay != "bob@example.com" {
		t.Fatalf("read as %q", tl[0].ActorDisplay)
	}
	// Someone the resolver does not know (another organization's user)
	// gets no snapshot and reads as a teammate.
	e, err = svc.AddComment(ctx, "tA", Caller{UserID: "u-stranger"}, "f9f9f9f9f9f9f9f9", "hi")
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := pg.GetComment(ctx, "tA", e.CommentID); c == nil || c.AuthorDisplay != "" {
		t.Fatalf("stranger snapshot %+v", c)
	}
}
