package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/firecracker"
	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type testPortForwardServer struct {
	fcpb.UnimplementedFirecrackerAgentServer
	open func(context.Context, string, int) (net.Conn, error)
}

func (s testPortForwardServer) PortForward(stream fcpb.FirecrackerAgent_PortForwardServer) error {
	return servePortForward(stream, s.open)
}

func startTestPortForward(t *testing.T, open func(context.Context, string, int) (net.Conn, error)) (context.Context, fcpb.FirecrackerAgentClient) {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	ready := &readiness{}
	ready.Set(true)
	srv := grpc.NewServer(serverInterceptors(newAuthenticator(authConfig{token: "runner-token"}), ready)...)
	fcpb.RegisterFirecrackerAgentServer(srv, testPortForwardServer{open: open})
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	client, err := grpc.NewClient("passthrough:///firecracker-agent",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx, fcpb.NewFirecrackerAgentClient(client)
}

func sendTestPortInit(t *testing.T, stream fcpb.FirecrackerAgent_PortForwardClient) {
	t.Helper()
	err := stream.Send(&fcpb.PortForwardClientMessage{
		Msg: &fcpb.PortForwardClientMessage_Init{Init: &fcpb.PortForwardInit{SandboxId: "vm", Port: 3000}},
	})
	if err != nil && err != io.EOF {
		t.Fatal(err)
	}
}

func TestPortForwardRoundTrip(t *testing.T) {
	ctx, client := startTestPortForward(t, func(_ context.Context, id string, port int) (net.Conn, error) {
		if id != "vm" || port != 3000 {
			t.Errorf("opened %s:%d, want vm:3000", id, port)
		}
		relay, app := net.Pipe()
		go func() {
			defer app.Close()
			p := make([]byte, sandbox.PortForwardMaxFrameSize)
			if _, err := io.ReadFull(app, p); err == nil {
				_, _ = app.Write(p)
			}
		}()
		return relay, nil
	})
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer runner-token")
	stream, err := client.PortForward(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sendTestPortInit(t, stream)
	ready, err := stream.Recv()
	if err != nil || ready.GetReady() == nil {
		t.Fatalf("ready = %v, %v", ready, err)
	}
	want := bytes.Repeat([]byte{0, 255}, sandbox.PortForwardMaxFrameSize/2)
	if err := stream.Send(&fcpb.PortForwardClientMessage{
		Msg: &fcpb.PortForwardClientMessage_Data{Data: &fcpb.PortForwardData{Data: want}},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := stream.Recv()
	if err != nil || !bytes.Equal(got.GetData().GetData(), want) {
		t.Fatalf("incorrect round-trip frame: %d bytes, %v", len(got.GetData().GetData()), err)
	}
	closed, err := stream.Recv()
	if err != nil || closed.GetClose() == nil || closed.GetClose().GetError() != "" {
		t.Fatalf("close = %v, %v", closed, err)
	}
}

func TestPortForwardPreReadyStatus(t *testing.T) {
	for _, tc := range []struct {
		name string
		auth bool
		err  error
		code codes.Code
	}{
		{"missing bearer", false, nil, codes.Unauthenticated},
		{"old guest", true, firecracker.ErrPortForwardOldGuest, codes.Unimplemented},
		{"no guest IP", true, firecracker.ErrPortForwardNoGuestIP, codes.FailedPrecondition},
		{"nothing listening", true, &sandbox.PortNotListeningError{Port: 3000}, codes.Unavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, client := startTestPortForward(t, func(context.Context, string, int) (net.Conn, error) {
				if !tc.auth {
					t.Error("unauthenticated request reached the backend")
				}
				return nil, tc.err
			})
			if tc.auth {
				ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer runner-token")
			}
			stream, err := client.PortForward(ctx)
			if err != nil {
				t.Fatal(err)
			}
			sendTestPortInit(t, stream)
			msg, err := stream.Recv()
			if msg != nil || status.Code(err) != tc.code {
				t.Fatalf("received %v, %v, want %s", msg, err, tc.code)
			}
			if tc.code == codes.Unavailable {
				st := status.Convert(err)
				details := st.Details()
				if st.Message() != "nothing listening on port 3000" || len(details) != 1 {
					t.Fatalf("unavailable status = %v", st)
				}
				if info, ok := details[0].(*errdetails.ErrorInfo); !ok || info.Reason != sandbox.PortNotListeningReason {
					t.Fatalf("details = %v", details)
				}
			}
		})
	}
}
