package servicelink

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
)

func pair(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()
	a, err := net.DialTimeout("tcp4", l.Addr().String(), time.Second)
	require.NoError(t, err)
	b, err := l.Accept()
	require.NoError(t, err)
	t.Cleanup(func() { a.Close(); b.Close() })
	return a, b
}

var identity = Identity{Tenant: "one", Label: "app", Version: "v", Release: "0b510176-67e8-4537-9f30-120b6c44a340", Sandbox: "vm", Incarnation: "i", Run: "r", BackendTenant: "tenant", OwnerRun: "b"}

func TestLinkBothEnginesAndRevocation(t *testing.T) {
	a, b := pair(t)
	g, raw, err := New(identity, Engines{true, true})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	type address struct{ port, addr string }
	addresses := make(chan address, 2)
	go serveGuest(b, identity.Release, raw, func(network, addr string) (net.Listener, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil || network != "tcp4" || host != Loopback(identity.Release) || host == "127.0.0.1" || !net.ParseIP(host).IsLoopback() {
			return nil, errLink
		}
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err == nil {
			addresses <- address{port, l.Addr().String()}
		}
		return l, err
	})
	ready := make(chan struct{})
	stopped := make(chan error, 1)
	closed := make(chan struct{}, 2)
	go func() {
		stopped <- g.Serve(ctx, a, func(_ context.Context, kind string) (net.Conn, error) {
			db, remote := net.Pipe()
			go func() {
				defer remote.Close()
				defer func() { closed <- struct{}{} }()
				_, _ = io.WriteString(remote, kind)
				_, _ = io.Copy(remote, remote)
			}()
			return db, nil
		}, func() error {
			select {
			case <-ready:
			default:
				close(ready)
			}
			return nil
		})
	}()
	select {
	case <-ready:
	case err := <-stopped:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var streams []net.Conn
	for range 2 {
		p := <-addresses
		client, err := net.DialTimeout("tcp4", p.addr, time.Second)
		require.NoError(t, err)
		defer client.Close()
		client.SetDeadline(time.Now().Add(3 * time.Second))
		kind := map[string]string{"5432": Postgres, "6379": Redis}[p.port]
		_, err = io.WriteString(client, "-ping")
		require.NoError(t, err)
		buffer := make([]byte, len(kind+"-ping"))
		_, err = io.ReadFull(client, buffer)
		require.NoError(t, err)
		require.Equal(t, kind+"-ping", string(buffer))
		streams = append(streams, client)
	}
	cancel()
	for _, stream := range streams {
		select {
		case <-closed:
		case <-time.After(time.Second):
			t.Fatal("database socket outlived grant")
		}
		_, err = stream.Read(make([]byte, 1))
		require.Error(t, err)
		require.False(t, errors.Is(err, context.DeadlineExceeded))
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("gateway did not stop")
	}
}

func TestRejectUnknownEngineMetadataAndShell(t *testing.T) {
	a, b := pair(t)
	g, raw, err := New(identity, Engines{Redis: true})
	require.NoError(t, err)
	var guest guestConfig
	require.NoError(t, json.Unmarshal(raw, &guest))
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	var calls atomic.Int32
	go g.Serve(ctx, a, func(context.Context, string) (net.Conn, error) { calls.Add(1); return nil, errLink }, func() error { return nil })
	// A guest that has the legitimate guest key still cannot pick a new
	// engine, carry destination metadata, open a shell or request forwards.
	server := testServer(t, b, guest)
	defer server.Close()
	for _, request := range []struct {
		name string
		data []byte
	}{
		{Postgres, nil}, {Redis, []byte("other")}, {"session", nil}, {"direct-tcpip", nil},
	} {
		_, _, err = server.OpenChannel(request.name, request.data)
		require.Error(t, err)
	}
	ok, _, err := server.SendRequest("tcpip-forward", true, nil)
	require.NoError(t, err)
	require.False(t, ok)
	require.Zero(t, calls.Load())
}

func testServer(t *testing.T, b net.Conn, c guestConfig) ssh.Conn {
	t.Helper()
	conf := &ssh.ServerConfig{NoClientAuth: true}
	key, err := ssh.NewSignerFromKey(ed25519.NewKeyFromSeed(c.GuestSeed))
	require.NoError(t, err)
	conf.AddHostKey(key)
	session, channels, requests, err := ssh.NewServerConn(b, conf)
	require.NoError(t, err)
	go func() {
		for ch := range channels {
			reject(ch)
		}
	}()
	go func() {
		for r := range requests {
			_ = r.Reply(r.Type == readyRequest, nil)
		}
	}()
	return session
}

func TestReleaseKeysAreEphemeralAndPinned(t *testing.T) {
	for _, change := range []string{"guest", "gateway", "release", "bind"} {
		t.Run(change, func(t *testing.T) {
			a, b := pair(t)
			g, raw, err := New(identity, Engines{Redis: true})
			require.NoError(t, err)
			_, other, err := New(identity, Engines{Redis: true})
			require.NoError(t, err)
			require.NotEqual(t, raw, other)
			var cfg guestConfig
			require.NoError(t, json.Unmarshal(raw, &cfg))
			switch change {
			case "guest":
				cfg.GuestSeed[0] ^= 1
			case "gateway":
				cfg.GatewayPublic[0] ^= 1
			case "release":
				cfg.Release = "another"
			}
			raw, err = json.Marshal(cfg)
			require.NoError(t, err)
			go serveGuest(b, identity.Release, raw, func(string, string) (net.Listener, error) {
				if change != "bind" {
					t.Error("opened listener before verification")
				}
				return nil, errLink
			})
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			err = g.Serve(ctx, a, nil, func() error { t.Error("incorrectly ready"); return nil })
			require.Error(t, err)
			require.NoError(t, ctx.Err())
		})
	}
}
