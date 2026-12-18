// Package dbwire handles only the authentication phase of a local database
// bridge. It never dials, closes, or retains ownership of a connection.
package dbwire

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"net"
	"strings"
	"time"
)

// MaxWelcomeSize bounds the gateway's first binary WebSocket message.
const MaxWelcomeSize = 32 << 10

const maxPassword = 1024

var errHandshake = errors.New("database handshake failed")

// Open authenticates one fresh, already authorized connection to the managed
// database. Send welcome as one binary message before copying the raw stream.
func Open(ctx context.Context, kind string, upstream net.Conn, password string) ([]byte, error) {
	if !validPassword(password) {
		return nil, errHandshake
	}
	var welcome []byte
	err := handshake(ctx, upstream, func() error {
		var err error
		switch kind {
		case "postgres":
			welcome, err = openPostgres(upstream, password)
		case "redis":
			welcome, err = openRedis(upstream, password)
		default:
			return errHandshake
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return welcome, nil
}

// Accept authenticates one loopback client using the CLI's random process
// password. Open the tunnel only on success. Call finish once with its first
// binary message and the tunnel stream before starting either copy direction.
// Keep ctx alive through finish. Neither step consumes pipelined commands.
func Accept(ctx context.Context, kind string, client net.Conn, localPassword string) (func([]byte, net.Conn) error, error) {
	if client == nil || !local(client.LocalAddr()) || !local(client.RemoteAddr()) || !validPassword(localPassword) {
		return nil, errHandshake
	}
	var hello []byte
	err := handshake(ctx, client, func() error {
		switch kind {
		case "postgres":
			return acceptPostgres(client, localPassword)
		case "redis":
			var err error
			hello, err = acceptRedis(client, localPassword)
			return err
		default:
			return errHandshake
		}
	})
	if err != nil {
		return nil, err
	}
	return func(welcome []byte, remote net.Conn) error {
		if len(welcome) == 0 || len(welcome) > MaxWelcomeSize {
			return errHandshake
		}
		if kind == "postgres" {
			clean, err := postgresWelcome(bytes.NewReader(welcome))
			if err != nil || !bytes.Equal(clean, welcome) {
				return errHandshake
			}
		} else if string(welcome) != redisOK {
			return errHandshake
		}
		if hello != nil {
			// The real server's HELLO reply replaces AUTH's +OK. The raw
			// relay delivers it, including the protocol switch for RESP3.
			return handshake(ctx, remote, func() error { return write(remote, hello) })
		}
		return handshake(ctx, client, func() error { return write(client, welcome) })
	}, nil
}

func local(a net.Addr) bool {
	if tcp, ok := a.(*net.TCPAddr); ok {
		return tcp.IP.IsLoopback()
	}
	return a != nil && a.Network() == "pipe" // in-process net.Pipe
}

func validPassword(s string) bool {
	return len(s) > 0 && len(s) <= maxPassword && !strings.ContainsRune(s, 0)
}

func matches(got []byte, password string) bool {
	return subtle.ConstantTimeCompare(got, []byte(password)) == 1
}

// Bound both reads and writes, even with a background context. Join a racing
// cancellation before resetting the deadline for the caller's raw copies.
// Never propagate transport or protocol errors containing addresses or data.
func handshake(ctx context.Context, c net.Conn, run func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline := time.Now().Add(10 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if c == nil || c.SetDeadline(deadline) != nil {
		return errHandshake
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = c.SetDeadline(time.Now())
		close(done)
	})
	err := run()
	if !stop() {
		<-done
	}
	reset := c.SetDeadline(time.Time{})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	if err != nil || reset != nil {
		return errHandshake
	}
	return nil
}

func write(w io.Writer, data []byte) error {
	if n, err := w.Write(data); err != nil || n != len(data) {
		return errHandshake
	}
	return nil
}
