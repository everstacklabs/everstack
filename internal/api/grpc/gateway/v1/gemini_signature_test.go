package v1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/providers/google"
	"github.com/everstacklabs/everstack/internal/providers/vertex_ai"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"golang.org/x/oauth2"
)

// Round-trip two parallel calls through the native decoder, the gateway's
// public message type, and the native encoder. Only the first is signed.
func TestGeminiSignatureReplay(t *testing.T) {
	const first = `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"f","args":{"n":1}},"thoughtSignature":"dGVzdA=="},{"functionCall":{"name":"f","args":{"n":2}}}]},"finishReason":"STOP"}]}`
	for _, provider := range []string{"google", "vertex"} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%v", provider, stream), func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var body struct {
						Contents []struct {
							Parts []struct {
								Signature string                 `json:"thoughtSignature"`
								Call      *struct{ Name string } `json:"functionCall"`
							}
						}
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
						return
					}
					if len(body.Contents) == 1 {
						if strings.Contains(r.URL.Path, "streamGenerateContent") {
							fmt.Fprintf(w, "data: %s\n\n", first)
						} else {
							fmt.Fprint(w, first)
						}
						return
					}
					if len(body.Contents) != 3 {
						t.Errorf("unexpected history length %d", len(body.Contents))
						return
					}
					parts := body.Contents[1].Parts
					if len(parts) != 2 || parts[0].Call == nil || parts[0].Signature != "dGVzdA==" || parts[1].Call == nil || parts[1].Signature != "" {
						t.Errorf("incorrect signature placement on replay: %+v", parts)
					}
					fmt.Fprint(w, `{"candidates":[{"content":{"parts":[{"text":"done"}]},"finishReason":"STOP"}]}`)
				}))
				defer srv.Close()
				var p gw.ChatProvider
				if provider == "google" {
					p = google.NewProvider(google.Config{APIKey: "k", BaseURL: srv.URL})
				} else {
					v, err := vertex_ai.NewProvider(vertex_ai.Config{BaseURL: srv.URL, TokenSource: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "tok"})})
					if err != nil {
						t.Fatal(err)
					}
					p = v
				}
				req := gw.ChatCompletionRequest{Model: "gemini-3-pro", Messages: []gw.Message{gw.NewMessage(gw.RoleUser, gw.Text("call twice"))}}
				var msg gw.Message
				if stream {
					var gate gw.ToolStream
					err := p.ChatStream(context.Background(), req, func(ch gw.ChatResponseChunk) error { _, err := gate.Push(ch); return err })
					if err != nil {
						t.Fatal(err)
					}
					last, err := gate.Commit()
					if err != nil || len(last.Choices) != 1 {
						t.Fatalf("commit err=%v choices=%d", err, len(last.Choices))
					}
					msg = last.Choices[0].Delta
				} else {
					got, err := p.Chat(context.Background(), req)
					if err != nil || len(got.Choices) != 1 {
						t.Fatalf("first response err=%v", err)
					}
					msg = got.Choices[0].Message
				}
				wire := toProtoMessage(msg)
				if len(wire.ToolCalls) != 2 {
					t.Fatalf("calls=%v", wire.ToolCalls)
				}
				history := toGatewayRequest(&pb.ChatCompletionRequest{Messages: []*pb.Message{wire}})
				req.Messages = append(req.Messages, history.Messages...)
				for _, tc := range msg.ToolCalls {
					req.Messages = append(req.Messages, gw.Message{Role: gw.RoleTool, ToolCallID: tc.ID, Content: []gw.ContentPart{gw.Text("ok")}})
				}
				got, err := p.Chat(context.Background(), req)
				if err != nil || len(got.Choices) != 1 || textOf(got.Choices[0].Message) != "done" {
					t.Fatalf("second response=%v err=%v", got, err)
				}
			})
		}
	}
}
