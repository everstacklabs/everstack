package projects

import (
	"context"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestHostingOverviewIssues(t *testing.T) {
	s, ids, now := overviewFixture(t)
	spans := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	t.Cleanup(func() { require.NoError(t, provider.Shutdown(context.Background())) })
	s.IssueTracer = provider.Tracer("test")
	viewer := overviewReader(t.Context(), "sandboxes.read")
	reader := overviewReader(t.Context(), "sandboxes.read", "issues.read")
	load := func(ctx context.Context) *Issues {
		t.Helper()
		env, err := s.Environment(ctx, "one", "shop", "production")
		require.NoError(t, err)
		return env.Issues
	}
	count := func(n int) {
		t.Helper()
		v := load(reader)
		require.NotNil(t, v)
		require.WithinDuration(t, time.Now(), v.AsOf, 5*time.Second)
		require.Equal(t, n, v.OpenCount)
	}
	require.Nil(t, load(reader))
	pgscratch.MustExec(t, s.DB, `INSERT INTO sandbox_app_releases(id,app_label,spec,state,detail)
 SELECT 'release-'||sandbox_id,label,'{}','failed','DO_NOT_RETURN' FROM sandbox_apps;
 INSERT INTO issue_states(tenant_id,fingerprint,status)
 VALUES('two','582d689a7795f03d','ignored'),('one','unrelated','unresolved')`)
	at := now.Add(-time.Minute)
	rec := s.NewRequestRecorder()
	for _, name := range []string{"web", "site", "web"} {
		rec.RecordRequest("one", ids[name], at, 20*time.Millisecond, 503)
	}
	rec.RecordRequest("one", ids["other"], at, 20*time.Millisecond, 504)
	rec.RecordRequest("one", ids["qa"], at, 20*time.Millisecond, 504)
	rec.RecordRequest("two", ids["foreign"], at, 20*time.Millisecond, 504)
	rec.Stop()
	require.Nil(t, load(viewer))
	count(1)
	var label string
	require.NoError(t, s.DB.Get(&label, "SELECT label FROM sandbox_apps WHERE sandbox_id='worker'"))
	s.ReleaseFailed(reader, "one", label, "release-worker", at.Add(-4*time.Hour))
	s.HealthFailed(reader, "two", label, "release-worker", at)
	s.ReleaseFailed(reader, "one", label, "release-web", at)
	s.ReleaseFailed(retention.WithPolicy(reader, true), "one", label, "release-worker", at)
	count(1)
	s.ReleaseFailed(reader, "one", label, "release-worker", at)
	count(2)
	require.Nil(t, load(retention.WithPolicy(reader, true)))
	// These keys are lower(hex(cityHash64(normalized_error))) in the existing
	// Issues contract. Triage can be recorded without an alert registry row.
	pgscratch.MustExec(t, s.DB, `INSERT INTO issue_states(tenant_id,fingerprint,status,resolved_at) VALUES
 ('one','582d689a7795f03d','resolved',now()),('one','efa1cc02e9206d66','ignored',NULL)`)
	count(0)
	pgscratch.MustExec(t, s.DB, `UPDATE issue_states SET resolved_at=now()-interval '10 minutes'
 WHERE tenant_id='one' AND fingerprint='582d689a7795f03d'`)
	count(1)
	pgscratch.MustExec(t, s.DB, `UPDATE issue_states SET status='unresolved'
 WHERE tenant_id='one' AND fingerprint='efa1cc02e9206d66'`)
	count(2)
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET workspace_incarnation='new' WHERE id='worker';
 UPDATE hosting_placements SET placed_at=now() WHERE sandbox_id='web'`)
	count(1)
	pgscratch.MustExec(t, s.DB, `DELETE FROM hosting_placements WHERE sandbox_id='site'`)
	require.Nil(t, load(reader))
	for _, span := range spans.Ended() {
		require.Equal(t, codes.Error, span.Status().Code)
		require.Contains(t, []string{"Hosting app server error", "Hosting app gateway timeout", "Hosting worker release failed"}, span.Status().Description)
		require.Len(t, span.Attributes(), 1)
		require.Equal(t, "tenant.id", string(span.Attributes()[0].Key))
		require.False(t, span.Parent().IsValid())
	}
	require.Len(t, spans.Ended(), 5)
}

func TestHostingOverviewUnsampledErrors(t *testing.T) {
	s, ids, at := overviewFixture(t)
	provider := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.NeverSample()))
	defer provider.Shutdown(context.Background())
	s.IssueTracer = provider.Tracer("test")
	rec := s.NewRequestRecorder()
	rec.RecordRequest("one", ids["web"], at.Add(-2*time.Minute), time.Second, 500)
	rec.Stop()
	env, err := s.Environment(overviewReader(t.Context(), "sandboxes.read", "issues.read"), "one", "shop", "production")
	require.NoError(t, err)
	require.NotNil(t, env.Traffic)
	require.Nil(t, env.Issues)
}
