// Package kube provisions private PostgreSQL and Redis instances in a
// dedicated namespace with an enforcing NetworkPolicy implementation.
// Its namespace-scoped client needs get/create/delete on Secrets, Services,
// PVCs, NetworkPolicies and StatefulSets, update on NetworkPolicies and
// StatefulSets, and get on Pods. No access to nodes or exec is required.
package kube

import (
	"context"
	"errors"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/distribution/reference"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/google/uuid"
	lru "github.com/hashicorp/golang-lru/v2"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

// Config is operator controlled. The namespace must have no other policies
// granting access to these pods. Images must support UID 999, with postgres
// mapped to that UID and PostgreSQL client tools present in the PG image.
// Use an explicit version tag or digest and a 1–100 GiB filesystem class.
// The cluster must allocate RFC 1918 or IPv6 ULA Service addresses.
type Config struct {
	Namespace, GatewayNamespace string
	StorageClass                string
	PostgresImage, RedisImage   string
	StorageGiB                  int
}

// Driver expects a complete Resource on every operation, including the
// original password to verify the immutable Secret on every inspection.
type Driver struct {
	client    kubernetes.Interface
	cfg       Config
	dial      func(context.Context, string, string) (net.Conn, error)
	verifiers *lru.Cache[verifierKey, string]
}

var _ appservices.Driver = (*Driver)(nil)

func New(client kubernetes.Interface, cfg Config) (*Driver, error) {
	switch {
	case client == nil:
		return nil, errors.New("app services: Kubernetes client required")
	case len(validation.IsDNS1123Label(cfg.Namespace)) != 0 || cfg.Namespace == "default" ||
		strings.HasPrefix(cfg.Namespace, "kube-") || cfg.Namespace == cfg.GatewayNamespace:
		return nil, errors.New("app services: dedicated database namespace required")
	case len(validation.IsDNS1123Label(cfg.GatewayNamespace)) != 0:
		return nil, errors.New("app services: invalid gateway namespace")
	case len(validation.IsDNS1123Subdomain(cfg.StorageClass)) != 0 || cfg.StorageGiB < 1 || cfg.StorageGiB > 100:
		return nil, errors.New("app services: storage class and 1–100 GiB required")
	case !validImage(cfg.PostgresImage) || !validImage(cfg.RedisImage):
		return nil, errors.New("app services: explicit, versioned PostgreSQL and Redis images required")
	}
	// Bound retained verifiers to the maximum number of managed services.
	verifiers, err := lru.New[verifierKey, string](16)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	return &Driver{client: client, cfg: cfg, dial: dialer.DialContext, verifiers: verifiers}, nil
}

func validImage(image string) bool {
	ref, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return false
	}
	if _, ok := ref.(reference.Digested); ok {
		return true
	}
	tag, ok := ref.(reference.Tagged)
	return ok && tag.Tag() != "latest"
}

var passwordPattern = regexp.MustCompile("^[0-9a-f]{64}$")

func (d *Driver) inspect(ctx context.Context, r appservices.Resource) (*resources, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id, err := uuid.Parse(r.ID)
	if err != nil || id == uuid.Nil || id.String() != r.ID || strings.TrimSpace(r.Tenant) == "" ||
		(r.Kind != appservices.Postgres && r.Kind != appservices.Redis) || !passwordPattern.MatchString(r.Password) {
		return nil, errors.New("app services: invalid resource")
	}
	s, err := d.resources(r)
	if err != nil {
		return nil, err
	}
	if err := s.load(ctx); err != nil {
		return nil, err
	}
	if r.VolumeUID != "" && s.claim.exists() && string(s.claim.live.UID) != r.VolumeUID {
		return nil, appservices.ErrVolumeLost
	}
	return s, s.checkPod(ctx, d.client.CoreV1().Pods(d.cfg.Namespace))
}

// Prepare may be retried after losing a commit. Only an unused claim with
// matching credentials may be adopted. No pod can run before the controller
// durably records the claim UID, even with WaitForFirstConsumer storage.
func (d *Driver) Prepare(ctx context.Context, r appservices.Resource) (string, error) {
	s, err := d.inspect(ctx, r)
	if err != nil {
		return "", err
	}
	if r.VolumeUID != "" || s.terminating() || s.set.exists() || s.service.exists() || s.pod != nil ||
		(s.claim.exists() && !s.secret.exists()) {
		return "", appservices.ErrVolumeLost
	}
	for _, create := range []func(context.Context) error{s.policy.create, s.secret.create, s.claim.create} {
		if err := create(ctx); err != nil {
			return "", err
		}
	}
	if s.claim.live.UID == "" {
		return "", appservices.ErrVolumeLost
	}
	return string(s.claim.live.UID), nil
}

func (d *Driver) Ensure(ctx context.Context, r appservices.Resource) (bool, error) {
	s, err := d.inspect(ctx, r)
	if err != nil {
		return false, err
	}
	if s.terminating() || s.pod != nil && !s.set.exists() {
		return false, nil
	}
	if r.VolumeUID == "" || !s.claim.exists() {
		return false, appservices.ErrVolumeLost
	}
	if !s.secret.exists() {
		return false, errors.New("app services: existing database lost its immutable credentials")
	}
	// Enforce the network boundary before creating or scaling the workload.
	if err := s.setIngress(ctx, true); err != nil {
		return false, err
	}
	for _, create := range []func(context.Context) error{s.service.create, s.set.create} {
		if err := create(ctx); err != nil {
			return false, err
		}
	}
	if *s.set.live.Spec.Replicas == 0 {
		return false, s.scale(ctx, 1)
	}
	return s.ready(), nil
}

func (s *resources) terminating() bool {
	return s.policy.terminating() || s.secret.terminating() || s.claim.terminating() ||
		s.service.terminating() || s.set.terminating() || s.pod != nil && s.pod.DeletionTimestamp != nil
}

func (s *resources) ready() bool {
	set := s.set.live
	return !s.terminating() && s.pod != nil && s.policy.exists() && len(s.policy.live.Spec.Ingress) == 1 &&
		s.secret.exists() && s.claim.exists() && s.claim.live.Status.Phase == corev1.ClaimBound &&
		s.service.exists() && s.service.live.Spec.ClusterIP != "" && set != nil && *set.Spec.Replicas == 1 &&
		set.Status.ObservedGeneration >= set.Generation && set.Status.Replicas == 1 && set.Status.ReadyReplicas == 1
}

func (s *resources) setIngress(ctx context.Context, enabled bool) error {
	if !s.policy.exists() {
		if !enabled {
			s.policy.want.Spec.Ingress = nil
		}
		if err := s.policy.create(ctx); err != nil {
			return err
		}
	}
	if enabled == (len(s.policy.live.Spec.Ingress) != 0) {
		return nil
	}
	next := s.policy.live.DeepCopy()
	next.Spec.Ingress = nil
	if enabled {
		next.Spec.Ingress = s.policy.want.Spec.Ingress
	}
	return s.policy.update(ctx, next)
}

func (s *resources) scale(ctx context.Context, replicas int32) error {
	next := s.set.live.DeepCopy()
	next.Spec.Replicas = &replicas
	return s.set.update(ctx, next)
}

func (d *Driver) Suspend(ctx context.Context, r appservices.Resource) (bool, error) {
	s, err := d.inspect(ctx, r)
	if err != nil {
		return false, err
	}
	stopped, err := s.stop(ctx)
	if err == nil && stopped && r.VolumeUID != "" && (!s.claim.exists() || s.claim.terminating()) {
		return false, appservices.ErrVolumeLost
	}
	return stopped, err
}

func (s *resources) stop(ctx context.Context) (bool, error) {
	if (s.policy.exists() || s.set.exists() || s.pod != nil) && !s.policy.terminating() {
		if err := s.setIngress(ctx, false); err != nil {
			return false, err
		}
	}
	if err := s.service.remove(ctx); err != nil {
		return false, err
	}
	if set := s.set.live; set != nil {
		if s.set.terminating() {
			return false, nil
		}
		if *set.Spec.Replicas != 0 {
			return false, s.scale(ctx, 0)
		}
		if set.Status.ObservedGeneration < set.Generation || set.Status.Replicas != 0 || set.Status.ReadyReplicas != 0 {
			return false, nil
		}
	}
	// Existing TCP sessions can outlive a policy change, and a terminating
	// pod can outlive the replica count. Wait for both objects to disappear.
	return !s.service.exists() && s.pod == nil, nil
}

// Delete is only for final purge. Never infer completion from an accepted
// deletion request: foreground GC, pod termination and PVC protection can
// all take additional reconciliation passes.
func (d *Driver) Delete(ctx context.Context, r appservices.Resource) (bool, error) {
	s, err := d.inspect(ctx, r)
	if err != nil {
		return false, err
	}
	if stopped, err := s.stop(ctx); err != nil || !stopped {
		return false, err
	}
	if s.set.exists() {
		return false, s.set.remove(ctx)
	}
	if s.claim.exists() || s.secret.exists() {
		if err := s.claim.remove(ctx); err != nil {
			return false, err
		}
		return false, s.secret.remove(ctx)
	}
	if s.policy.exists() {
		return false, s.policy.remove(ctx)
	}
	return true, nil
}

// Dial accepts no hostname or port. Only a verified, ready single-stack
// ClusterIP and the template's fixed TCP port are eligible.
func (d *Driver) Dial(ctx context.Context, r appservices.Resource) (net.Conn, error) {
	s, err := d.inspect(ctx, r)
	if err != nil {
		return nil, err
	}
	if r.VolumeUID == "" || !s.ready() {
		return nil, errors.New("app services: database unavailable")
	}
	address := net.JoinHostPort(s.service.live.Spec.ClusterIP, strconv.Itoa(int(s.service.want.Spec.Ports[0].Port)))
	conn, err := d.dial(ctx, "tcp", address)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("app services: database connection failed")
	}
	return conn, nil
}
