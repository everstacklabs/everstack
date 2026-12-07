package onboarding

import (
	"context"
	"errors"
	"regexp"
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
					return progressRows().AddRow(AgentConnected, first, []byte(`{"backfilled":true,"client":"Codex"}`))
				}
				return progressRows()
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
	mock.ExpectQuery(`WHERE tenant_id = \$1`).WithArgs("A").WillReturnRows(progressRows().AddRow(R1, first, []byte(`{}`)))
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
			return errors.New("alerts disabled")
		})
		steps := s.steps(context.Background())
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
