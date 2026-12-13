// Package servicelink carries Postgres and Redis connections from a release
// over a single host-initiated, per-VM vsock. Neither peer implements a
// general-purpose SSH server, remote exec, forwarding or address selection.
package servicelink

import (
	"context"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/toolbox"
	"golang.org/x/crypto/ssh"
)

const (
	Postgres         = "postgres"
	Redis            = "redis"
	readyRequest     = "ready@everstack"
	maxStreams       = 16
	handshakeTimeout = 6 * time.Second
)

var errLink = errors.New("private release link unavailable")

type Engines struct{ Postgres, Redis bool }

func (e Engines) has(engine string) bool {
	return engine == Postgres && e.Postgres || engine == Redis && e.Redis
}

// Loopback deliberately excludes 127.0.0.1 and the guest's eth0 address.
// Public port forwarding cannot reach this listener. If two concurrent
// releases collide, bind fails and the candidate never becomes ready.
func Loopback(release string) string {
	h := sha256.Sum256([]byte(release))
	return net.IPv4(127, 64+h[0]%64, h[1], h[2]).String()
}

type Identity struct {
	Tenant, Label, Version, Release, Sandbox, Incarnation, Run, BackendTenant, OwnerRun string
}

type guestConfig struct {
	Release                  string
	Engines                  Engines
	GuestSeed, GatewayPublic []byte
}

type Gateway struct {
	config  ssh.ClientConfig
	engines Engines
}

// New creates new keys on every attach, including reconnection to the same
// VM. Only the guest seed and the gateway public key cross the runner RPC.
func New(id Identity, engines Engines) (*Gateway, []byte, error) {
	if !toolbox.ValidReleaseID(id.Release) || id.Tenant == "" || id.Label == "" || id.Version == "" || id.Sandbox == "" || id.Incarnation == "" || id.Run == "" || id.BackendTenant == "" || id.OwnerRun == "" || (!engines.Postgres && !engines.Redis) {
		return nil, nil, errLink
	}
	salt, err := json.Marshal(id)
	if err != nil {
		return nil, nil, errLink
	}
	var root [32]byte
	if _, err = rand.Read(root[:]); err != nil {
		return nil, nil, errLink
	}
	defer clear(root[:])
	guestSeed, err := hkdf.Key(sha256.New, root[:], salt, "everstack/release-link/v1/guest", ed25519.SeedSize)
	if err != nil {
		return nil, nil, errLink
	}
	gatewaySeed, err := hkdf.Key(sha256.New, root[:], salt, "everstack/release-link/v1/gateway", ed25519.SeedSize)
	if err != nil {
		return nil, nil, errLink
	}
	client := ed25519.NewKeyFromSeed(gatewaySeed)
	signer, err := ssh.NewSignerFromKey(client)
	if err != nil {
		return nil, nil, errLink
	}
	host, err := ssh.NewPublicKey(ed25519.NewKeyFromSeed(guestSeed).Public())
	if err != nil {
		return nil, nil, errLink
	}
	raw, err := json.Marshal(guestConfig{id.Release, engines, guestSeed, client.Public().(ed25519.PublicKey)})
	if err != nil {
		return nil, nil, errLink
	}
	return &Gateway{engines: engines, config: ssh.ClientConfig{
		User:              "release",
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyAlgorithms: []string{ssh.KeyAlgoED25519},
		HostKeyCallback:   ssh.FixedHostKey(host),
	}}, raw, nil
}

// Stream shutdown must interrupt outstanding database reads as well as
// writes. Never wait for an application to send another packet on revoke.
func relay(ctx context.Context, ch ssh.Channel, conn net.Conn) {
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(conn, ch); done <- struct{}{} }()
	go func() { _, _ = io.Copy(ch, conn); done <- struct{}{} }()
	select {
	case <-ctx.Done():
	case <-done:
	}
	_ = conn.Close()
	_ = ch.Close()
}

func reject(ch ssh.NewChannel) {
	_ = ch.Reject(ssh.Prohibited, "channel unavailable")
}
