package v1

import (
	context "context"
	"net/http"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cqrs"
	queryevents "github.com/everstacklabs/everstack/internal/query/handlers/events"
	eventspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/events/v1"
	eventsconnect "github.com/everstacklabs/everstack/pkg/grpc/everstack/events/v1/eventsconnect"
	"google.golang.org/protobuf/reflect/protoreflect"
)

type Server struct {
	ctx context.Context
}

type GrpcServer struct {
	eventspb.UnimplementedEventsServiceServer
}

func CreateServerWithContext(ctx context.Context) *Server { return &Server{ctx: ctx} }
func (s *Server) FileDescriptor() protoreflect.FileDescriptor {
	return eventspb.File_everstack_events_v1_events_service_proto
}
func (s *Server) AppName() string      { return eventsconnect.EventsServiceName }
func (s *Server) MethodPrefix() string { return eventsconnect.EventsServiceName }

// Methods
func (s *Server) ListEvents(ctx context.Context, req *connect.Request[eventspb.ListEventsRequest]) (*connect.Response[eventspb.ListEventsResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	resp, err := queryevents.ListEvents(ctx, sys, req.Msg)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(resp), nil
}

func (s *Server) GetEvent(ctx context.Context, req *connect.Request[eventspb.GetEventRequest]) (*connect.Response[eventspb.GetEventResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	resp, err := queryevents.GetEvent(ctx, sys, req.Msg)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(resp), nil
}

func (s *Server) GetEventPayload(ctx context.Context, req *connect.Request[eventspb.GetEventPayloadRequest]) (*connect.Response[eventspb.GetEventPayloadResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	resp, err := queryevents.GetEventPayload(ctx, sys, req.Msg)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(resp), nil
}
