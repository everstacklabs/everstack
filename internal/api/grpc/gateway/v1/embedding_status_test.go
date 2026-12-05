package v1

import (
	"context"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/providers/google/geminiwire"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1/gatewayconnect"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type embeddingErrorStream struct {
	pb.GatewayService_EmbeddingsServer
}

func (embeddingErrorStream) Context() context.Context { return context.Background() }

func TestEmbeddingProviderStatusAcrossTransports(t *testing.T) {
	for _, tc := range []struct {
		name        string
		failure     error
		connectCode connect.Code
		grpcCode    codes.Code
	}{
		{"invalid input", gw.NewUpstreamError("provider", 400, []byte("invalid input")), connect.CodeInvalidArgument, codes.InvalidArgument},
		{"configured key", geminiwire.UpstreamError("gemini", 400, []byte(`{"error":{"details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"API_KEY_INVALID"}]}}`)), connect.CodeFailedPrecondition, codes.FailedPrecondition},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &routeModel{name: "provider", model: "m-primary", fail: tc.failure}
			s := routeServer(t, validator.FallbackConfig{}, p)
			req := &pb.EmbeddingsRequest{Model: p.model, Input: "hello"}
			_, h := s.RegisterConnectServer()
			httpServer := httptest.NewServer(h)
			defer httpServer.Close()
			client := gatewayconnect.NewGatewayServiceClient(httpServer.Client(), httpServer.URL)
			stream, err := client.Embeddings(context.Background(), connect.NewRequest(req))
			if err == nil {
				defer stream.Close()
				for stream.Receive() {
					t.Error("unexpected embedding")
				}
				err = stream.Err()
			}
			if connect.CodeOf(err) != tc.connectCode {
				t.Errorf("Connect error = %v, want %v", err, tc.connectCode)
			}
			err = (&GrpcServer{base: s}).Embeddings(req, embeddingErrorStream{})
			if status.Code(err) != tc.grpcCode {
				t.Errorf("gRPC error = %v, want %v", err, tc.grpcCode)
			}
		})
	}
}
