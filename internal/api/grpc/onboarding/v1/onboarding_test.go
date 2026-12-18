package v1

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/api/grpc/server/middleware"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/onboarding"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/onboarding/v1"
	"github.com/jmoiron/sqlx"
)

func TestProgressRPCResolvesTenantAndReturnsMilestones(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	s := CreateServer(context.Background())
	s.SetDB(sqlx.NewDb(raw, "sqlmock"))
	ctx := contextkeys.WithTenantID(context.Background(), "A")
	first := time.Now().UTC()
	mock.ExpectQuery(`WHERE tenant_id = \$1`).WithArgs("A").WillReturnRows(sqlmock.NewRows([]string{"milestone", "first_at", "detail"}).AddRow("agent_connected", first, []byte(`{"client":"Codex","backfilled":true}`)).AddRow("_backfilled", first, []byte(`{"backfilled":true}`)))
	res, err := s.GetOnboardingProgress(ctx, connect.NewRequest(&pb.GetOnboardingProgressRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Msg.Milestones) != 1 {
		t.Fatalf("internal backfill marker must not be returned: %+v", res.Msg.Milestones)
	}
	m := res.Msg.Milestones[0]
	if m.Client != "Codex" || !m.Backfilled || !m.FirstAt.AsTime().Equal(first) {
		t.Fatalf("milestone: %+v", m)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestMarkEventRejectsUnknownAndMissingTenant(t *testing.T) {
	t.Setenv("EVS_ORG_ID", "")
	s := CreateServer(context.Background())
	for _, event := range []string{"", "r1", "dismissed"} {
		_, err := s.MarkOnboardingEvent(contextkeys.WithTenantID(context.Background(), "A"), connect.NewRequest(&pb.MarkOnboardingEventRequest{Event: event}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("event %q: %v", event, err)
		}
	}
	_, err := s.MarkOnboardingEvent(context.Background(), connect.NewRequest(&pb.MarkOnboardingEventRequest{Event: "trace_opened"}))
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("missing tenant: %v", err)
	}
}

func TestEditionMatrixUsesAlertsGate(t *testing.T) {
	for _, tc := range []struct {
		edition string
		want    int
	}{{"ce", 12}, {"ee", 13}, {"dev", 13}} {
		t.Run(tc.edition, func(t *testing.T) {
			raw, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			gate := middleware.NewFeatureGateInterceptor(nil, "alerts", "Alerts", tc.edition)
			store := onboarding.NewStore(sqlx.NewDb(raw, "sqlmock"), func(ctx context.Context) error { return gate.CheckWithPlan(ctx, "GetOnboardingProgress") })
			mock.ExpectQuery(`WHERE tenant_id = \$1`).WithArgs("A").WillReturnRows(sqlmock.NewRows([]string{"milestone", "first_at", "detail"}).AddRow("r1", time.Now(), []byte(`{}`)).AddRow("_backfilled", time.Now(), []byte(`{"backfilled":true}`)))
			progress, err := store.Progress(contextkeys.WithTenantID(context.Background(), "A"), "A")
			if err != nil {
				t.Fatal(err)
			}
			if len(progress.Steps) != tc.want {
				t.Fatalf("steps=%v", progress.Steps)
			}
		})
	}
}

func TestTraceOpenedMarksOnlyT2(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	s := CreateServer(context.Background())
	s.SetDB(sqlx.NewDb(raw, "sqlmock"))
	mock.ExpectExec(`INSERT INTO onboarding_milestones`).WithArgs("A", "t2", []byte(`{}`)).WillReturnResult(sqlmock.NewResult(0, 1))
	_, err = s.MarkOnboardingEvent(contextkeys.WithTenantID(context.Background(), "A"), connect.NewRequest(&pb.MarkOnboardingEventRequest{Event: "trace_opened"}))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		if err := mock.ExpectationsWereMet(); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("trace_opened did not persist t2")
		}
		time.Sleep(time.Millisecond)
	}
}
