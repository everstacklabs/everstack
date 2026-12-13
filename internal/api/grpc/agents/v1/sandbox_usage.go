package v1

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func usagePeriod(msg *agentspb.ListSandboxUsageRequest, now time.Time) (sandbox.UsageRange, time.Time, error) {
	bad := connect.NewError(connect.CodeInvalidArgument, errors.New("choose a UTC month, lifetime or a valid date range and sort order"))
	r := sandbox.UsageRange{Order: msg.Sort, Offset: int(msg.Offset), Limit: int(msg.Limit)}
	if r.Limit == 0 {
		r.Limit = 50
	}
	at := now.UTC().Truncate(time.Microsecond)
	if msg.AsOf != nil {
		if !msg.AsOf.IsValid() || msg.AsOf.AsTime().After(at) {
			return r, at, bad
		}
		at = msg.AsOf.AsTime().UTC().Truncate(time.Microsecond)
	}
	switch {
	case msg.StartTime != nil || msg.EndTime != nil:
		if msg.Month != "" || !msg.StartTime.IsValid() || !msg.EndTime.IsValid() {
			return r, at, bad
		}
		r.Start = msg.StartTime.AsTime().UTC().Truncate(time.Microsecond)
		r.End = msg.EndTime.AsTime().UTC().Truncate(time.Microsecond)
	case msg.Month == "all":
		r.Start = time.Unix(0, 0).UTC()
		r.End = at
	default:
		month := msg.Month
		if month == "" {
			month = at.Format("2006-01")
		}
		start, err := time.Parse("2006-01", month)
		if err != nil {
			return r, at, bad
		}
		r.Start = start
		r.End = start.AddDate(0, 1, 0)
	}
	if r.End.After(at) {
		r.End = at
	}
	if r.Start.Before(time.Unix(0, 0)) || !r.Valid() || len(msg.Revision) > 64 {
		return r, at, bad
	}
	return r, at, nil
}

func (s *Server) ListSandboxUsage(ctx context.Context, req *connect.Request[agentspb.ListSandboxUsageRequest]) (*connect.Response[agentspb.ListSandboxUsageResponse], error) {
	scope, err := s.resolveSandboxTenantInstanceScope(ctx, "")
	if err != nil {
		return nil, err
	}
	tenantID := scope.SandboxTenantID()
	if tenantID == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("instance context required"))
	}
	r, at, err := usagePeriod(req.Msg, time.Now())
	if err != nil {
		return nil, err
	}
	if s.db == nil || s.sandboxMgr == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("sandbox metering is unavailable"))
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	usage, err := s.sandboxMgr.ComputeUsage(ctx, s.db, tenantID, r)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		logger.WithFields("error", err.Error()).Warn("sandbox: usage report failed")
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("could not load sandbox usage"))
	}
	if req.Msg.Revision != "" && req.Msg.Revision != usage.Revision {
		return nil, connect.NewError(connect.CodeAborted, errors.New("usage changed while exporting, please refresh and retry"))
	}
	out := &agentspb.ListSandboxUsageResponse{
		StartTime: timestamppb.New(r.Start), EndTime: timestamppb.New(r.End), AsOf: timestamppb.New(at),
		Total: int32(usage.Total), EstimatedCount: int32(usage.EstimatedCount), DeletedCount: int32(usage.DeletedCount),
		ComputeSeconds: usage.ComputeSeconds, Runs: usage.Runs, SettledUsd: usage.SettledUSD,
		EstimatedUsd: usage.EstimatedUSD, TotalUsd: usage.TotalUSD, DeletedUsd: usage.DeletedUSD, Revision: usage.Revision,
	}
	for _, item := range usage.Rows {
		out.Rows = append(out.Rows, &agentspb.SandboxUsageRow{
			SandboxId: item.ID, ShortCode: item.ShortCode, Name: item.Name, Deleted: item.Deleted,
			ComputeSeconds: item.Seconds, Runs: item.Runs, HasEstimate: item.HasEstimate,
			SettledUsd: item.Settled, EstimatedUsd: item.Estimated, TotalUsd: item.Total,
		})
	}
	return connect.NewResponse(out), nil
}

func (g *GrpcServer) ListSandboxUsage(ctx context.Context, req *agentspb.ListSandboxUsageRequest) (*agentspb.ListSandboxUsageResponse, error) {
	resp, err := g.base.ListSandboxUsage(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, connectToGRPCStatus(err)
	}
	return resp.Msg, nil
}
