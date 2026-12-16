package database

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/everstacklabs/everstack/internal/sandbox/dbwire"
)

const (
	maxClients   = 8
	setupTimeout = 30 * time.Second
	idleTimeout  = 15 * time.Minute
)

type proxy struct {
	api      *client
	target   service
	password string
}

func (p proxy) serve(ctx context.Context, ln net.Listener, diagnostics io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	var clients sync.WaitGroup
	defer func() {
		stop()
		cancel()
		ln.Close()
		clients.Wait()
	}()

	slots := make(chan struct{}, maxClients)
	var report sync.Once
	for {
		local, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return errors.New("the local database listener stopped unexpectedly")
		}
		select {
		case slots <- struct{}{}:
			clients.Add(1)
			go func() {
				defer clients.Done()
				defer func() { <-slots }()
				if err := p.session(ctx, local); err != nil && ctx.Err() == nil && diagnostics != nil {
					// A reconnecting desktop client should not flood stderr.
					report.Do(func() { fmt.Fprintln(diagnostics, err) })
				}
			}()
		default:
			local.Close()
		}
	}
}

func (p proxy) session(ctx context.Context, local net.Conn) error {
	defer local.Close()
	setup, finishSetup := context.WithTimeout(ctx, setupTimeout)
	defer finishSetup()

	// Local probes, malformed clients and bad passwords must never open a
	// remote socket or cause any authenticated request to the instance.
	finish, err := dbwire.Accept(setup, p.target.Kind, local, p.password)
	if err != nil {
		return nil
	}
	ws, welcome, err := p.api.dial(setup, p.target)
	if err != nil {
		return err
	}
	remote := websocket.NetConn(ctx, ws, websocket.MessageBinary)
	ws.SetReadLimit(1 << 20) // NetConn disables the initial welcome limit. Match the gateway.
	defer remote.Close()
	defer ws.CloseNow() // interrupt pending I/O without waiting for a close handshake
	if err := finish(welcome, remote); err != nil {
		return errTunnel
	}
	finishSetup()
	relay(ctx, local, remote, idleTimeout)
	return nil
}

// Reset a shared idle timer after progress in either direction, including
// one-way streams such as Redis subscriptions and large query results.
type activityWriter struct {
	io.Writer
	timer *time.Timer
	idle  time.Duration
}

func (w activityWriter) Write(b []byte) (int, error) {
	n, err := w.Writer.Write(b)
	if n > 0 {
		w.timer.Reset(w.idle)
	}
	return n, err
}

func relay(ctx context.Context, local, remote net.Conn, idle time.Duration) {
	closeBoth := func() {
		// Deadlines unblock both copy loops even when the peer has stopped
		// reading. The owner closes the connections after both have exited.
		now := time.Now()
		local.SetDeadline(now)
		remote.SetDeadline(now)
	}
	stop := context.AfterFunc(ctx, closeBoth)
	defer stop()
	timer := time.AfterFunc(idle, closeBoth)
	defer timer.Stop()

	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(activityWriter{remote, timer, idle}, local)
		closeBoth()
		close(done)
	}()
	_, _ = io.Copy(activityWriter{local, timer, idle}, remote)
	closeBoth()
	<-done
}
