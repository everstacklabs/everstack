package v1

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
	"google.golang.org/protobuf/proto"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	tracespb "github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1"
)

// testDashboardServer runs the custom_dashboards migration in an isolated
// schema and returns a server backed by it.
//
//	EVS_TEST_POSTGRES_DSN=postgres://postgres:pg@127.0.0.1:5432/postgres?sslmode=disable \
//	  go test -run Postgres ./internal/api/grpc/observability/v1/
func testDashboardServer(t *testing.T) *Server {
	t.Helper()
	dsn := os.Getenv("EVS_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set EVS_TEST_POSTGRES_DSN for isolated PostgreSQL integration tests")
	}
	base, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "dashboards_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err = base.Exec(`CREATE SCHEMA ` + schema); err != nil {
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
	t.Cleanup(func() { db.Close(); base.Exec(`DROP SCHEMA ` + schema + ` CASCADE`); base.Close() })

	dir := migrationDir(t, "custom_dashboards_*")
	for _, step := range []string{"up.sql", "down.sql", "up.sql"} {
		data, err := os.ReadFile(filepath.Join(dir, step))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(data)); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
	}
	s := CreateServerWithContext(context.Background())
	s.SetDB(db)
	return s
}

func migrationDir(t *testing.T, pattern string) string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join("../../../../database/migrations/sql/postgres", pattern))
	if err != nil || len(matches) != 1 {
		t.Fatalf("migration %s: %v %v", pattern, matches, err)
	}
	return matches[0]
}

// Callers, built the way the auth middleware builds them.
func consoleUser(tenant, user string) context.Context {
	ctx := contextkeys.WithTenantID(context.Background(), tenant)
	ctx = contextkeys.WithUserID(ctx, user)
	return contextkeys.WithTenantAuthenticated(ctx)
}

func cloudUser(tenant, user string) context.Context {
	ctx := contextkeys.WithTenantID(context.Background(), tenant)
	ctx = contextkeys.WithCloudUserID(ctx, user)
	return contextkeys.WithTenantAuthenticated(ctx)
}

func adminUser(tenant, user string) context.Context {
	return contextkeys.WithUserRole(consoleUser(tenant, user), "admin")
}

// A session that also forwarded an API key: treated as the key, not the person.
func sessionWithKey(tenant, user string) context.Context {
	return contextkeys.WithAPIKeyHash(consoleUser(tenant, user), "key-hash")
}

func apiKeyCaller(tenant string) context.Context {
	return contextkeys.WithAuthenticatedAPIKey(context.Background(), tenant, "key-hash")
}

// A tenant header with no authentication evidence behind it.
func bareTenantHeader(tenant string) context.Context {
	return contextkeys.WithTenantAuthenticated(contextkeys.WithTenantID(context.Background(), tenant))
}

func sampleWidgets() []*tracespb.DashboardWidget {
	return []*tracespb.DashboardWidget{
		{Id: "w1", Title: "Requests", Viz: "kpi", Size: "full", Metrics: []string{"request_count"}, Large: true},
		{Id: "w2", Title: "Cost by model", Viz: "grouped", Size: "half", Metrics: []string{"total_cost"}, GroupBy: "model", Limit: 5},
		{Id: "w3", Title: "Latency", Viz: "stat", Size: "half", Stats: []string{"p95_latency_ms", "requests_per_min"}},
	}
}

func codeOf(err error) connect.Code {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce.Code()
	}
	return connect.CodeUnknown
}

func wantCode(t *testing.T, what string, err error, want connect.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: succeeded, want %s", what, want)
	}
	if got := codeOf(err); got != want {
		t.Fatalf("%s: code %s (%v), want %s", what, got, err, want)
	}
}

func create(t *testing.T, s *Server, ctx context.Context, name string, shared bool) *tracespb.CustomDashboard {
	t.Helper()
	resp, err := s.CreateCustomDashboard(ctx, connect.NewRequest(&tracespb.CreateCustomDashboardRequest{Name: name, Widgets: sampleWidgets(), Shared: shared}))
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	return resp.Msg.GetDashboard()
}

func listNames(t *testing.T, s *Server, ctx context.Context) []string {
	t.Helper()
	resp, err := s.ListCustomDashboards(ctx, connect.NewRequest(&tracespb.ListCustomDashboardsRequest{}))
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var names []string
	for _, d := range resp.Msg.GetDashboards() {
		names = append(names, d.GetName())
	}
	return names
}

func hasName(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

func TestCustomDashboards_Postgres_AccessMatrix(t *testing.T) {
	s := testDashboardServer(t)

	alice := consoleUser("t1", "alice")
	bob := consoleUser("t1", "bob")
	aliceCloud := cloudUser("t1", "alice")
	key := apiKeyCaller("t1")
	mallory := consoleUser("t2", "alice") // same user id, other tenant

	private := create(t, s, alice, "alice private", false)
	shared := create(t, s, alice, "alice shared", true)

	t.Run("round trip keeps widgets and marks the owner", func(t *testing.T) {
		resp, err := s.GetCustomDashboard(alice, connect.NewRequest(&tracespb.GetCustomDashboardRequest{Id: private.GetId()}))
		if err != nil {
			t.Fatal(err)
		}
		d := resp.Msg.GetDashboard()
		if !d.GetCanEdit() || d.GetCreatedBy() != "alice" || d.GetLayoutVersion() != 1 {
			t.Fatalf("dashboard = %+v, want can_edit for its creator, layout 1", d)
		}
		want := sampleWidgets()
		if len(d.GetWidgets()) != len(want) {
			t.Fatalf("widgets = %v", d.GetWidgets())
		}
		for i := range want {
			if !proto.Equal(d.GetWidgets()[i], want[i]) {
				t.Fatalf("widget %d = %v, want %v", i, d.GetWidgets()[i], want[i])
			}
		}
	})

	t.Run("list", func(t *testing.T) {
		if n := listNames(t, s, alice); !hasName(n, "alice private") || !hasName(n, "alice shared") {
			t.Fatalf("owner sees %v", n)
		}
		if n := listNames(t, s, bob); hasName(n, "alice private") || !hasName(n, "alice shared") {
			t.Fatalf("other user sees %v, want only the shared one", n)
		}

		if n := listNames(t, s, mallory); len(n) != 0 {
			t.Fatalf("other tenant sees %v, want nothing", n)
		}
		// The same person signed in through Cloud is the same owner.
		if n := listNames(t, s, aliceCloud); !hasName(n, "alice private") {
			t.Fatalf("cloud session of the owner sees %v", n)
		}
	})

	t.Run("get", func(t *testing.T) {
		get := func(ctx context.Context, id string) error {
			_, err := s.GetCustomDashboard(ctx, connect.NewRequest(&tracespb.GetCustomDashboardRequest{Id: id}))
			return err
		}
		wantCode(t, "other user reads private", get(bob, private.GetId()), connect.CodeNotFound)
		wantCode(t, "api key reads shared", get(key, shared.GetId()), connect.CodePermissionDenied)
		wantCode(t, "session with a forwarded key reads", get(sessionWithKey("t1", "alice"), private.GetId()), connect.CodePermissionDenied)
		wantCode(t, "other tenant reads shared", get(mallory, shared.GetId()), connect.CodeNotFound)
		wantCode(t, "malformed id", get(alice, "1 OR 1=1"), connect.CodeInvalidArgument)
		resp, err := s.GetCustomDashboard(bob, connect.NewRequest(&tracespb.GetCustomDashboardRequest{Id: shared.GetId()}))
		if err != nil {
			t.Fatal(err)
		}
		if d := resp.Msg.GetDashboard(); d.GetCanEdit() || d.GetCanDelete() {
			t.Fatal("a viewer of a shared dashboard must get neither can_edit nor can_delete")
		}
		resp, err = s.GetCustomDashboard(adminUser("t1", "dana"), connect.NewRequest(&tracespb.GetCustomDashboardRequest{Id: shared.GetId()}))
		if err != nil {
			t.Fatal(err)
		}
		if d := resp.Msg.GetDashboard(); d.GetCanEdit() || !d.GetCanDelete() {
			t.Fatal("an admin viewing a shared dashboard gets can_delete but not can_edit")
		}
		wantCode(t, "admin reads another user's private dashboard", get(adminUser("t1", "dana"), private.GetId()), connect.CodeNotFound)
	})

	t.Run("update", func(t *testing.T) {
		rename := func(ctx context.Context, id, name string) error {
			_, err := s.UpdateCustomDashboard(ctx, connect.NewRequest(&tracespb.UpdateCustomDashboardRequest{Id: id, Name: proto.String(name)}))
			return err
		}
		wantCode(t, "other user edits shared", rename(bob, shared.GetId(), "hijacked"), connect.CodePermissionDenied)
		wantCode(t, "other user edits private", rename(bob, private.GetId(), "hijacked"), connect.CodeNotFound)
		wantCode(t, "api key edits shared", rename(key, shared.GetId(), "hijacked"), connect.CodePermissionDenied)
		wantCode(t, "admin edits another user's shared", rename(adminUser("t1", "dana"), shared.GetId(), "hijacked"), connect.CodePermissionDenied)
		wantCode(t, "other tenant edits", rename(mallory, shared.GetId(), "hijacked"), connect.CodeNotFound)
		wantCode(t, "bare tenant header edits", rename(bareTenantHeader("t1"), shared.GetId(), "hijacked"), connect.CodePermissionDenied)
		if n := listNames(t, s, alice); hasName(n, "hijacked") {
			t.Fatalf("a refused update changed a row: %v", n)
		}

		// The owner can rename, replace widgets and unshare; unset fields keep
		// their value.
		resp, err := s.UpdateCustomDashboard(alice, connect.NewRequest(&tracespb.UpdateCustomDashboardRequest{
			Id:      shared.GetId(),
			Name:    proto.String("  renamed  "),
			Widgets: &tracespb.DashboardWidgetList{Widgets: sampleWidgets()[:1]},
			Shared:  proto.Bool(false),
		}))
		if err != nil {
			t.Fatal(err)
		}
		d := resp.Msg.GetDashboard()
		if d.GetName() != "renamed" || len(d.GetWidgets()) != 1 || d.GetShared() {
			t.Fatalf("updated = %+v", d)
		}
		if n := listNames(t, s, bob); hasName(n, "renamed") {
			t.Fatalf("unshared dashboard still visible to another user: %v", n)
		}

		// An empty widget list clears them; an unset one leaves them.
		resp, err = s.UpdateCustomDashboard(alice, connect.NewRequest(&tracespb.UpdateCustomDashboardRequest{Id: shared.GetId(), Description: proto.String("d")}))
		if err != nil || len(resp.Msg.GetDashboard().GetWidgets()) != 1 {
			t.Fatalf("update without widgets changed them: %v %v", err, resp)
		}
		resp, err = s.UpdateCustomDashboard(alice, connect.NewRequest(&tracespb.UpdateCustomDashboardRequest{Id: shared.GetId(), Widgets: &tracespb.DashboardWidgetList{}}))
		if err != nil || len(resp.Msg.GetDashboard().GetWidgets()) != 0 {
			t.Fatalf("empty widget list did not clear: %v %v", err, resp)
		}
	})

	t.Run("admin cleanup of shared dashboards", func(t *testing.T) {
		dana := adminUser("t1", "dana")
		unshare := func(ctx context.Context, id string) error {
			_, err := s.UpdateCustomDashboard(ctx, connect.NewRequest(&tracespb.UpdateCustomDashboardRequest{Id: id, Shared: proto.Bool(false)}))
			return err
		}
		left := create(t, s, bob, "bob shared", true)
		secret := create(t, s, bob, "bob private", false)
		wantCode(t, "non-admin unshares another user's", unshare(alice, left.GetId()), connect.CodePermissionDenied)
		wantCode(t, "admin unshares a private one", unshare(dana, secret.GetId()), connect.CodeNotFound)
		wantCode(t, "admin of another tenant unshares", unshare(adminUser("t2", "dana"), left.GetId()), connect.CodeNotFound)
		if err := unshare(dana, left.GetId()); err != nil {
			t.Fatalf("admin unshare: %v", err)
		}
		if n := listNames(t, s, alice); hasName(n, "bob shared") {
			t.Fatalf("unshared dashboard still listed for others: %v", n)
		}
		// Unshared, it is private again: the admin can no longer see or delete it.
		_, err := s.DeleteCustomDashboard(dana, connect.NewRequest(&tracespb.DeleteCustomDashboardRequest{Id: left.GetId()}))
		wantCode(t, "admin deletes after unsharing", err, connect.CodeNotFound)

		again := create(t, s, bob, "bob shared again", true)
		if _, err := s.DeleteCustomDashboard(dana, connect.NewRequest(&tracespb.DeleteCustomDashboardRequest{Id: again.GetId()})); err != nil {
			t.Fatalf("admin delete of a shared dashboard: %v", err)
		}
	})

	t.Run("can_create follows the feature gate", func(t *testing.T) {
		resp, err := s.ListCustomDashboards(alice, connect.NewRequest(&tracespb.ListCustomDashboardsRequest{}))
		if err != nil || !resp.Msg.GetCanCreate() {
			t.Fatalf("ungated list: can_create=%v err=%v, want true", resp.Msg.GetCanCreate(), err)
		}
		s.SetDashboardGate(func(context.Context, string) error {
			return connect.NewError(connect.CodeFailedPrecondition, errors.New("Custom dashboards requires a higher plan."))
		})
		t.Cleanup(func() { s.SetDashboardGate(nil) })
		resp, err = s.ListCustomDashboards(alice, connect.NewRequest(&tracespb.ListCustomDashboardsRequest{}))
		if err != nil || resp.Msg.GetCanCreate() {
			t.Fatalf("gated list: can_create=%v err=%v, want false and the list still served", resp.Msg.GetCanCreate(), err)
		}
		if len(resp.Msg.GetDashboards()) == 0 {
			t.Fatal("a gated caller must still see its dashboards")
		}
	})

	t.Run("only signed-in people", func(t *testing.T) {
		_, err := s.CreateCustomDashboard(key, connect.NewRequest(&tracespb.CreateCustomDashboardRequest{Name: "by key"}))
		wantCode(t, "api key creates", err, connect.CodePermissionDenied)
		_, err = s.ListCustomDashboards(key, connect.NewRequest(&tracespb.ListCustomDashboardsRequest{}))
		wantCode(t, "api key lists", err, connect.CodePermissionDenied)
		_, err = s.CreateCustomDashboard(bareTenantHeader("t1"), connect.NewRequest(&tracespb.CreateCustomDashboardRequest{Name: "by header"}))
		wantCode(t, "bare tenant header creates", err, connect.CodePermissionDenied)
		_, err = s.ListCustomDashboards(bareTenantHeader("t1"), connect.NewRequest(&tracespb.ListCustomDashboardsRequest{}))
		wantCode(t, "bare tenant header lists", err, connect.CodePermissionDenied)
	})

	t.Run("validation", func(t *testing.T) {
		bad := []*tracespb.CreateCustomDashboardRequest{
			{Name: ""},
			{Name: strings.Repeat("x", 81)},
			{Name: "ok", Description: strings.Repeat("x", 501)},
			{Name: "ok", Widgets: []*tracespb.DashboardWidget{{Id: "a", Title: "t", Viz: "kpi", Metrics: []string{"made_up"}}}},
			{Name: "ok", Widgets: []*tracespb.DashboardWidget{{Id: "a", Title: "t", Viz: "grouped", Metrics: []string{"request_count"}, GroupBy: "error_type"}}},
			{Name: "ok", Widgets: []*tracespb.DashboardWidget{sampleWidgets()[0], sampleWidgets()[0]}},
			{Name: "nul\x00name"},
			{Name: "ok", Widgets: []*tracespb.DashboardWidget{{Id: "a", Title: "t", Viz: "stat", Stats: []string{"request_count"}, Drill: "anything"}}},
		}
		for i, req := range bad {
			_, err := s.CreateCustomDashboard(alice, connect.NewRequest(req))
			wantCode(t, "bad create "+string(rune('a'+i)), err, connect.CodeInvalidArgument)
		}
	})

	t.Run("delete", func(t *testing.T) {
		del := func(ctx context.Context, id string) error {
			_, err := s.DeleteCustomDashboard(ctx, connect.NewRequest(&tracespb.DeleteCustomDashboardRequest{Id: id}))
			return err
		}
		again := create(t, s, alice, "to delete", true)
		wantCode(t, "other user deletes shared", del(bob, again.GetId()), connect.CodePermissionDenied)
		wantCode(t, "api key deletes shared", del(key, again.GetId()), connect.CodePermissionDenied)
		wantCode(t, "other tenant deletes", del(mallory, again.GetId()), connect.CodeNotFound)
		if err := del(alice, again.GetId()); err != nil {
			t.Fatal(err)
		}
		wantCode(t, "delete twice", del(alice, again.GetId()), connect.CodeNotFound)
	})

	t.Run("per-user cap", func(t *testing.T) {
		carol := consoleUser("t1", "carol")
		for i := 0; i < maxDashboardsPerUser; i++ {
			create(t, s, carol, "c", false)
		}
		_, err := s.CreateCustomDashboard(carol, connect.NewRequest(&tracespb.CreateCustomDashboardRequest{Name: "one too many"}))
		wantCode(t, "over the cap", err, connect.CodeResourceExhausted)
		// The cap is per user: alice is unaffected.
		create(t, s, alice, "still fine", false)
	})
}

func TestCustomDashboards_NoDatabase(t *testing.T) {
	s := CreateServerWithContext(context.Background())
	_, err := s.ListCustomDashboards(consoleUser("t1", "alice"), connect.NewRequest(&tracespb.ListCustomDashboardsRequest{}))
	wantCode(t, "list without a database", err, connect.CodeUnavailable)
	_, err = s.CreateCustomDashboard(consoleUser("t1", "alice"), connect.NewRequest(&tracespb.CreateCustomDashboardRequest{Name: "x"}))
	wantCode(t, "create without a database", err, connect.CodeUnavailable)
}
