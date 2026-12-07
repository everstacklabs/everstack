package ssh

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// Run the real connection handler, including its accept-time ban check.
func handshakeTestProxy(t *testing.T) (*Proxy, func(*ssh.ClientConfig) error) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	p := NewProxy(ProxyConfig{HostKeySigner: signer, ConnRatePerIP: 100})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return p, func(cfg *ssh.ClientConfig) error {
		t.Helper()
		client, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		server, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		_ = client.SetDeadline(time.Now().Add(3 * time.Second))
		_ = server.SetDeadline(time.Now().Add(3 * time.Second))
		done := make(chan struct{})
		go func() { defer close(done); p.handleConnection(context.Background(), server) }()
		_, _, _, err = ssh.NewClientConn(client, ln.Addr().String(), cfg)
		_ = client.Close()
		select {
		case <-done:
		case <-time.After(4 * time.Second):
			t.Fatal("connection handler did not finish")
		}
		return err
	}
}

func TestHostKeyProbesDoNotBanSharedIP(t *testing.T) {
	p, connect := handshakeTestProxy(t)
	for i := 0; i < maxFailuresPerWindow+1; i++ {
		seen := false
		_ = connect(&ssh.ClientConfig{User: "probe", HostKeyCallback: func(string, net.Addr, ssh.PublicKey) error {
			seen = true
			return context.Canceled // ssh-keyscan leaves after reading the host key.
		}})
		if !seen {
			t.Fatalf("probe %d was reset before receiving the SSH host key", i+1)
		}
	}
	if p.isBanned("127.0.0.1") {
		t.Fatal("host-key probes banned the shared IP without any credential attempt")
	}
}

func TestRejectedCredentialsStillBanSharedIP(t *testing.T) {
	p, connect := handshakeTestProxy(t)
	for i := 0; i < maxFailuresPerWindow; i++ {
		err := connect(&ssh.ClientConfig{User: "sandbox", HostKeyCallback: ssh.InsecureIgnoreHostKey(),
			Auth: []ssh.AuthMethod{ssh.KeyboardInteractive(func(string, string, []string, []bool) ([]string, error) {
				return []string{""}, nil // A submitted empty token is rejected by the real callback.
			})},
		})
		if err == nil {
			t.Fatal("invalid token authenticated")
		}
	}
	if !p.isBanned("127.0.0.1") {
		t.Fatal("rejected credentials no longer trigger a ban")
	}
}

func TestAuthMethodDiscoveryDoesNotBanSharedIP(t *testing.T) {
	p, connect := handshakeTestProxy(t)
	for i := 0; i < maxFailuresPerWindow+1; i++ {
		err := connect(&ssh.ClientConfig{User: "probe", HostKeyCallback: ssh.InsecureIgnoreHostKey()})
		if err == nil {
			t.Fatal("method discovery authenticated without credentials")
		}
	}
	if p.isBanned("127.0.0.1") {
		t.Fatal("method discovery banned the shared IP without a rejected credential")
	}
}
