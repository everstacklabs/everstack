package onboarding

import (
	"bytes"
	"connectrpc.com/connect"
	"context"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func mockStore(t *testing.T) (*Store, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return NewStore(sqlx.NewDb(db, "sqlmock"), nil), mock
}

func waitWrites(t *testing.T, s *Store) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		pending := false
		s.pending.Range(func(_, _ any) bool { pending = true; return false })
		if !pending {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("milestone write did not finish")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestMarkIdempotentAndDetached(t *testing.T) {
	s, mock := mockStore(t)
	mock.ExpectExec(`INSERT INTO onboarding_milestones .*`).WithArgs("A", R1, []byte(`{}`)).WillReturnResult(sqlmock.NewResult(0, 1))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() { defer wg.Done(); s.Mark(ctx, "A", R1, nil) }()
	}
	wg.Wait()
	waitWrites(t, s)
	s.Mark(ctx, "A", R1, nil)
	waitWrites(t, s)
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.marked.Load("A|r1"); !ok {
		t.Fatal("successful mark not deduplicated")
	}
}

func TestMarkConflictAndRetry(t *testing.T) {
	s, mock := mockStore(t)
	mock.ExpectExec(`ON CONFLICT \(tenant_id, milestone\) DO NOTHING`).WillReturnError(errors.New("offline"))
	s.Mark(context.Background(), "A", R1, nil)
	waitWrites(t, s)
	if _, ok := s.marked.Load("A|r1"); ok {
		t.Fatal("failed write cached")
	}
	// Repeated hooked requests are suppressed for a minute after failure.
	s.Mark(context.Background(), "A", R1, nil)
	waitWrites(t, s)
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	s.failed.Store("A|r1", time.Now().Add(-time.Second))
	mock.ExpectExec(`ON CONFLICT \(tenant_id, milestone\) DO NOTHING`).WillReturnResult(sqlmock.NewResult(0, 0))
	s.Mark(context.Background(), "A", R1, nil)
	waitWrites(t, s)
	if _, ok := s.marked.Load("A|r1"); !ok {
		t.Fatal("conflict not cached")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidMarkIsNoop(t *testing.T) {
	s, mock := mockStore(t)
	s.Mark(context.Background(), "", R1, nil)
	s.Mark(context.Background(), "A", "bogus", nil)
	s.Mark(context.Background(), "A", backfilled, nil)
	waitWrites(t, s)
	SetDefault(nil)
	Mark(context.Background(), "A", R1, nil)
	if _, ok := s.pending.Load("A|bogus"); ok {
		t.Fatal("unknown milestone scheduled")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func progressRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"milestone", "first_at", "detail"})
}

func TestProgressBackfillsOnceIncludingEmptyTenant(t *testing.T) {
	for _, populated := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty", true: "derivable"}[populated], func(t *testing.T) {
			s, mock := mockStore(t)
			first := time.Now().UTC()
			mock.ExpectQuery(`SELECT milestone, first_at, detail`).WithArgs("A").WillReturnRows(progressRows())
			mock.ExpectExec(regexp.QuoteMeta(backfillSQL)).WithArgs("A").WillReturnResult(sqlmock.NewResult(0, 1))
			rows := func() *sqlmock.Rows {
				if populated {
					return progressRows().AddRow(backfilled, first, []byte(`{}`)).AddRow(AgentConnected, first, []byte(`{"backfilled":true,"client":"Codex"}`))
				}
				return progressRows().AddRow(backfilled, first, []byte(`{}`))
			}
			mock.ExpectQuery(`WHERE tenant_id = \$1`).WithArgs("A").WillReturnRows(rows())
			a, err := s.Progress(context.Background(), "A")
			if err != nil {
				t.Fatal(err)
			}
			mock.ExpectQuery(`WHERE tenant_id = \$1`).WithArgs("A").WillReturnRows(rows())
			b, err := s.Progress(context.Background(), "A")
			if err != nil {
				t.Fatal(err)
			}
			if len(a.Milestones) != len(b.Milestones) {
				t.Fatal("progress regressed")
			}
			if populated && (!b.Milestones[0].FirstAt.Equal(first) || !b.Milestones[0].Backfilled || b.Milestones[0].Client != "Codex") {
				t.Fatalf("milestone = %+v", b.Milestones[0])
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestProgressTenantIsolation(t *testing.T) {
	s, mock := mockStore(t)
	first := time.Now().UTC()
	mock.ExpectExec(`INSERT INTO onboarding_milestones`).WithArgs("B", R2, []byte(`{}`)).WillReturnResult(sqlmock.NewResult(0, 1))
	s.Mark(context.Background(), "B", R2, nil)
	waitWrites(t, s)
	mock.ExpectQuery(`WHERE tenant_id = \$1`).WithArgs("A").WillReturnRows(progressRows().AddRow(backfilled, first, []byte(`{}`)).AddRow(R1, first, []byte(`{}`)))
	p, err := s.Progress(context.Background(), "A")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Milestones) != 1 || p.Milestones[0].ID != R1 {
		t.Fatalf("foreign marks: %+v", p)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestEditionSteps(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		s := NewStore(nil, func(context.Context) error {
			if enabled {
				return nil
			}
			return connect.NewError(connect.CodeFailedPrecondition, errors.New("alerts disabled"))
		})
		steps := s.steps(context.Background(), "A")
		want := 12
		if enabled {
			want = 13
		}
		if len(steps) != want {
			t.Fatalf("enabled=%v steps=%v", enabled, steps)
		}
		for _, id := range steps {
			if id == T3 && !enabled {
				t.Fatal("disabled alerts step exposed")
			}
		}
	}
}

func TestModelMilestone(t *testing.T) {
	for _, tc := range []struct {
		name, route, client, key string
		session                  bool
		want                     string
	}{
		{"console key", "/v1/chat/completions", "console", "key", false, R1},
		{"console session", "/everstack.gateway.v1.GatewayService/ChatCompletion", "", "", true, R1},
		{"user code", "/v1/embeddings", "", "key", false, R2},
		{"response console", "/v1/responses", "console", "key", false, R1},
		{"response user", "/everstack.gateway.v1.GatewayService/CreateResponse", "", "key", false, R2},
		{"models", "/v1/models", "", "key", false, ""},
		{"console models", "/v1/models", "console", "key", true, ""},
		{"sandbox", "/api/v1/sandboxes", "console", "key", true, ""},
		{"anonymous", "/v1/chat/completions", "", "", false, ""},
		{"session with key", "/v1/chat/completions", "", "key", true, R2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ModelMilestone(tc.route, tc.client, tc.key, tc.session); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestBackfillWithLiveMilestone(t *testing.T) {
	s, mock := mockStore(t)
	first := time.Now().UTC()
	mock.ExpectQuery(`WHERE tenant_id = \$1`).WithArgs("A").WillReturnRows(progressRows().AddRow(R2, first, []byte(`{}`)))
	mock.ExpectExec(regexp.QuoteMeta(backfillSQL)).WithArgs("A").WillReturnResult(sqlmock.NewResult(0, 4))
	rows := progressRows().AddRow(backfilled, first, []byte(`{}`)).AddRow(R2, first, []byte(`{}`))
	for _, id := range []string{A1, R3, S1} {
		rows.AddRow(id, first, []byte(`{"backfilled":true}`))
	}
	mock.ExpectQuery(`WHERE tenant_id = \$1`).WithArgs("A").WillReturnRows(rows)
	p, err := s.Progress(context.Background(), "A")
	if err != nil || len(p.Milestones) != 4 {
		t.Fatalf("progress=%+v err=%v", p, err)
	}
	if !valid(backfilled, true) || valid(backfilled) {
		t.Fatal("internal marker validation")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestProgressWaiterCanCancel(t *testing.T) {
	s, mock := mockStore(t)
	mock.ExpectQuery(`WHERE tenant_id = \$1`).WithArgs("A").WillDelayFor(200 * time.Millisecond).
		WillReturnRows(progressRows().AddRow(backfilled, time.Now(), []byte(`{}`)))
	done := make(chan error, 1)
	go func() { _, err := s.Progress(context.Background(), "A"); done <- err }()
	// Wait until the shared lookup is running before joining it.
	deadline := time.Now().Add(time.Second)
	for s.db.Stats().InUse == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := s.Progress(ctx, "A"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancel: %v", err)
	}
	select {
	case err := <-done:
		t.Fatalf("shared lookup completed before cancellation: %v", err)
	default:
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestMarkWarningsLimitedAcrossKeysAndStores(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	lastMarkWarning.Store(0)
	t.Cleanup(func() { slog.SetDefault(previous); lastMarkWarning.Store(0) })
	for _, tenant := range []string{"A", "B", "C"} {
		s, mock := mockStore(t)
		mock.ExpectExec(`INSERT INTO onboarding_milestones`).WillReturnError(errors.New("offline"))
		s.Mark(context.Background(), tenant, R1, nil)
		waitWrites(t, s)
		s.Mark(context.Background(), tenant, R1, nil)
		waitWrites(t, s)
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Count(logs.String(), "level=WARN"); got != 1 {
		t.Fatalf("warnings=%d: %s", got, logs.String())
	}
}

func TestAlertsStepCacheAndTransientFallback(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		t.Run(map[bool]string{false: "ce", true: "alerts edition"}[fallback], func(t *testing.T) {
			calls := 0
			s := NewStore(nil, func(context.Context) error { calls++; return errors.New("lookup offline") }, WithAlertsFallback(fallback))
			if got := slices.Contains(s.steps(context.Background(), "new"), T3); got != fallback {
				t.Fatalf("fallback=%v", got)
			}
			s.alertsCache.Store("enabled", alertsAnswer{true, time.Now().Add(5 * time.Minute)})
			s.alertsCache.Store("disabled", alertsAnswer{false, time.Now().Add(5 * time.Minute)})
			if !slices.Contains(s.steps(context.Background(), "enabled"), T3) {
				t.Fatal("lost enabled step")
			}
			if slices.Contains(s.steps(context.Background(), "disabled"), T3) {
				t.Fatal("lost negative answer")
			}
			if calls != 1 {
				t.Fatalf("cached lookups called gate: %d", calls)
			}
			s.alertsCache.Store("enabled", alertsAnswer{true, time.Now().Add(-time.Second)})
			if got := slices.Contains(s.steps(context.Background(), "enabled"), T3); got != fallback {
				t.Fatal("expired cache used")
			}
		})
	}
}

func TestAlertsSuccessfulAnswersCachedPerTenant(t *testing.T) {
	calls := 0
	s := NewStore(nil, func(context.Context) error { calls++; return nil })
	for range 2 {
		if !slices.Contains(s.steps(context.Background(), "A"), T3) {
			t.Fatal("missing t3")
		}
	}
	if calls != 1 {
		t.Fatalf("gate calls=%d", calls)
	}
	if !slices.Contains(s.steps(context.Background(), "B"), T3) || calls != 2 {
		t.Fatal("cache crossed tenants")
	}
}
