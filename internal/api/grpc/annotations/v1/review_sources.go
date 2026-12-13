package v1

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/lib/pq"

	"github.com/everstacklabs/everstack/internal/api/surfaceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	annotationscmd "github.com/everstacklabs/everstack/internal/commands/handlers/annotations"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	eval "github.com/everstacklabs/everstack/internal/services/eval_runner"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/annotations/v1"
)

// Batch membership grants no access to source content. Check the permission
// used by its owning service before selecting any source identifiers.
func requireSourceRead(ctx context.Context, proc string) error {
	if (contextkeys.GetAPIKeyID(ctx) != "" || contextkeys.GetAPIKeyHash(ctx) != "") && !surfaceauth.Procedure(contextkeys.GetAPIKeySurfaces(ctx), proc) {
		return connect.NewError(connect.CodePermissionDenied, errors.New("this API key cannot read the selected source"))
	}
	perm, known := surfaceauth.AccessFor(proc)
	if !known {
		return connect.NewError(connect.CodePermissionDenied, errors.New("unknown review source"))
	}
	err := entryaccess.CheckPermission(ctx, nil, proc, perm)
	if errors.Is(err, entryaccess.ErrPolicyUnavailable) {
		return connect.NewError(connect.CodeUnavailable, err)
	}
	if err != nil {
		return connect.NewError(connect.CodePermissionDenied, err)
	}
	return nil
}

func (s *Server) reviewBatch(ctx context.Context, tenant string, m *pb.AddItemsToQueueBatchRequest) ([]annotationscmd.BatchItem, error) {
	sources := 0
	for _, id := range []string{m.EvalRunId, m.DatasetId, m.ComparisonId, m.TrafficRuleId} {
		if id != "" {
			sources++
		}
	}
	if len(m.Items) > 0 || sources != 1 || m.ZeroScores && m.EvalRunId == "" || m.MaxItems < 0 || m.MaxItems > 1000 ||
		m.ScorerId != "" && m.ComparisonId == "" && m.TrafficRuleId == "" || m.Days != 0 && m.TrafficRuleId == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("choose one source and between 1 and 1,000 examples"))
	}
	if s.db == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("review sources are unavailable"))
	}
	limit := m.MaxItems
	if limit == 0 {
		limit = 100
	}
	// Select only IDs and apply the limit after excluding existing reviews.
	// Projection verifies run membership and completion again at write time.
	var rows []annotationscmd.BatchItem
	var err error
	if m.ComparisonId != "" {
		if err := requireSourceRead(ctx, "/everstack.datasets.v1.EvalService/ListComparisonRows"); err != nil {
			return nil, err
		}
		candidates, err := eval.RegressionCandidates(ctx, s.db, tenant, m.ComparisonId, m.ScorerId)
		if errors.Is(err, eval.ErrComparisonNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, err)
		}
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, errors.New("could not find the compared responses"))
		}
		if len(candidates) == 0 {
			return nil, nil
		}
		var ids []string
		err = s.db.SelectContext(ctx, &ids, `SELECT s.id FROM unnest($1::text[]) WITH ORDINALITY s(id,idx)
            WHERE NOT EXISTS (SELECT 1 FROM annotation_queue_items i WHERE i.tenant_id=$2 AND i.queue_id=$3 AND i.eval_run_item_id=s.id)
            ORDER BY s.idx LIMIT $4`, pq.Array(candidates), tenant, m.QueueId, limit)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, errors.New("could not check existing reviews"))
		}
		for _, id := range ids {
			rows = append(rows, annotationscmd.BatchItem{EvalRunItemID: id})
		}
	} else if m.TrafficRuleId != "" {
		if err := requireSourceRead(ctx, "/everstack.traces.v1.TracesService/ListTraces"); err != nil {
			return nil, err
		}
		if err := requireSourceRead(ctx, "/everstack.datasets.v1.EvalService/GetTrafficQuality"); err != nil {
			return nil, err
		}
		if m.ScorerId == "" || m.Days != 1 && m.Days != 7 && m.Days != 14 && m.Days != 30 {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("select a live measure and time range"))
		}
		var existing []string
		if err := s.db.SelectContext(ctx, &existing, `SELECT DISTINCT trace_id FROM annotation_queue_items WHERE tenant_id=$1 AND queue_id=$2
            AND trace_id<>'' AND COALESCE(observation_id,'')=''`, tenant, m.QueueId); err != nil {
			return nil, connect.NewError(connect.CodeInternal, errors.New("could not load the review queue"))
		}
		used := make(map[string]bool, len(existing))
		for _, id := range existing {
			used[id] = true
		}
		answers, err := s.sampler.FlaggedTraffic(ctx, tenant, m.TrafficRuleId, m.ScorerId, int(m.Days), int(limit), used)
		if err != nil {
			return nil, connect.NewError(connect.CodeUnavailable, errors.New("could not read flagged answers"))
		}
		for _, answer := range answers {
			rows = append(rows, annotationscmd.BatchItem{TraceID: answer.TraceID, LiveEvidence: &annotationscmd.LiveReviewEvidence{
				RuleID: m.TrafficRuleId, ScorerID: m.ScorerId, Value: answer.Value, Threshold: answer.Threshold, ChoiceScores: answer.ChoiceScores,
			}})
		}
	} else if m.EvalRunId != "" {
		if err := requireSourceRead(ctx, "/everstack.datasets.v1.EvalService/GetEvalRunItems"); err != nil {
			return nil, err
		}
		var ids []string
		err = s.db.SelectContext(ctx, &ids, `SELECT i.id FROM eval_run_items i
            WHERE tenant_id=$1 AND eval_run_id=$2 AND status='completed'
            AND (NOT $3::boolean OR EXISTS (SELECT 1 FROM jsonb_each(i.scores) s WHERE s.value IN ('false'::jsonb,'0'::jsonb)))
            AND NOT EXISTS (SELECT 1 FROM annotation_queue_items q WHERE q.tenant_id=$1 AND q.queue_id=$4 AND q.eval_run_item_id=i.id)
            ORDER BY i.created_at,i.id LIMIT $5`, tenant, m.EvalRunId, m.ZeroScores, m.QueueId, limit)
		for _, id := range ids {
			rows = append(rows, annotationscmd.BatchItem{EvalRunItemID: id})
		}
	} else {
		if err := requireSourceRead(ctx, "/everstack.datasets.v1.DatasetService/ListDatasetItems"); err != nil {
			return nil, err
		}
		var refs []struct {
			Trace string `db:"trace"`
			Span  string `db:"span"`
		}
		err = s.db.SelectContext(ctx, &refs, `SELECT DISTINCT d.source_trace_id AS trace,COALESCE(d.source_observation_id,'') AS span
            FROM dataset_items d JOIN datasets parent ON d.dataset_id=parent.id AND parent.tenant_id=d.tenant_id
            WHERE d.tenant_id=$1 AND d.dataset_id=$2 AND d.status='active' AND parent.archived_at IS NULL AND d.source_trace_id<>''
            AND NOT EXISTS (SELECT 1 FROM annotation_queue_items q WHERE q.tenant_id=$1 AND q.queue_id=$3
                AND q.trace_id=d.source_trace_id AND COALESCE(q.observation_id,'')=COALESCE(d.source_observation_id,''))
            ORDER BY trace,span LIMIT $4`, tenant, m.DatasetId, m.QueueId, limit)
		for _, ref := range refs {
			rows = append(rows, annotationscmd.BatchItem{TraceID: ref.Trace, ObservationID: ref.Span})
		}
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("could not load review sources"))
	}
	return rows, nil
}

func (s *Server) newTraceIDs(ctx context.Context, tenant, queue string, ids []string) ([]annotationscmd.BatchItem, error) {
	var used []string
	if s.db == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("review sources are unavailable"))
	}
	if err := s.db.SelectContext(ctx, &used, `SELECT trace_id FROM annotation_queue_items
        WHERE tenant_id=$1 AND queue_id=$2 AND trace_id=ANY($3::text[]) AND COALESCE(observation_id,'')=''`, tenant, queue, pq.Array(ids)); err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("could not read queue items"))
	}
	seen := map[string]bool{"": true}
	for _, id := range used {
		seen[id] = true
	}
	var batch []annotationscmd.BatchItem
	for _, id := range ids {
		if !seen[id] {
			batch = append(batch, annotationscmd.BatchItem{TraceID: id})
			seen[id] = true
		}
	}
	return batch, nil
}
