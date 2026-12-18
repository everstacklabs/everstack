package v1

import (
	"connectrpc.com/connect"
	"context"
	"errors"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1/gatewayconnect"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/onboarding/onboardingtest"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
)

func TestOnboardingSuccessfulModelCalls(t *testing.T) {
	for _, tc := range []struct {
		name, client, key, want      string
		session, fail, stream, embed bool
	}{
		{name: "console", client: "console", key: "key", want: "r1"},
		{name: "session", session: true, want: "r1"},
		{name: "user code", key: "key", want: "r2"},
		{name: "stream", key: "key", want: "r2", stream: true},
		{name: "embeddings", key: "key", want: "r2", embed: true},
		{name: "failed chat", key: "key", fail: true},
		{name: "failed stream", key: "key", fail: true, stream: true},
		{name: "failed embeddings", key: "key", fail: true, embed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := onboardingtest.Install(t)
			provider := &routeModel{name: "provider", model: "model"}
			if tc.fail {
				provider.fail = errors.New("provider failed")
			}
			s := routeServer(t, validator.FallbackConfig{}, provider)
			ctx := contextkeys.WithAPIKeyID(contextkeys.WithTenantID(context.Background(), "tenant"), tc.key)
			ctx = contextkeys.WithConsoleClient(ctx, tc.client)
			if tc.session {
				ctx = contextkeys.WithOnboardingSession(ctx)
			}
			var err error
			if tc.embed {
				err = processEmbeddings(ctx, s, &pb.EmbeddingsRequest{Model: "model", Input: "hello"}, func(*pb.EmbeddingsResponse) error { return nil })
			} else {
				err = processChatCompletion(ctx, s, chatReq("model", tc.stream), func(*pb.ChatCompletionResponse) error { return nil })
			}
			if (err != nil) != tc.fail {
				t.Fatalf("model error: %v", err)
			}
			if tc.want != "" {
				recorder.Want(t, "tenant", tc.want)
			}
			recorder.None(t)
		})
	}
}

// Exercise real Connect framing without binding a localhost listener.
type onboardingHTTPClient struct{ handler http.Handler }

func (c onboardingHTTPClient) Do(req *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	c.handler.ServeHTTP(w, req)
	return w.Result(), nil
}

func TestOnboardingConnectModelResponses(t *testing.T) {
	for _, method := range []string{"chat", "responses", "embeddings"} {
		t.Run(method, func(t *testing.T) {
			recorder := onboardingtest.Install(t)
			s := routeServer(t, validator.FallbackConfig{}, &routeModel{name: "provider", model: "model"})
			_, handler := s.RegisterConnectServer()
			client := gatewayconnect.NewGatewayServiceClient(onboardingHTTPClient{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ctx := contextkeys.WithAPIKeyID(contextkeys.WithTenantID(r.Context(), "tenant"), "key")
				handler.ServeHTTP(w, r.WithContext(ctx))
			})}, "http://gateway.test")
			switch method {
			case "chat":
				req := connect.NewRequest(chatReq("model", false))
				req.Header().Set("x-everstack-client", "console")
				stream, err := client.ChatCompletion(context.Background(), req)
				if err != nil {
					t.Fatal(err)
				}
				for stream.Receive() {
				}
				if err := stream.Err(); err != nil {
					t.Fatal(err)
				}
				stream.Close()
			case "responses":
				req := connect.NewRequest(&pb.CreateResponseRequest{Model: "model", Input: []*pb.ResponseInput{{Type: "message", Role: pb.Role_ROLE_USER, Content: []*pb.ContentPart{{Type: "text", Data: &pb.ContentPart_Text{Text: "hello"}}}}}})
				req.Header().Set("x-everstack-client", "console")
				stream, err := client.CreateResponse(context.Background(), req)
				if err != nil {
					t.Fatal(err)
				}
				for stream.Receive() {
				}
				if err := stream.Err(); err != nil {
					t.Fatal(err)
				}
				stream.Close()
			case "embeddings":
				req := connect.NewRequest(&pb.EmbeddingsRequest{Model: "model", Input: "hello"})
				req.Header().Set("x-everstack-client", "console")
				stream, err := client.Embeddings(context.Background(), req)
				if err != nil {
					t.Fatal(err)
				}
				for stream.Receive() {
				}
				if err := stream.Err(); err != nil {
					t.Fatal(err)
				}
				stream.Close()
			}
			recorder.Want(t, "tenant", "r1")
			recorder.None(t)
		})
	}
}
