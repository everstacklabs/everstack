package dbwire

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	localPass  = "ephemeral-client-token"
	serverPass = "managed-database-token"
)

// A synchronous transcript lets us put multiple packets in a single read
// and assert exactly which bytes remain for each raw copy direction.
type transcript struct {
	net.Conn
	in, out bytes.Buffer
	address net.Addr
	onWrite func([]byte)
	limits  []time.Time
	closed  bool
}

func stream(input []byte) *transcript {
	c := &transcript{address: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}}
	c.in.Write(input)
	return c
}

func (c *transcript) LocalAddr() net.Addr  { return &net.TCPAddr{IP: net.IPv6loopback} }
func (c *transcript) RemoteAddr() net.Addr { return c.address }
func (c *transcript) Close() error         { c.closed = true; return nil }
func (c *transcript) SetDeadline(d time.Time) error {
	c.limits = append(c.limits, d)
	return nil
}
func (c *transcript) Read(b []byte) (int, error) { return c.in.Read(b) }
func (c *transcript) Write(b []byte) (int, error) {
	if c.onWrite != nil {
		c.onWrite(b)
	}
	return c.out.Write(b)
}

func (c *transcript) check(t *testing.T) {
	t.Helper()
	require.False(t, c.closed)
	require.GreaterOrEqual(t, len(c.limits), 2)
	require.False(t, c.limits[0].IsZero())
	require.Zero(t, c.limits[len(c.limits)-1])
}

func TestRejectInvalidInputsBeforeIO(t *testing.T) {
	for _, tt := range []struct{ kind, pass string }{
		{"", localPass}, {"mysql", localPass}, {"redis", ""}, {"postgres", "bad\x00token"},
		{"postgres", strings.Repeat("p", maxPassword+1)},
	} {
		c := stream([]byte("untouched"))
		welcome, err := Open(t.Context(), tt.kind, c, tt.pass)
		require.ErrorIs(t, err, errHandshake)
		require.Nil(t, welcome)
		finish, err := Accept(t.Context(), tt.kind, c, tt.pass)
		require.ErrorIs(t, err, errHandshake)
		require.Nil(t, finish)
		require.Equal(t, "untouched", c.in.String())
		require.Zero(t, c.out.Len())
		require.False(t, c.closed)
	}

	for _, addr := range []net.Addr{nil, &net.TCPAddr{IP: net.ParseIP("192.0.2.1")}, &net.TCPAddr{IP: net.IPv6zero}} {
		client := stream(redisCommand("AUTH", "app", localPass))
		client.address = addr
		finish, err := Accept(t.Context(), "redis", client, localPass)
		require.ErrorIs(t, err, errHandshake)
		require.Nil(t, finish)
		require.NotZero(t, client.in.Len())
	}
}

func TestCancellationInterruptsBlockedIOAndLeavesConnectionOpen(t *testing.T) {
	for _, phase := range []string{"accept", "open", "finish-client", "finish-remote"} {
		t.Run(phase, func(t *testing.T) {
			c, peer := net.Pipe()
			defer c.Close()
			defer peer.Close()
			require.NoError(t, peer.SetDeadline(time.Now().Add(3*time.Second)))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			switch phase {
			case "accept":
				go func() {
					_, err := Accept(ctx, "redis", c, localPass)
					done <- err
				}()
				_, err := peer.Write([]byte("*"))
				require.NoError(t, err) // accept is now waiting for the array length
			case "open":
				go func() {
					_, err := Open(ctx, "redis", c, serverPass)
					done <- err
				}()
				_, err := io.ReadFull(peer, make([]byte, 1))
				require.NoError(t, err) // AUTH write is still pending
			case "finish-client":
				go func() {
					finish, err := Accept(ctx, "redis", c, localPass)
					if err == nil {
						err = finish([]byte(redisOK), nil)
					}
					done <- err
				}()
				_, err := peer.Write(redisCommand("AUTH", "app", localPass))
				require.NoError(t, err)
				_, err = io.ReadFull(peer, make([]byte, 1))
				require.NoError(t, err)
			case "finish-remote":
				client := stream(redisCommand("HELLO", "3", "AUTH", "app", localPass))
				finish, err := Accept(ctx, "redis", client, localPass)
				require.NoError(t, err)
				go func() { done <- finish([]byte(redisOK), c) }()
				_, err = io.ReadFull(peer, make([]byte, 1))
				require.NoError(t, err)
			}
			cancel()
			select {
			case err := <-done:
				require.ErrorIs(t, err, context.Canceled)
			case <-time.After(time.Second):
				t.Fatal("cancellation did not interrupt handshake")
			}
			require.NoError(t, peer.SetDeadline(time.Now().Add(time.Second)))
			go func() { _, _ = peer.Write([]byte("x")) }()
			var raw [1]byte
			_, err := io.ReadFull(c, raw[:])
			require.NoError(t, err)
			require.Equal(t, byte('x'), raw[0])
		})
	}
}

func TestCanceledContextDoesNotStartHandshake(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c := stream([]byte("untouched"))
	_, err := Open(ctx, "postgres", c, serverPass)
	require.ErrorIs(t, err, context.Canceled)
	_, err = Accept(ctx, "redis", c, localPass)
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, c.limits)
	require.Zero(t, c.out.Len())
	require.Equal(t, "untouched", c.in.String())
}

func TestHandshakeDeadlineAndSanitizedTransportError(t *testing.T) {
	c, peer := net.Pipe()
	defer c.Close()
	defer peer.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	_, err := Accept(ctx, "postgres", c, localPass)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	welcome, err := Open(t.Context(), "redis", failingConn{stream(nil)}, serverPass)
	require.Nil(t, welcome)
	require.Equal(t, errHandshake, err)
}

type failingConn struct{ *transcript }

func (c failingConn) Write([]byte) (int, error) {
	return 0, errors.New("private-db.cluster.local:6379 " + serverPass)
}
