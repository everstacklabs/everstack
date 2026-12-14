package main

import (
	"crypto/tls"
	"crypto/x509"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

func TestReleaseRequiresMutualTLS(t *testing.T) {
	for _, auth := range []credentials.AuthInfo{nil, credentials.TLSInfo{State: tls.ConnectionState{HandshakeComplete: true, PeerCertificates: []*x509.Certificate{{}}}}} {
		ctx := peer.NewContext(t.Context(), &peer.Peer{AuthInfo: auth})
		if _, err := new(AgentServer).InstallReleaseEnvironment(ctx, nil); status.Code(err) != codes.PermissionDenied {
			t.Fatal("unverified peer accepted")
		}
	}
	ctx := peer.NewContext(t.Context(), &peer.Peer{AuthInfo: credentials.TLSInfo{State: tls.ConnectionState{HandshakeComplete: true, VerifiedChains: [][]*x509.Certificate{{{}}}}}})
	if !verifiedReleasePeer(ctx) {
		t.Fatal("verified peer rejected")
	}
}
