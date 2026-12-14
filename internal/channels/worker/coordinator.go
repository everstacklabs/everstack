package worker

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"os"
	"path/filepath"
	"time"

	ch "github.com/everstacklabs/everstack/internal/channels"
	"github.com/everstacklabs/everstack/internal/redistls"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// NewCoordinator opens the dedicated, non-evicting lease store. Never fall
// back to the application cache if this endpoint is configured but unusable.
func NewCoordinator(address, dir string) (*redis.Client, error) {
	host, _, err := net.SplitHostPort(address)
	password := os.Getenv("EVS_CHANNEL_REDIS_PASSWORD")
	if err != nil || host == "" || dir == "" || password == "" {
		return nil, errors.New("invalid channel coordinator settings")
	}
	cfg, err := redistls.Load(redistls.Config{Enabled: true, ServerName: host, CAFile: filepath.Join(dir, "ca.crt")})
	if err != nil {
		return nil, err
	}
	// The mounted client identity is rotated by cert-manager.
	cfg.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
		cert, err := tls.LoadX509KeyPair(filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key"))
		return &cert, err
	}
	if _, err := cfg.GetClientCertificate(nil); err != nil {
		return nil, err
	}
	return redis.NewClient(&redis.Options{Addr: address, Password: password, TLSConfig: cfg}), nil
}

// Verify ownership, fencing and release using a short-lived synthetic binding.
func checkLease(ctx context.Context, r *redis.Client) error {
	b := bind("self-test", ch.ConnectorConfig{ID: uuid.NewString(), TenantID: "synthetic"})
	keys := b.leaseKeys()
	n, err := claim.Run(ctx, r, keys, b.token, leaseTTL.Milliseconds(), maxFailures, b.version).Int()
	if err != nil || n != 1 {
		return errors.New("claim failed")
	}
	if n, err = accept.Run(ctx, r, keys[:1], "not-owner").Int(); err != nil || n != -1 {
		return errors.New("fence failed")
	}
	if n, err = accept.Run(ctx, r, keys[:1], b.token).Int(); err != nil || n != 1 {
		return errors.New("owner failed")
	}
	if n, err = release.Run(ctx, r, keys, b.token, "", maxFailures).Int(); err != nil || n != 1 {
		return errors.New("release failed")
	}
	return nil
}

// Run inside the parent container on deployment. A deliberately unsupported
// configuration must be rejected by a real child without contacting a provider.
func checkSidecar() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s := Supervisor{Socket: os.Getenv("EVS_CHANNEL_SOCKET")}
	if s.Socket == "" {
		return errors.New("no supervisor socket")
	}
	conn, closeConn, err := s.open(ctx)
	if err != nil {
		return errors.New("supervisor unavailable")
	}
	defer closeConn()
	peer := newPipe(ctx, conn, conn, func(context.Context, request) result { return failure(errUnavailable) })
	defer peer.cancel()
	if !peer.call(ctx, request{Op: opInit, Config: &ch.ConnectorConfig{Platform: "self-test", ID: "self-test", TenantID: "synthetic"}}).Rejected {
		return errors.New("worker did not reject invalid configuration")
	}
	if addr := os.Getenv("EVS_CHANNEL_REDIS_ADDRESS"); addr != "" {
		r, err := NewCoordinator(addr, os.Getenv("EVS_CHANNEL_REDIS_CERT_DIR"))
		if err != nil {
			return errors.New("coordinator identity unavailable")
		}
		defer r.Close()
		return checkLease(ctx, r)
	}
	return nil
}
