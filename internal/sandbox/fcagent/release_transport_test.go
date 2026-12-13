package fcagent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// Exercise the real remote client, including TLS verification, routing,
// stream initialization and framing. The test runner has no VM or cluster.
type releaseRunner struct {
	fcpb.UnimplementedFirecrackerAgentServer
	target       *fcpb.ReleaseTarget
	disconnected chan struct{}
}

func (r *releaseRunner) authorized(ctx context.Context, target *fcpb.ReleaseTarget) bool {
	p, ok := peer.FromContext(ctx)
	if !ok {
		return false
	}
	info, ok := p.AuthInfo.(credentials.TLSInfo)
	token := metadata.ValueFromIncomingContext(ctx, "authorization")
	return ok && len(info.State.VerifiedChains) > 0 && len(token) == 1 && token[0] == "Bearer test-runner" && proto.Equal(target, r.target)
}

func (r *releaseRunner) InstallReleaseEnvironment(ctx context.Context, req *fcpb.InstallReleaseEnvironmentRequest) (*fcpb.Empty, error) {
	if !r.authorized(ctx, req.Target) || string(req.Environment) != "APP_ENV=example\n" {
		return nil, status.Error(codes.FailedPrecondition, "incorrect target or environment")
	}
	return &fcpb.Empty{}, nil
}

func (r *releaseRunner) ReleaseLink(stream fcpb.FirecrackerAgent_ReleaseLinkServer) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	init := first.GetRelease()
	if !r.authorized(stream.Context(), init.GetTarget()) || string(init.GetGuestConfig()) != "guest settings" {
		return status.Error(codes.FailedPrecondition, "incorrect target or configuration")
	}
	defer close(r.disconnected)
	if err := stream.Send(forwardReady()); err != nil {
		return err
	}
	for {
		msg, err := stream.Recv()
		if err != nil {
			return err
		}
		if n := len(msg.GetData().GetData()); n == 0 || n > sandbox.PortForwardMaxFrameSize {
			return status.Error(codes.InvalidArgument, "bad release link frame")
		}
		if err := stream.Send(&fcpb.PortForwardServerMessage{Msg: &fcpb.PortForwardServerMessage_Data{Data: msg.GetData()}}); err != nil {
			return err
		}
	}
}

// Pin the two freshly generated certificates directly as trust roots.
func releaseTestCert(t *testing.T, name string, usage x509.ExtKeyUsage) (string, string) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage},
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	require.NoError(t, err)
	priv, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	dir := t.TempDir()
	crtPath, keyPath := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	require.NoError(t, os.WriteFile(crtPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600))
	require.NoError(t, os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: priv}), 0600))
	return crtPath, keyPath
}

func TestReleaseTransportOverMutualTLS(t *testing.T) {
	for _, suffix := range []string{"CLIENT_CERT", "CLIENT_KEY", "SERVER_CA", "SERVER_NAME"} {
		t.Setenv("EVS_SANDBOX_FIRECRACKER_AGENT_TLS_"+suffix, "")
	}
	clientCert, clientKey := releaseTestCert(t, "gateway.test", x509.ExtKeyUsageClientAuth)
	serverCert, serverKey := releaseTestCert(t, "runner.test", x509.ExtKeyUsageServerAuth)
	pair, err := tls.LoadX509KeyPair(serverCert, serverKey)
	require.NoError(t, err)
	trusted, err := os.ReadFile(clientCert)
	require.NoError(t, err)
	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(trusted))
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	s := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{
		MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert,
	})))
	target := sandbox.ReleaseTarget{
		SandboxID: "sbx-test", TenantID: "tenant", OwnerRunID: "boot",
		ReleaseID: "792b8a1b-abc5-4529-9407-954b649c2ef2",
	}
	runner := &releaseRunner{
		target: &fcpb.ReleaseTarget{
			SandboxId: target.SandboxID, TenantId: target.TenantID,
			OwnerRunId: target.OwnerRunID, ReleaseId: target.ReleaseID,
		},
		disconnected: make(chan struct{}),
	}
	fcpb.RegisterFirecrackerAgentServer(s, runner)
	go s.Serve(listener)
	defer s.Stop()

	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	env, config := []byte("APP_ENV=example\n"), []byte("guest settings")
	// No plaintext fallback, even before attempting discovery.
	var plain FCAgentBackend
	require.ErrorIs(t, plain.InstallReleaseEnvironment(ctx, target, env), sandbox.ErrReleaseTarget)
	_, err = plain.DialReleaseLink(ctx, target, config)
	require.ErrorIs(t, err, sandbox.ErrReleaseTarget)

	b, err := New(Config{Service: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, AuthToken: "test-runner",
		TLS: TLSConfig{ClientCert: clientCert, ClientKey: clientKey, ServerCA: serverCert, ServerName: "runner.test"}})
	require.NoError(t, err)
	defer b.discovery.Stop()
	defer b.healthCache.Stop()
	b.SeedRoute(target.SandboxID, listener.Addr().String())
	stale := target
	stale.OwnerRunID = "previous-boot"
	require.ErrorIs(t, b.InstallReleaseEnvironment(ctx, stale, env), sandbox.ErrReleaseTarget)
	_, err = b.DialReleaseLink(ctx, stale, config)
	require.Error(t, err)
	require.NoError(t, b.InstallReleaseEnvironment(ctx, target, env))
	conn, err := b.DialReleaseLink(ctx, target, config)
	require.NoError(t, err)
	defer conn.Close()
	want := bytes.Repeat([]byte("release"), 12000)
	n, err := conn.Write(want)
	require.NoError(t, err)
	require.Equal(t, len(want), n)
	got := make([]byte, len(want))
	_, err = io.ReadFull(conn, got)
	require.NoError(t, err)
	require.True(t, bytes.Equal(want, got))
	require.NoError(t, conn.Close())
	select {
	case <-runner.disconnected:
	case <-ctx.Done():
		t.Fatal("runner did not observe release link cancellation")
	}
}
