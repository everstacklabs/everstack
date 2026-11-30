package issues

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
	issuepkg "github.com/everstacklabs/everstack/internal/issues"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	issuespb "github.com/everstacklabs/everstack/pkg/grpc/everstack/issues/v1"
	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

// The label and comment RPCs touch Postgres only, so these run without
// ClickHouse:
//
//	EVS_TEST_POSTGRES_DSN=postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable \
//	  go test -run Postgres ./internal/api/grpc/issues/v1/
func testServer(t *testing.T) *Server {
	t.Helper()
	dsn := os.Getenv("EVS_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set EVS_TEST_POSTGRES_DSN for PostgreSQL integration tests")
	}
	base, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "issues_rpc_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := base.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(dsn)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sqlx.Connect("pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); _, _ = base.Exec(`DROP SCHEMA ` + schema + ` CASCADE`); base.Close() })
	dir := filepath.Join("..", "..", "..", "..", "database", "migrations", "sql", "postgres")
	for _, pattern := range []string{"issue_states_2*", "issue_activity_2*", "issue_activity_actor_display_*", "issue_labels_*", "issue_comments_*"} {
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
	return CreateServer(context.Background(), issuepkg.NewService(nil, db))
}

// sessionCtx is a signed-in console user in a tenant, with a role.
func sessionCtx(tenant, user, role string) context.Context {
	ctx := contextkeys.WithTenantID(context.Background(), tenant)
	ctx = contextkeys.WithUserID(ctx, user)
	if role != "" {
		ctx = contextkeys.WithUserRole(ctx, role)
	}
	return contextkeys.WithTenantAuthenticated(ctx)
}

// apiKeyCtx is a plain API key: a tenant and a key, no user.
func apiKeyCtx(tenant string) context.Context {
	return contextkeys.WithAuthenticatedAPIKeyID(context.Background(), tenant, "hash-"+tenant, "key-"+tenant)
}

func wantCode(t *testing.T, err error, code connect.Code, what string) {
	t.Helper()
	if connect.CodeOf(err) != code {
		t.Fatalf("%s: want %v, got %v", what, code, err)
	}
}

func TestCommentRPCAuth_Postgres(t *testing.T) {
	s := testServer(t)
	member := sessionCtx("tA", "u-member", "member")
	viewer := sessionCtx("tA", "u-viewer", "viewer")
	admin := sessionCtx("tA", "u-admin", "admin")
	otherAdmin := sessionCtx("tB", "u-admin", "owner")
	key := apiKeyCtx("tA")

	// An API key carries no user: every comment write is refused.
	_, err := s.AddIssueComment(key, connect.NewRequest(&issuespb.AddIssueCommentRequest{Fingerprint: "fp", Body: "hi"}))
	wantCode(t, err, connect.CodePermissionDenied, "api key add")
	// No tenant at all.
	_, err = s.AddIssueComment(context.Background(), connect.NewRequest(&issuespb.AddIssueCommentRequest{Fingerprint: "fp", Body: "hi"}))
	wantCode(t, err, connect.CodePermissionDenied, "no tenant")

	add, err := s.AddIssueComment(member, connect.NewRequest(&issuespb.AddIssueCommentRequest{
		Fingerprint: "fp", Body: "first", AuthorDisplay: "member@example.com",
	}))
	if err != nil {
		t.Fatal(err)
	}
	id := add.Msg.GetEntry().GetCommentId()
	if e := add.Msg.GetEntry(); e.GetKind() != issuespb.TimelineKind_TIMELINE_KIND_COMMENT || e.GetActorDisplay() != "You" || !e.GetCanEdit() {
		t.Fatalf("entry %+v", e)
	}
	_, err = s.AddIssueComment(member, connect.NewRequest(&issuespb.AddIssueCommentRequest{Fingerprint: "fp", Body: " "}))
	wantCode(t, err, connect.CodeInvalidArgument, "empty body")

	_, err = s.UpdateIssueComment(key, connect.NewRequest(&issuespb.UpdateIssueCommentRequest{Id: id, Body: "x"}))
	wantCode(t, err, connect.CodePermissionDenied, "api key edit")
	_, err = s.UpdateIssueComment(viewer, connect.NewRequest(&issuespb.UpdateIssueCommentRequest{Id: id, Body: "x"}))
	wantCode(t, err, connect.CodePermissionDenied, "viewer edits another's comment")
	_, err = s.UpdateIssueComment(admin, connect.NewRequest(&issuespb.UpdateIssueCommentRequest{Id: id, Body: "x"}))
	wantCode(t, err, connect.CodePermissionDenied, "admin edits another's comment")
	_, err = s.UpdateIssueComment(member, connect.NewRequest(&issuespb.UpdateIssueCommentRequest{Id: "garbage", Body: "x"}))
	wantCode(t, err, connect.CodeNotFound, "malformed id")
	if r, err := s.UpdateIssueComment(member, connect.NewRequest(&issuespb.UpdateIssueCommentRequest{Id: id, Body: "second"})); err != nil || !r.Msg.GetEntry().GetEdited() {
		t.Fatalf("author edit %v %v", r, err)
	}

	_, err = s.DeleteIssueComment(key, connect.NewRequest(&issuespb.DeleteIssueCommentRequest{Id: id}))
	wantCode(t, err, connect.CodePermissionDenied, "api key delete")
	_, err = s.DeleteIssueComment(viewer, connect.NewRequest(&issuespb.DeleteIssueCommentRequest{Id: id}))
	wantCode(t, err, connect.CodePermissionDenied, "viewer delete")
	// A session claiming admin in another tenant reaches nothing here.
	_, err = s.DeleteIssueComment(otherAdmin, connect.NewRequest(&issuespb.DeleteIssueCommentRequest{Id: id}))
	wantCode(t, err, connect.CodeNotFound, "other tenant's admin")
	// An API key with a role set is still not an admin (no user).
	roleKey := contextkeys.WithUserRole(key, "admin")
	_, err = s.DeleteIssueComment(roleKey, connect.NewRequest(&issuespb.DeleteIssueCommentRequest{Id: id}))
	wantCode(t, err, connect.CodePermissionDenied, "api key with a role")

	del, err := s.DeleteIssueComment(admin, connect.NewRequest(&issuespb.DeleteIssueCommentRequest{Id: id}))
	if err != nil {
		t.Fatal(err)
	}
	if e := del.Msg.GetEntry(); !e.GetDeleted() || e.GetBody() != "" || e.GetEditable() {
		t.Fatalf("deleted entry %+v", e)
	}
}

func TestLabelRPCs_Postgres(t *testing.T) {
	s := testServer(t)
	member := sessionCtx("tA", "u-member", "member")

	r, err := s.AddIssueLabel(member, connect.NewRequest(&issuespb.AddIssueLabelRequest{Fingerprint: "fp", Label: "Checkout", ActorDisplay: "m@example.com"}))
	if err != nil || !r.Msg.GetAdded() || strings.Join(r.Msg.GetLabels(), ",") != "checkout" {
		t.Fatalf("add %v %v", r, err)
	}
	_, err = s.AddIssueLabel(member, connect.NewRequest(&issuespb.AddIssueLabelRequest{Fingerprint: "fp", Label: "no spaces"}))
	wantCode(t, err, connect.CodeInvalidArgument, "invalid label")
	// Labels are triage metadata like status: an API key may set them.
	if _, err := s.AddIssueLabel(apiKeyCtx("tA"), connect.NewRequest(&issuespb.AddIssueLabelRequest{Fingerprint: "fp", Label: "from-ci"})); err != nil {
		t.Fatalf("api key label: %v", err)
	}
	for i := 0; i < 8; i++ {
		if _, err := s.AddIssueLabel(member, connect.NewRequest(&issuespb.AddIssueLabelRequest{Fingerprint: "fp", Label: "l" + string(rune('a'+i))})); err != nil {
			t.Fatal(err)
		}
	}
	_, err = s.AddIssueLabel(member, connect.NewRequest(&issuespb.AddIssueLabelRequest{Fingerprint: "fp", Label: "eleventh"}))
	wantCode(t, err, connect.CodeFailedPrecondition, "label cap")

	// Tenant B sees and removes nothing of A's.
	other := sessionCtx("tB", "u-member", "member")
	rm, err := s.RemoveIssueLabel(other, connect.NewRequest(&issuespb.RemoveIssueLabelRequest{Fingerprint: "fp", Label: "checkout"}))
	if err != nil || rm.Msg.GetRemoved() || len(rm.Msg.GetLabels()) != 0 {
		t.Fatalf("cross-tenant remove %v %v", rm, err)
	}
	ws, err := s.ListIssueLabels(other, connect.NewRequest(&issuespb.ListIssueLabelsRequest{}))
	if err != nil || len(ws.Msg.GetLabels()) != 0 {
		t.Fatalf("B workspace labels %v %v", ws, err)
	}
	ws, err = s.ListIssueLabels(member, connect.NewRequest(&issuespb.ListIssueLabelsRequest{}))
	if err != nil || len(ws.Msg.GetLabels()) != 10 {
		t.Fatalf("A workspace labels %v %v", ws, err)
	}
	_, err = s.ListIssueLabels(context.Background(), connect.NewRequest(&issuespb.ListIssueLabelsRequest{}))
	wantCode(t, err, connect.CodePermissionDenied, "labels without a tenant")
}
