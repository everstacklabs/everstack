package servicelink

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/toolbox"
	"golang.org/x/crypto/ssh"
)

// ServeGuest is called only after the host-only vsock handshake.
func ServeGuest(conn net.Conn, release string, raw []byte) error {
	return serveGuest(conn, release, raw, net.Listen)
}

func serveGuest(conn net.Conn, release string, raw []byte, listen func(string, string) (net.Listener, error)) error {
	defer conn.Close()
	var cfg guestConfig
	if !toolbox.ValidReleaseID(release) || len(raw) > toolbox.MaxLinkConfig || json.Unmarshal(raw, &cfg) != nil ||
		cfg.Release != release || len(cfg.GuestSeed) != ed25519.SeedSize || len(cfg.GatewayPublic) != ed25519.PublicKeySize ||
		(!cfg.Engines.Postgres && !cfg.Engines.Redis) {
		return errLink
	}
	host, err := ssh.NewSignerFromKey(ed25519.NewKeyFromSeed(cfg.GuestSeed))
	if err != nil {
		return errLink
	}
	client, err := ssh.NewPublicKey(ed25519.PublicKey(cfg.GatewayPublic))
	if err != nil {
		return errLink
	}
	server := &ssh.ServerConfig{MaxAuthTries: 1, PublicKeyAuthAlgorithms: []string{ssh.KeyAlgoED25519},
		PublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if meta.User() != "release" || !bytes.Equal(key.Marshal(), client.Marshal()) {
				return nil, errLink
			}
			return &ssh.Permissions{}, nil
		}}
	server.AddHostKey(host)
	if conn.SetDeadline(time.Now().Add(handshakeTimeout)) != nil {
		return errLink
	}
	session, incoming, requests, err := ssh.NewServerConn(conn, server)
	if err != nil {
		return errLink
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	limit := make(chan struct{}, maxStreams)
	for kind, port := range map[string]string{Postgres: "5432", Redis: "6379"} {
		if !cfg.Engines.has(kind) {
			continue
		}
		listener, err := listen("tcp4", net.JoinHostPort(Loopback(release), port))
		if err != nil {
			return errLink
		}
		defer listener.Close()
		go accept(ctx, session, listener, kind, limit)
	}
	// Binding every selected engine must succeed before acknowledging.
	for {
		select {
		case request, ok := <-requests:
			if !ok {
				return nil
			}
			ready := request.Type == readyRequest && len(request.Payload) == 0 && request.WantReply
			if ready {
				if conn.SetReadDeadline(time.Now().Add(20*time.Second)) != nil || conn.SetWriteDeadline(time.Time{}) != nil {
					return errLink
				}
			}
			if request.Reply(ready, nil) != nil {
				return errLink
			}
		case ch, ok := <-incoming:
			if !ok {
				return nil
			}
			reject(ch)
		}
	}
}

func accept(ctx context.Context, session ssh.Conn, l net.Listener, kind string, limit chan struct{}) {
	for {
		c, err := l.Accept()
		if err != nil {
			_ = session.Close()
			return
		}
		select {
		case limit <- struct{}{}:
		default:
			_ = c.Close()
			continue
		}
		go func() {
			defer func() { <-limit }()
			ch, requests, err := session.OpenChannel(kind, nil)
			if err != nil {
				_ = c.Close()
				return
			}
			go ssh.DiscardRequests(requests)
			relay(ctx, ch, c)
		}()
	}
}
