package v1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/authzresource"
	datasetscmd "github.com/everstacklabs/everstack/internal/commands/handlers/datasets"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/enterprise"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/utils"
	"github.com/everstacklabs/everstack/internal/query"
	datasetsquery "github.com/everstacklabs/everstack/internal/query/handlers/datasets"
	eval_runner "github.com/everstacklabs/everstack/internal/services/eval_runner"
	datasetspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// getSys retrieves the CQRS system from either request or server context.
func (s *DatasetServer) getSys(ctx context.Context) (*cqrs.System, error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}
	return sys, nil
}

// getTenantID returns the tenant id set by the auth middleware. The reqTenantID
// argument is intentionally ignored — it is client-controlled and accepting it
// would let any caller read another tenant's data, which is the cross-tenant
// leak class this helper now actively guards against. The argument is kept on
// the signature so existing call sites compile, but it is dropped on the floor
// here. Empty result means "request is unauthenticated"; callers must treat
// that as an error before issuing a query.
func getTenantID(ctx context.Context, _ string) string {
	return contextkeys.GetTenantID(ctx)
}

func ensureTenantSchema(ctx context.Context, tenantID string) context.Context {
	if tenantID == "" {
		return ctx
	}
	if database.TenantSchemaFromContext(ctx) == "" {
		return database.WithTenantSchema(ctx, tenantID)
	}
	return ctx
}

// ===== Dataset RPCs =====

func (s *DatasetServer) CreateDataset(ctx context.Context, req *connect.Request[datasetspb.CreateDatasetRequest]) (*connect.Response[datasetspb.CreateDatasetResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	if database.TenantSchemaFromContext(ctx) == "" && tenantID != "" {
		ctx = database.WithTenantSchema(ctx, tenantID)
	}
	userID := contextkeys.GetUserID(ctx)

	var metadata map[string]interface{}
	if req.Msg.GetMetadata() != nil {
		metadata = req.Msg.GetMetadata().AsMap()
	}

	cmd := datasetscmd.NewCreateDatasetCommand(
		tenantID,
		req.Msg.GetName(),
		req.Msg.GetDescription(),
		userID,
		"",
		metadata,
	)

	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	// Record the resource -> instance parent link (+ a manager grant for the
	// creator) so the ReBAC engine can resolve inherited per-resource access.
	// No-op unless authz is enabled.
	authzresource.OnResourceCreated(ctx, "dataset", cmd.ID, userID)

	resp := &datasetspb.CreateDatasetResponse{
		Dataset: &datasetspb.Dataset{
			Id:       cmd.ID,
			TenantId: tenantID,
			Name:     req.Msg.GetName(),
		},
	}
	return connect.NewResponse(resp), nil
}

func (s *DatasetServer) GetDataset(ctx context.Context, req *connect.Request[datasetspb.GetDatasetRequest]) (*connect.Response[datasetspb.GetDatasetResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	q := datasetsquery.NewGetDatasetByIDQuery(req.Msg.GetId(), tenantID)
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if res == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("dataset not found"))
	}

	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}

	rm, ok := data.(*datasetsquery.DatasetReadModel)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, errors.New("unexpected data type"))
	}

	return connect.NewResponse(&datasetspb.GetDatasetResponse{Dataset: datasetToProto(rm)}), nil
}

func (s *DatasetServer) ListDatasets(ctx context.Context, req *connect.Request[datasetspb.ListDatasetsRequest]) (*connect.Response[datasetspb.ListDatasetsResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	q := datasetsquery.NewListDatasetsQuery(tenantID, int(req.Msg.GetLimit()), int(req.Msg.GetOffset()))
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var datasets []*datasetspb.Dataset
	if res != nil {
		var data interface{} = res
		if resp, ok := res.(*query.Response); ok {
			data = resp.Data
		}
		if list, ok := data.([]datasetsquery.DatasetReadModel); ok {
			for i := range list {
				datasets = append(datasets, datasetToProto(&list[i]))
			}
		}
	}

	return connect.NewResponse(&datasetspb.ListDatasetsResponse{Datasets: datasets}), nil
}

func (s *DatasetServer) UpdateDataset(ctx context.Context, req *connect.Request[datasetspb.UpdateDatasetRequest]) (*connect.Response[datasetspb.UpdateDatasetResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	ctx = ensureTenantSchema(ctx, tenantID)
	userID := contextkeys.GetUserID(ctx)

	cmd := datasetscmd.NewUpdateDatasetCommand(req.Msg.GetId(), tenantID, userID, "")
	if req.Msg.Name != nil {
		cmd.Name = req.Msg.Name
	}
	if req.Msg.Description != nil {
		cmd.Description = req.Msg.Description
	}
	if req.Msg.GetMetadata() != nil {
		cmd.Metadata = req.Msg.GetMetadata().AsMap()
	}

	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&datasetspb.UpdateDatasetResponse{
		Dataset: &datasetspb.Dataset{
			Id:       req.Msg.GetId(),
			TenantId: tenantID,
		},
	}), nil
}

func (s *DatasetServer) DeleteDataset(ctx context.Context, req *connect.Request[datasetspb.DeleteDatasetRequest]) (*connect.Response[datasetspb.DeleteDatasetResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	ctx = ensureTenantSchema(ctx, tenantID)
	userID := contextkeys.GetUserID(ctx)

	cmd := datasetscmd.NewDeleteDatasetCommand(req.Msg.GetId(), tenantID, userID, "")
	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	// Remove the resource's authz parent link. No-op unless authz is enabled.
	authzresource.OnResourceDeleted(ctx, "dataset", req.Msg.GetId())

	return connect.NewResponse(&datasetspb.DeleteDatasetResponse{
		Success: true,
		Message: "dataset deletion dispatched",
	}), nil
}

// ===== DatasetItem RPCs =====

func (s *DatasetServer) CreateDatasetItem(ctx context.Context, req *connect.Request[datasetspb.CreateDatasetItemRequest]) (*connect.Response[datasetspb.CreateDatasetItemResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	userID := contextkeys.GetUserID(ctx)

	var input, expectedOutput, metadata map[string]interface{}
	if req.Msg.GetInput() != nil {
		input = req.Msg.GetInput().AsMap()
	}
	if req.Msg.GetExpectedOutput() != nil {
		expectedOutput = req.Msg.GetExpectedOutput().AsMap()
	}
	if req.Msg.GetMetadata() != nil {
		metadata = req.Msg.GetMetadata().AsMap()
	}

	cmd := datasetscmd.NewCreateDatasetItemCommand(
		tenantID,
		req.Msg.GetDatasetId(),
		userID,
		"",
		input,
		expectedOutput,
		metadata,
		req.Msg.GetSourceTraceId(),
		req.Msg.GetSourceObservationId(),
	)

	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&datasetspb.CreateDatasetItemResponse{
		Item: &datasetspb.DatasetItem{
			Id:        cmd.ID,
			DatasetId: req.Msg.GetDatasetId(),
			TenantId:  tenantID,
			Status:    "active",
		},
	}), nil
}

func (s *DatasetServer) CreateDatasetItemBatch(ctx context.Context, req *connect.Request[datasetspb.CreateDatasetItemBatchRequest]) (*connect.Response[datasetspb.CreateDatasetItemBatchResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	userID := contextkeys.GetUserID(ctx)

	var items []datasetscmd.CreateDatasetItemCommand
	for _, item := range req.Msg.GetItems() {
		var input, expectedOutput, metadata map[string]interface{}
		if item.GetInput() != nil {
			input = item.GetInput().AsMap()
		}
		if item.GetExpectedOutput() != nil {
			expectedOutput = item.GetExpectedOutput().AsMap()
		}
		if item.GetMetadata() != nil {
			metadata = item.GetMetadata().AsMap()
		}

		itemCmd := datasetscmd.NewCreateDatasetItemCommand(
			tenantID,
			req.Msg.GetDatasetId(),
			userID,
			"",
			input,
			expectedOutput,
			metadata,
			item.GetSourceTraceId(),
			item.GetSourceObservationId(),
		)
		items = append(items, *itemCmd)
	}

	cmd := datasetscmd.NewCreateDatasetItemBatchCommand(tenantID, req.Msg.GetDatasetId(), userID, "", items)
	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var responseItems []*datasetspb.DatasetItem
	for _, item := range items {
		responseItems = append(responseItems, &datasetspb.DatasetItem{
			Id:        item.ID,
			DatasetId: req.Msg.GetDatasetId(),
			TenantId:  tenantID,
			Status:    "active",
		})
	}

	return connect.NewResponse(&datasetspb.CreateDatasetItemBatchResponse{Items: responseItems}), nil
}

func (s *DatasetServer) GetDatasetItem(ctx context.Context, req *connect.Request[datasetspb.GetDatasetItemRequest]) (*connect.Response[datasetspb.GetDatasetItemResponse], error) {
	// GetDatasetItem uses the same ListDatasetItems query with a post-filter, or a dedicated query.
	// For simplicity, we query by ID using raw SQL through the query bus pattern.
	// Since we don't have a dedicated GetDatasetItemByID query handler yet, return unimplemented.
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("GetDatasetItem not yet implemented — use ListDatasetItems"))
}

func (s *DatasetServer) ListDatasetItems(ctx context.Context, req *connect.Request[datasetspb.ListDatasetItemsRequest]) (*connect.Response[datasetspb.ListDatasetItemsResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	ctx = ensureTenantSchema(ctx, tenantID)

	var status *string
	if req.Msg.Status != nil {
		status = req.Msg.Status
	}

	q := datasetsquery.NewListDatasetItemsQuery(tenantID, req.Msg.GetDatasetId(), status, int(req.Msg.GetLimit()), int(req.Msg.GetOffset()))
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var items []*datasetspb.DatasetItem
	if res != nil {
		var data interface{} = res
		if resp, ok := res.(*query.Response); ok {
			data = resp.Data
		}
		if list, ok := data.([]datasetsquery.DatasetItemReadModel); ok {
			for i := range list {
				items = append(items, datasetItemToProto(&list[i]))
			}
		}
	}

	return connect.NewResponse(&datasetspb.ListDatasetItemsResponse{Items: items}), nil
}

func (s *DatasetServer) UpdateDatasetItem(ctx context.Context, req *connect.Request[datasetspb.UpdateDatasetItemRequest]) (*connect.Response[datasetspb.UpdateDatasetItemResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	userID := contextkeys.GetUserID(ctx)

	cmd := datasetscmd.NewUpdateDatasetItemCommand(req.Msg.GetId(), tenantID, userID, "")
	if req.Msg.GetInput() != nil {
		cmd.Input = req.Msg.GetInput().AsMap()
	}
	if req.Msg.GetExpectedOutput() != nil {
		cmd.ExpectedOutput = req.Msg.GetExpectedOutput().AsMap()
	}
	if req.Msg.GetMetadata() != nil {
		cmd.Metadata = req.Msg.GetMetadata().AsMap()
	}
	if req.Msg.Status != nil {
		cmd.Status = req.Msg.Status
	}

	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&datasetspb.UpdateDatasetItemResponse{
		Item: &datasetspb.DatasetItem{
			Id:       req.Msg.GetId(),
			TenantId: tenantID,
		},
	}), nil
}

func (s *DatasetServer) DeleteDatasetItem(ctx context.Context, req *connect.Request[datasetspb.DeleteDatasetItemRequest]) (*connect.Response[datasetspb.DeleteDatasetItemResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	userID := contextkeys.GetUserID(ctx)

	cmd := datasetscmd.NewDeleteDatasetItemCommand(req.Msg.GetId(), tenantID, userID, "")
	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&datasetspb.DeleteDatasetItemResponse{
		Success: true,
		Message: "dataset item deletion dispatched",
	}), nil
}

// ===== ScoreConfig RPCs =====

func (s *DatasetServer) CreateScoreConfig(ctx context.Context, req *connect.Request[datasetspb.CreateScoreConfigRequest]) (*connect.Response[datasetspb.CreateScoreConfigResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	userID := contextkeys.GetUserID(ctx)

	var minValue, maxValue *float64
	if req.Msg.MinValue != nil {
		v := req.Msg.GetMinValue()
		minValue = &v
	}
	if req.Msg.MaxValue != nil {
		v := req.Msg.GetMaxValue()
		maxValue = &v
	}

	var categories map[string]interface{}
	if req.Msg.GetCategories() != nil {
		categories = req.Msg.GetCategories().AsMap()
	}

	cmd := datasetscmd.NewCreateScoreConfigCommand(
		tenantID,
		req.Msg.GetName(),
		req.Msg.GetDataType(),
		req.Msg.GetDescription(),
		userID,
		"",
		minValue,
		maxValue,
		categories,
		req.Msg.GetEvalPrompt(),
		req.Msg.GetEvalModel(),
		req.Msg.GetScorerCode(),
		req.Msg.GetScorerLanguage(),
		req.Msg.GetUseSandbox(),
	)

	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&datasetspb.CreateScoreConfigResponse{
		ScoreConfig: &datasetspb.ScoreConfig{
			Id:       cmd.ID,
			TenantId: tenantID,
			Name:     req.Msg.GetName(),
			DataType: req.Msg.GetDataType(),
		},
	}), nil
}

func (s *DatasetServer) GetScoreConfig(ctx context.Context, req *connect.Request[datasetspb.GetScoreConfigRequest]) (*connect.Response[datasetspb.GetScoreConfigResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	q := datasetsquery.NewGetScoreConfigQuery(req.Msg.GetId(), tenantID)
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if res == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("score config not found"))
	}

	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}

	rm, ok := data.(*datasetsquery.ScoreConfigReadModel)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, errors.New("unexpected data type"))
	}

	return connect.NewResponse(&datasetspb.GetScoreConfigResponse{ScoreConfig: scoreConfigToProto(rm)}), nil
}

func (s *DatasetServer) ListScoreConfigs(ctx context.Context, req *connect.Request[datasetspb.ListScoreConfigsRequest]) (*connect.Response[datasetspb.ListScoreConfigsResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	q := datasetsquery.NewListScoreConfigsQuery(tenantID, int(req.Msg.GetLimit()), int(req.Msg.GetOffset()))
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var configs []*datasetspb.ScoreConfig
	if res != nil {
		var data interface{} = res
		if resp, ok := res.(*query.Response); ok {
			data = resp.Data
		}
		if list, ok := data.([]datasetsquery.ScoreConfigReadModel); ok {
			for i := range list {
				configs = append(configs, scoreConfigToProto(&list[i]))
			}
		}
	}

	return connect.NewResponse(&datasetspb.ListScoreConfigsResponse{ScoreConfigs: configs}), nil
}

func (s *DatasetServer) UpdateScoreConfig(ctx context.Context, req *connect.Request[datasetspb.UpdateScoreConfigRequest]) (*connect.Response[datasetspb.UpdateScoreConfigResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	userID := contextkeys.GetUserID(ctx)

	cmd := datasetscmd.NewUpdateScoreConfigCommand(req.Msg.GetId(), tenantID, userID, "")
	if req.Msg.Name != nil {
		cmd.Name = req.Msg.Name
	}
	if req.Msg.Description != nil {
		cmd.Description = req.Msg.Description
	}
	if req.Msg.MinValue != nil {
		v := req.Msg.GetMinValue()
		cmd.MinValue = &v
	}
	if req.Msg.MaxValue != nil {
		v := req.Msg.GetMaxValue()
		cmd.MaxValue = &v
	}
	if req.Msg.GetCategories() != nil {
		cmd.Categories = req.Msg.GetCategories().AsMap()
	}
	if req.Msg.EvalPrompt != nil {
		cmd.EvalPrompt = req.Msg.EvalPrompt
	}
	if req.Msg.EvalModel != nil {
		cmd.EvalModel = req.Msg.EvalModel
	}
	if req.Msg.IsArchived != nil {
		cmd.IsArchived = req.Msg.IsArchived
	}
	if req.Msg.ScorerCode != nil {
		cmd.ScorerCode = req.Msg.ScorerCode
	}
	if req.Msg.ScorerLanguage != nil {
		cmd.ScorerLanguage = req.Msg.ScorerLanguage
	}
	if req.Msg.UseSandbox != nil {
		cmd.UseSandbox = req.Msg.UseSandbox
	}

	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&datasetspb.UpdateScoreConfigResponse{
		ScoreConfig: &datasetspb.ScoreConfig{
			Id:       req.Msg.GetId(),
			TenantId: tenantID,
		},
	}), nil
}

func (s *DatasetServer) DeleteScoreConfig(ctx context.Context, req *connect.Request[datasetspb.DeleteScoreConfigRequest]) (*connect.Response[datasetspb.DeleteScoreConfigResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	userID := contextkeys.GetUserID(ctx)

	cmd := datasetscmd.NewDeleteScoreConfigCommand(req.Msg.GetId(), tenantID, userID, "")
	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&datasetspb.DeleteScoreConfigResponse{
		Success: true,
		Message: "score config deletion dispatched",
	}), nil
}

// ===== Built-in Metrics =====

func (s *DatasetServer) ListBuiltinMetrics(ctx context.Context, req *connect.Request[datasetspb.ListBuiltinMetricsRequest]) (*connect.Response[datasetspb.ListBuiltinMetricsResponse], error) {
	templates := eval_runner.GetBuiltinMetrics()
	metrics := make([]*datasetspb.BuiltinMetric, len(templates))
	for i, t := range templates {
		metrics[i] = &datasetspb.BuiltinMetric{
			Key:         t.Key,
			Name:        t.Name,
			Description: t.Description,
			DataType:    t.DataType,
			EvalPrompt:  t.EvalPrompt,
			MinValue:    t.MinValue,
			MaxValue:    t.MaxValue,
			Category:    t.Category,
		}
	}
	return connect.NewResponse(&datasetspb.ListBuiltinMetricsResponse{Metrics: metrics}), nil
}

// ===== EvalRun RPCs (on EvalServer) =====

func (s *EvalServer) getSys(ctx context.Context) (*cqrs.System, error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}
	return sys, nil
}

func (s *EvalServer) CreateEvalRun(ctx context.Context, req *connect.Request[datasetspb.CreateEvalRunRequest]) (*connect.Response[datasetspb.CreateEvalRunResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	userID := contextkeys.GetUserID(ctx)

	var evalConfig map[string]interface{}
	if req.Msg.GetEvalConfig() != nil {
		evalConfig = req.Msg.GetEvalConfig().AsMap()
	}

	cmd := datasetscmd.NewCreateEvalRunCommand(
		tenantID,
		req.Msg.GetDatasetId(),
		req.Msg.GetName(),
		req.Msg.GetDescription(),
		req.Msg.GetEvalTargetType(),
		req.Msg.GetEvalTargetId(),
		userID,
		"",
		evalConfig,
		req.Msg.GetScorerConfigIds(),
	)

	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&datasetspb.CreateEvalRunResponse{
		EvalRun: &datasetspb.EvalRun{
			Id:        cmd.ID,
			TenantId:  tenantID,
			DatasetId: req.Msg.GetDatasetId(),
			Name:      req.Msg.GetName(),
			Status:    "pending",
		},
	}), nil
}

func (s *EvalServer) GetEvalRun(ctx context.Context, req *connect.Request[datasetspb.GetEvalRunRequest]) (*connect.Response[datasetspb.GetEvalRunResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	ctx = ensureTenantSchema(ctx, tenantID)
	q := datasetsquery.NewGetEvalRunQuery(req.Msg.GetId(), tenantID)
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if res == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("eval run not found"))
	}

	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}

	rm, ok := data.(*datasetsquery.EvalRunReadModel)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, errors.New("unexpected data type"))
	}

	return connect.NewResponse(&datasetspb.GetEvalRunResponse{EvalRun: evalRunToProto(rm)}), nil
}

func (s *EvalServer) ListEvalRuns(ctx context.Context, req *connect.Request[datasetspb.ListEvalRunsRequest]) (*connect.Response[datasetspb.ListEvalRunsResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	ctx = ensureTenantSchema(ctx, tenantID)

	var datasetID, status *string
	if req.Msg.DatasetId != nil {
		datasetID = req.Msg.DatasetId
	}
	if req.Msg.Status != nil {
		status = req.Msg.Status
	}

	q := datasetsquery.NewListEvalRunsQuery(tenantID, datasetID, status, int(req.Msg.GetLimit()), int(req.Msg.GetOffset()))
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var runs []*datasetspb.EvalRun
	if res != nil {
		var data interface{} = res
		if resp, ok := res.(*query.Response); ok {
			data = resp.Data
		}
		if list, ok := data.([]datasetsquery.EvalRunReadModel); ok {
			for i := range list {
				runs = append(runs, evalRunToProto(&list[i]))
			}
		}
	}

	return connect.NewResponse(&datasetspb.ListEvalRunsResponse{EvalRuns: runs}), nil
}

func (s *EvalServer) CancelEvalRun(ctx context.Context, req *connect.Request[datasetspb.CancelEvalRunRequest]) (*connect.Response[datasetspb.CancelEvalRunResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	userID := contextkeys.GetUserID(ctx)

	cmd := datasetscmd.NewCancelEvalRunCommand(req.Msg.GetId(), tenantID, userID, "")
	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&datasetspb.CancelEvalRunResponse{
		EvalRun: &datasetspb.EvalRun{
			Id:       req.Msg.GetId(),
			TenantId: tenantID,
			Status:   "cancelled",
		},
	}), nil
}

func (s *EvalServer) RetryEvalRun(ctx context.Context, req *connect.Request[datasetspb.RetryEvalRunRequest]) (*connect.Response[datasetspb.RetryEvalRunResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	if req.Msg.GetId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("eval run id is required"))
	}

	db, ok := ctx.Value(contextkeys.PrimaryDB).(*sqlx.DB)
	if (!ok || db == nil) && sys.ProjectionManager != nil {
		db = sys.ProjectionManager.DB()
	}
	if db == nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("primary db not available"))
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	if tenantID == "" {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("tenant context missing"))
	}
	ctx = ensureTenantSchema(ctx, tenantID)
	retryAll := req.Msg.GetRetryAll()

	tx, err := db.Beginx()
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	defer func() { _ = tx.Rollback() }()

	schema := database.TenantSchemaFromContext(ctx)
	if schema == "" && tenantID != "" {
		schema = tenantID
	}
	if schema == "" {
		schema = "everstack"
	}
	fallbackAllowed := true
	if !isSafeSchema(schema) {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid schema: %s", schema))
	}
	resolvedSchema, err := resolveEvalSchema(ctx, tx, schema, fallbackAllowed)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	searchPath := pq.QuoteIdentifier(resolvedSchema)
	if resolvedSchema != "public" {
		searchPath = fmt.Sprintf("%s, public", searchPath)
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("SET search_path TO %s", searchPath)); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var updated int64
	if retryAll {
		res, err := tx.Exec(`
			UPDATE eval_run_items
			SET status = 'pending',
				output = NULL,
				trace_id = '',
				latency_ms = 0,
				cost = 0,
				token_usage = '{}',
				error = '',
				scores = '{}',
				updated_at = NOW()
			WHERE eval_run_id = $1 AND tenant_id = $2
		`, req.Msg.GetId(), tenantID)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		updated, _ = res.RowsAffected()
	} else {
		res, err := tx.Exec(`
			UPDATE eval_run_items
			SET status = 'pending',
				output = NULL,
				trace_id = '',
				latency_ms = 0,
				cost = 0,
				token_usage = '{}',
				error = '',
				scores = '{}',
				updated_at = NOW()
			WHERE eval_run_id = $1 AND tenant_id = $2 AND status = 'failed'
		`, req.Msg.GetId(), tenantID)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		updated, _ = res.RowsAffected()
	}

	var total, completed, failed int
	if err := tx.QueryRow(`
		SELECT
			COUNT(*) as total,
			COUNT(*) FILTER (WHERE status = 'completed') as completed,
			COUNT(*) FILTER (WHERE status = 'failed') as failed
		FROM eval_run_items
		WHERE eval_run_id = $1 AND tenant_id = $2
	`, req.Msg.GetId(), tenantID).Scan(&total, &completed, &failed); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	if _, err := tx.Exec(`
		UPDATE eval_runs
		SET status = 'pending',
			total_items = $2,
			completed_items = $3,
			failed_items = $4,
			started_at = NULL,
			completed_at = NULL,
			updated_at = NOW()
		WHERE id = $1 AND tenant_id = $5
	`, req.Msg.GetId(), total, completed, failed, tenantID); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	if err := tx.Commit(); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	if updated == 0 && !retryAll {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("no failed items to retry"))
	}

	q := datasetsquery.NewGetEvalRunQuery(req.Msg.GetId(), tenantID)
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if res == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("eval run not found"))
	}

	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}
	rm, ok := data.(*datasetsquery.EvalRunReadModel)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("unexpected data type"))
	}

	return connect.NewResponse(&datasetspb.RetryEvalRunResponse{
		EvalRun: evalRunToProto(rm),
	}), nil
}

func isSafeSchema(schema string) bool {
	if schema == "" {
		return false
	}
	for _, r := range schema {
		if r == 0 {
			return false
		}
	}
	return true
}

func resolveEvalSchema(ctx context.Context, tx *sqlx.Tx, preferred string, fallbackAllowed bool) (string, error) {
	candidates := []string{preferred}
	if fallbackAllowed {
		candidates = append(candidates, "everstack", "public")
	}
	seen := map[string]struct{}{}
	for _, s := range candidates {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		var exists bool
		err := tx.GetContext(ctx, &exists, `
			SELECT EXISTS (
				SELECT 1
				FROM pg_catalog.pg_class c
				JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
				WHERE c.relname = 'eval_run_items' AND n.nspname = $1
			)
		`, s)
		if err != nil {
			return "", err
		}
		if exists {
			return s, nil
		}
	}
	return "", fmt.Errorf("eval_run_items table not found in candidate schemas")
}

func (s *EvalServer) DeleteEvalRun(ctx context.Context, req *connect.Request[datasetspb.DeleteEvalRunRequest]) (*connect.Response[datasetspb.DeleteEvalRunResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	userID := contextkeys.GetUserID(ctx)

	cmd := datasetscmd.NewDeleteEvalRunCommand(req.Msg.GetId(), tenantID, userID, "")
	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&datasetspb.DeleteEvalRunResponse{
		Success: true,
		Message: "Eval run deleted",
	}), nil
}

func (s *EvalServer) GetEvalRunItems(ctx context.Context, req *connect.Request[datasetspb.GetEvalRunItemsRequest]) (*connect.Response[datasetspb.GetEvalRunItemsResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())

	var status *string
	if req.Msg.Status != nil {
		status = req.Msg.Status
	}

	q := datasetsquery.NewListEvalRunItemsQuery(tenantID, req.Msg.GetEvalRunId(), status, int(req.Msg.GetLimit()), int(req.Msg.GetOffset()))
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var items []*datasetspb.EvalRunItem
	if res != nil {
		var data interface{} = res
		if resp, ok := res.(*query.Response); ok {
			data = resp.Data
		}
		if list, ok := data.([]datasetsquery.EvalRunItemReadModel); ok {
			for i := range list {
				items = append(items, evalRunItemToProto(&list[i]))
			}
		}
	}

	return connect.NewResponse(&datasetspb.GetEvalRunItemsResponse{Items: items}), nil
}

func (s *EvalServer) GetEvalRunSummary(ctx context.Context, req *connect.Request[datasetspb.GetEvalRunSummaryRequest]) (*connect.Response[datasetspb.GetEvalRunSummaryResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	ctx = ensureTenantSchema(ctx, tenantID)
	q := datasetsquery.NewGetEvalRunQuery(req.Msg.GetId(), tenantID)
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if res == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("eval run not found"))
	}

	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}

	rm, ok := data.(*datasetsquery.EvalRunReadModel)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, errors.New("unexpected data type"))
	}

	evalRun := evalRunToProto(rm)

	// Parse score_summary as breakdown
	var scoreBreakdown *structpb.Struct
	if len(rm.ScoreSummary) > 0 {
		var m map[string]interface{}
		if err := json.Unmarshal(rm.ScoreSummary, &m); err == nil {
			scoreBreakdown, _ = structpb.NewStruct(m)
		}
	}

	return connect.NewResponse(&datasetspb.GetEvalRunSummaryResponse{
		EvalRun:        evalRun,
		ScoreBreakdown: scoreBreakdown,
	}), nil
}

func (s *EvalServer) CompareEvalRuns(ctx context.Context, req *connect.Request[datasetspb.CompareEvalRunsRequest]) (*connect.Response[datasetspb.CompareEvalRunsResponse], error) {
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	ctx = ensureTenantSchema(ctx, tenantID)

	var runs []*datasetspb.EvalRun
	for _, runID := range req.Msg.GetEvalRunIds() {
		q := datasetsquery.NewGetEvalRunQuery(runID, tenantID)
		res, err := sys.QueryBus.Execute(ctx, q)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		if res == nil {
			continue
		}

		var data interface{} = res
		if resp, ok := res.(*query.Response); ok {
			data = resp.Data
		}
		if rm, ok := data.(*datasetsquery.EvalRunReadModel); ok {
			runs = append(runs, evalRunToProto(rm))
		}
	}

	// Build comparison struct from score summaries
	comparison := map[string]interface{}{}
	for _, run := range runs {
		if run.ScoreSummary != nil {
			comparison[run.Id] = run.ScoreSummary.AsMap()
		}
	}
	comparisonStruct, _ := structpb.NewStruct(comparison)

	return connect.NewResponse(&datasetspb.CompareEvalRunsResponse{
		EvalRuns:   runs,
		Comparison: comparisonStruct,
	}), nil
}

// ===== Proto conversion helpers =====

func datasetToProto(rm *datasetsquery.DatasetReadModel) *datasetspb.Dataset {
	ds := &datasetspb.Dataset{
		Id:        rm.ID,
		TenantId:  rm.TenantID,
		Name:      rm.Name,
		CreatedAt: utils.ParseTimestamp(rm.CreatedAt),
		UpdatedAt: utils.ParseTimestamp(rm.UpdatedAt),
	}
	ds.Description = rm.Description

	if len(rm.Metadata) > 0 {
		var m map[string]interface{}
		if err := json.Unmarshal(rm.Metadata, &m); err == nil {
			if s, err := structpb.NewStruct(m); err == nil {
				ds.Metadata = s
			}
		}
	}

	if rm.ArchivedAt.Valid {
		ds.ArchivedAt = utils.ParseTimestamp(rm.ArchivedAt.String)
	}

	return ds
}

func datasetItemToProto(rm *datasetsquery.DatasetItemReadModel) *datasetspb.DatasetItem {
	item := &datasetspb.DatasetItem{
		Id:                  rm.ID,
		DatasetId:           rm.DatasetID,
		TenantId:            rm.TenantID,
		SourceTraceId:       rm.SourceTraceID,
		SourceObservationId: rm.SourceObservationID,
		Status:              rm.Status,
		CreatedAt:           utils.ParseTimestamp(rm.CreatedAt),
		UpdatedAt:           utils.ParseTimestamp(rm.UpdatedAt),
	}

	if len(rm.Input) > 0 {
		var m map[string]interface{}
		if err := json.Unmarshal(rm.Input, &m); err == nil {
			if s, err := structpb.NewStruct(m); err == nil {
				item.Input = s
			}
		}
	}

	if len(rm.ExpectedOutput) > 0 {
		var m map[string]interface{}
		if err := json.Unmarshal(rm.ExpectedOutput, &m); err == nil {
			if s, err := structpb.NewStruct(m); err == nil {
				item.ExpectedOutput = s
			}
		}
	}

	if len(rm.Metadata) > 0 {
		var m map[string]interface{}
		if err := json.Unmarshal(rm.Metadata, &m); err == nil {
			if s, err := structpb.NewStruct(m); err == nil {
				item.Metadata = s
			}
		}
	}

	return item
}

func scoreConfigToProto(rm *datasetsquery.ScoreConfigReadModel) *datasetspb.ScoreConfig {
	sc := &datasetspb.ScoreConfig{
		Id:             rm.ID,
		TenantId:       rm.TenantID,
		Name:           rm.Name,
		DataType:       rm.DataType,
		Description:    rm.Description,
		EvalPrompt:     rm.EvalPrompt,
		EvalModel:      rm.EvalModel,
		IsArchived:     rm.IsArchived,
		ScorerCode:     rm.ScorerCode,
		ScorerLanguage: rm.ScorerLanguage,
		UseSandbox:     rm.UseSandbox,
		CreatedAt:      utils.ParseTimestamp(rm.CreatedAt),
		UpdatedAt:      utils.ParseTimestamp(rm.UpdatedAt),
	}

	if rm.MinValue.Valid {
		v := rm.MinValue.Float64
		sc.MinValue = &v
	}
	if rm.MaxValue.Valid {
		v := rm.MaxValue.Float64
		sc.MaxValue = &v
	}

	if len(rm.Categories) > 0 {
		var m map[string]interface{}
		if err := json.Unmarshal(rm.Categories, &m); err == nil {
			if s, err := structpb.NewStruct(m); err == nil {
				sc.Categories = s
			}
		}
	}

	return sc
}

func evalRunToProto(rm *datasetsquery.EvalRunReadModel) *datasetspb.EvalRun {
	run := &datasetspb.EvalRun{
		Id:              rm.ID,
		TenantId:        rm.TenantID,
		DatasetId:       rm.DatasetID,
		Name:            rm.Name,
		Description:     rm.Description,
		Status:          rm.Status,
		EvalTargetType:  rm.EvalTargetType,
		EvalTargetId:    rm.EvalTargetID,
		ScorerConfigIds: rm.ScorerConfigIDs,
		TotalItems:      rm.TotalItems,
		CompletedItems:  rm.CompletedItems,
		FailedItems:     rm.FailedItems,
		CreatedAt:       utils.ParseTimestamp(rm.CreatedAt),
		UpdatedAt:       utils.ParseTimestamp(rm.UpdatedAt),
	}

	if len(rm.EvalConfig) > 0 {
		var m map[string]interface{}
		if err := json.Unmarshal(rm.EvalConfig, &m); err == nil {
			if s, err := structpb.NewStruct(m); err == nil {
				run.EvalConfig = s
			}
		}
	}

	if len(rm.ScoreSummary) > 0 {
		var m map[string]interface{}
		if err := json.Unmarshal(rm.ScoreSummary, &m); err == nil {
			if s, err := structpb.NewStruct(m); err == nil {
				run.ScoreSummary = s
			}
		}
	}

	if rm.StartedAt.Valid {
		run.StartedAt = utils.ParseTimestamp(rm.StartedAt.String)
	}
	if rm.CompletedAt.Valid {
		run.CompletedAt = utils.ParseTimestamp(rm.CompletedAt.String)
	}

	run.IsBaseline = rm.IsBaseline
	if rm.BaselineRunID.Valid {
		run.BaselineRunId = rm.BaselineRunID.String
	}

	if len(rm.RegressionResult) > 0 {
		var m map[string]interface{}
		if err := json.Unmarshal(rm.RegressionResult, &m); err == nil {
			if s, err := structpb.NewStruct(m); err == nil {
				run.RegressionResult = s
			}
		}
	}

	return run
}

func evalRunItemToProto(rm *datasetsquery.EvalRunItemReadModel) *datasetspb.EvalRunItem {
	item := &datasetspb.EvalRunItem{
		Id:            rm.ID,
		EvalRunId:     rm.EvalRunID,
		DatasetItemId: rm.DatasetItemID,
		TenantId:      rm.TenantID,
		Status:        rm.Status,
		TraceId:       rm.TraceID,
		LatencyMs:     rm.LatencyMs,
		Cost:          rm.Cost,
		Error:         rm.Error,
		CreatedAt:     utils.ParseTimestamp(rm.CreatedAt),
		UpdatedAt:     utils.ParseTimestamp(rm.UpdatedAt),
	}

	if len(rm.Output) > 0 {
		var m map[string]interface{}
		if err := json.Unmarshal(rm.Output, &m); err == nil {
			if s, err := structpb.NewStruct(m); err == nil {
				item.Output = s
			}
		}
	}

	if len(rm.TokenUsage) > 0 {
		var m map[string]interface{}
		if err := json.Unmarshal(rm.TokenUsage, &m); err == nil {
			if s, err := structpb.NewStruct(m); err == nil {
				item.TokenUsage = s
			}
		}
	}

	if len(rm.Scores) > 0 {
		var m map[string]interface{}
		if err := json.Unmarshal(rm.Scores, &m); err == nil {
			if s, err := structpb.NewStruct(m); err == nil {
				item.Scores = s
			}
		}
	}

	if len(rm.Input) > 0 {
		var m map[string]interface{}
		if err := json.Unmarshal(rm.Input, &m); err == nil {
			if s, err := structpb.NewStruct(m); err == nil {
				item.Input = s
			}
		}
	}

	if len(rm.ExpectedOutput) > 0 {
		var m map[string]interface{}
		if err := json.Unmarshal(rm.ExpectedOutput, &m); err == nil {
			if s, err := structpb.NewStruct(m); err == nil {
				item.ExpectedOutput = s
			}
		}
	}

	return item
}

// Suppress unused import warnings
var _ = timestamppb.Now
