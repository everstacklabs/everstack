package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/lib/access"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"google.golang.org/protobuf/types/known/emptypb"
)

type permissionStream struct {
	traceContextTestStream
	proc string
}

func (s *permissionStream) Spec() connect.Spec { return connect.Spec{Procedure: s.proc} }

func TestProcedureChecksApplyToUnaryAndStreams(t *testing.T) {
	i := NewAPIKeyInterceptorWithPolicy(false, nil)
	base := contextkeys.WithTenantAuthenticated(contextkeys.WithTenantID(contextkeys.WithUserID(context.Background(), "user"), "instance"))
	d := entryaccess.Decision{Mode: entryaccess.Enforce, Known: true, Allowed: true, UserID: "user", InstanceID: "instance", Perms: access.Set{"models.view": {}}}
	ctx := entryaccess.WithDecision(base, d)
	for _, tc := range []struct {
		proc    string
		allowed bool
	}{
		{"/everstack.gateway.v1.GatewayService/ListModels", true},
		{"/everstack.gateway.v1.GatewayService/ChatCompletion", false},
		{"/everstack.new.v1.Service/NewMethod", false},
	} {
		t.Run(tc.proc, func(t *testing.T) {
			called := false
			handler := connect.NewUnaryHandler(tc.proc, func(context.Context, *connect.Request[emptypb.Empty]) (*connect.Response[emptypb.Empty], error) {
				called = true
				return connect.NewResponse(&emptypb.Empty{}), nil
			}, connect.WithInterceptors(i))
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r.WithContext(ctx)) }))
			defer server.Close()
			client := connect.NewClient[emptypb.Empty, emptypb.Empty](server.Client(), server.URL+tc.proc)
			_, err := client.CallUnary(context.Background(), connect.NewRequest(&emptypb.Empty{}))
			if called != tc.allowed || (err == nil) != tc.allowed || (err != nil && connect.CodeOf(err) != connect.CodePermissionDenied) {
				t.Fatalf("unary called=%t error=%v", called, err)
			}
			for _, wrap := range []func(connect.StreamingHandlerFunc) connect.StreamingHandlerFunc{i.WrapStreaming, i.WrapStreamingHandler} {
				called = false
				err := wrap(func(context.Context, connect.StreamingHandlerConn) error { called = true; return nil })(ctx, &permissionStream{proc: tc.proc})
				if called != tc.allowed || (err == nil) != tc.allowed || (err != nil && connect.CodeOf(err) != connect.CodePermissionDenied) {
					t.Fatalf("stream called=%t error=%v", called, err)
				}
			}
		})
	}
}
