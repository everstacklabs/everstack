package servicelink

import (
	"context"
	"net"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/time/rate"
)

// Dial sees only a preselected engine. It must re-check authorization and
// resolve the immutable service ID for this release before opening a socket.
type Dial func(ctx context.Context, engine string) (net.Conn, error)

func (g *Gateway) Serve(ctx context.Context, conn net.Conn, dial Dial, ready func() error) error {
	defer conn.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if conn.SetDeadline(time.Now().Add(handshakeTimeout)) != nil {
		return errLink
	}
	session, channels, requests, err := ssh.NewClientConn(conn, "release", &g.config)
	if err != nil {
		return errLink
	}
	go ssh.DiscardRequests(requests)
	check := func() bool {
		ok, data, err := session.SendRequest(readyRequest, true, nil)
		return ok && len(data) == 0 && err == nil
	}
	if !check() || conn.SetDeadline(time.Time{}) != nil || ready() != nil {
		return errLink
	}
	// A wedged half-open stream must not advertise a healthy listener.
	stopped := make(chan struct{})
	defer func() { cancel(); _ = conn.Close(); <-stopped }()
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			timeout := time.AfterFunc(handshakeTimeout, cancel)
			if !check() || !timeout.Stop() || ready() != nil {
				cancel()
				return
			}
		}
	}()
	limiter := rate.NewLimiter(8, maxStreams)
	open := make(chan struct{}, maxStreams)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ch, ok := <-channels:
			if !ok {
				return errLink
			}
			kind := ch.ChannelType()
			if !limiter.Allow() || !g.engines.has(kind) || len(ch.ExtraData()) != 0 {
				reject(ch)
				continue
			}
			select {
			case open <- struct{}{}:
			default:
				reject(ch)
				continue
			}
			go func() {
				defer func() { <-open }()
				setup, stop := context.WithTimeout(ctx, 5*time.Second)
				db, err := dial(setup, kind)
				stop()
				if err != nil {
					reject(ch)
					return
				}
				defer db.Close()
				if ctx.Err() != nil {
					return
				}
				channel, requests, err := ch.Accept()
				if err != nil {
					return
				}
				go ssh.DiscardRequests(requests)
				relay(ctx, channel, db)
			}()
		}
	}
}
