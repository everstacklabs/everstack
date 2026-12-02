package issues

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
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
//
// testFP is a fingerprint in the form the store produces.
const testFP = "a1b2c3d4e5f60718"

// fixedNames resolves user ids from a map, as the platform resolver would
// for members of the workspace.
type fixedNames map[string]string

func (f fixedNames) Displays(_ context.Context, _ string, ids []string) (map[string]string, error) {
	out := map[string]string{}
	for _, id := range ids {
		if d, ok := f[id]; ok {
			out[id] = d
		}
	}
	return out, nil
}

func testServer(t *testing.T) *Server {
	t.Helper()
	s, _ := testServerDB(t)
	return s
}

func testServerDB(t *testing.T) (*Server, *sqlx.DB) {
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
	for _, pattern := range []string{"issue_states_2*", "issue_activity_2*", "issue_activity_actor_display_*", "issue_labels_*", "issue_comments_*",
		"issue_github_links_*", "github_integrations_*", "github_manifest_apps_*"} {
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
	svc := issuepkg.NewService(nil, db).WithDisplayResolver(fixedNames{
		"u-member": "member@example.com", "u-viewer": "viewer@example.com", "u-admin": "admin@example.com",
	})
	return CreateServer(context.Background(), svc), db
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
	_, err := s.AddIssueComment(key, connect.NewRequest(&issuespb.AddIssueCommentRequest{Fingerprint: testFP, Body: "hi"}))
	wantCode(t, err, connect.CodePermissionDenied, "api key add")
	// No tenant at all.
	_, err = s.AddIssueComment(context.Background(), connect.NewRequest(&issuespb.AddIssueCommentRequest{Fingerprint: testFP, Body: "hi"}))
	wantCode(t, err, connect.CodePermissionDenied, "no tenant")

	add, err := s.AddIssueComment(member, connect.NewRequest(&issuespb.AddIssueCommentRequest{
		Fingerprint: testFP, Body: "first",
	}))
	if err != nil {
		t.Fatal(err)
	}
	id := add.Msg.GetEntry().GetCommentId()
	if e := add.Msg.GetEntry(); e.GetKind() != issuespb.TimelineKind_TIMELINE_KIND_COMMENT || e.GetActorDisplay() != "You" || !e.GetCanEdit() {
		t.Fatalf("entry %+v", e)
	}
	_, err = s.AddIssueComment(member, connect.NewRequest(&issuespb.AddIssueCommentRequest{Fingerprint: testFP, Body: " "}))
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

	r, err := s.AddIssueLabel(member, connect.NewRequest(&issuespb.AddIssueLabelRequest{Fingerprint: testFP, Label: "Checkout"}))
	if err != nil || !r.Msg.GetAdded() || strings.Join(r.Msg.GetLabels(), ",") != "checkout" {
		t.Fatalf("add %v %v", r, err)
	}
	_, err = s.AddIssueLabel(member, connect.NewRequest(&issuespb.AddIssueLabelRequest{Fingerprint: testFP, Label: "no spaces"}))
	wantCode(t, err, connect.CodeInvalidArgument, "invalid label")
	// Labels are triage metadata like status: an API key may set them.
	if _, err := s.AddIssueLabel(apiKeyCtx("tA"), connect.NewRequest(&issuespb.AddIssueLabelRequest{Fingerprint: testFP, Label: "from-ci"})); err != nil {
		t.Fatalf("api key label: %v", err)
	}
	for i := 0; i < 8; i++ {
		if _, err := s.AddIssueLabel(member, connect.NewRequest(&issuespb.AddIssueLabelRequest{Fingerprint: testFP, Label: "l" + string(rune('a'+i))})); err != nil {
			t.Fatal(err)
		}
	}
	_, err = s.AddIssueLabel(member, connect.NewRequest(&issuespb.AddIssueLabelRequest{Fingerprint: testFP, Label: "eleventh"}))
	wantCode(t, err, connect.CodeFailedPrecondition, "label cap")

	// Tenant B sees and removes nothing of A's.
	other := sessionCtx("tB", "u-member", "member")
	rm, err := s.RemoveIssueLabel(other, connect.NewRequest(&issuespb.RemoveIssueLabelRequest{Fingerprint: testFP, Label: "checkout"}))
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

// A client cannot choose how it is named: the old display fields are gone
// from the contract, and JSON that still carries them changes nothing. What
// is stored with the write is the server's resolution of the session user.
func TestDisplayCannotBeForged_Postgres(t *testing.T) {
	s, db := testServerDB(t)
	path, h := s.RegisterConnectServer()
	// Stand in for the auth middleware: every request is the member's session.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(sessionCtx("tA", "u-member", "member")))
	}))
	defer srv.Close()
	post := func(method, body string) (int, map[string]any) {
		t.Helper()
		resp, err := http.Post(srv.URL+path+method, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out
	}
	code, out := post("AddIssueComment", `{"fingerprint":"`+testFP+`","body":"hi","authorDisplay":"ceo@example.com"}`)
	if code != http.StatusOK {
		t.Fatalf("comment with an unknown field: %d %v", code, out)
	}
	if entry, _ := out["entry"].(map[string]any); entry["actorDisplay"] != "You" {
		t.Fatalf("entry %v", entry)
	}
	code, out = post("AddIssueLabel", `{"fingerprint":"`+testFP+`","label":"p1","actorDisplay":"ceo@example.com"}`)
	if code != http.StatusOK {
		t.Fatalf("label with an unknown field: %d %v", code, out)
	}
	var comment, activity string
	if err := db.Get(&comment, `SELECT author_display FROM issue_comments WHERE tenant_id = 'tA'`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&activity, `SELECT actor_display FROM issue_activity WHERE tenant_id = 'tA' AND action = 'labeled'`); err != nil {
		t.Fatal(err)
	}
	if comment != "member@example.com" || activity != "member@example.com" {
		t.Fatalf("stored displays %q %q", comment, activity)
	}
}
