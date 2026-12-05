package v1

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	tracespb "github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1/tracesconnect"
)

// The feature gate covers creating and changing dashboards, and nothing else:
// reading, unsharing and deleting stay open so losing the feature never
// strands a dashboard. With no database the ungated calls end in Unavailable,
// which proves they got past the gate.
func TestCustomDashboards_GateCoversCreateAndChangeOnly(t *testing.T) {
	var gated []string
	s := CreateServerWithContext(context.Background())
	s.SetDashboardGate(func(_ context.Context, procedure string) error {
		gated = append(gated, procedure)
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("gated"))
	})
	ctx := consoleUser("t1", "alice")
	id := "6f1d3c1e-8a8e-4b52-9a8e-2f0c3c2a1b10"

	call := func(f func() error) connect.Code { return codeOf(f()) }
	update := func(m *tracespb.UpdateCustomDashboardRequest) connect.Code {
		req := connect.NewRequest(m)
		return call(func() error { _, err := s.UpdateCustomDashboard(ctx, req); return err })
	}

	if c := call(func() error {
		_, err := s.CreateCustomDashboard(ctx, connect.NewRequest(&tracespb.CreateCustomDashboardRequest{Name: "x"}))
		return err
	}); c != connect.CodeFailedPrecondition {
		t.Fatalf("create: %s, want gated", c)
	}
	for name, m := range map[string]*tracespb.UpdateCustomDashboardRequest{
		"rename":             {Id: id, Name: proto.String("x")},
		"share":              {Id: id, Shared: proto.Bool(true)},
		"unshare and rename": {Id: id, Shared: proto.Bool(false), Name: proto.String("x")},
	} {
		if c := update(m); c != connect.CodeFailedPrecondition {
			t.Fatalf("update %s: %s, want gated", name, c)
		}
	}
	if c := update(&tracespb.UpdateCustomDashboardRequest{Id: id, Shared: proto.Bool(false)}); c != connect.CodeUnavailable {
		t.Fatalf("unshare only: %s, want it past the gate", c)
	}
	for name, f := range map[string]func() error{
		"list": func() error {
			_, err := s.ListCustomDashboards(ctx, connect.NewRequest(&tracespb.ListCustomDashboardsRequest{}))
			return err
		},
		"get": func() error {
			_, err := s.GetCustomDashboard(ctx, connect.NewRequest(&tracespb.GetCustomDashboardRequest{Id: id}))
			return err
		},
		"delete": func() error {
			_, err := s.DeleteCustomDashboard(ctx, connect.NewRequest(&tracespb.DeleteCustomDashboardRequest{Id: id}))
			return err
		},
	} {
		if c := call(f); c != connect.CodeUnavailable {
			t.Fatalf("%s: %s, want it past the gate", name, c)
		}
	}
	for _, p := range gated {
		if p != "" && p != tracesconnect.ObservabilityServiceCreateCustomDashboardProcedure && p != tracesconnect.ObservabilityServiceUpdateCustomDashboardProcedure {
			t.Fatalf("gate saw procedure %q", p)
		}
	}
}
