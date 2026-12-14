package kube

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/netip"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"
)

type resources struct {
	policy  managed[*networkingv1.NetworkPolicy]
	secret  managed[*corev1.Secret]
	claim   managed[*corev1.PersistentVolumeClaim]
	service managed[*corev1.Service]
	set     managed[*appsv1.StatefulSet]
	pod     *corev1.Pod
}

// Inspect every object before mutating any of them. A collision even on a
// late step (for example the PVC during purge) must leave the others alone.
func (s *resources) load(ctx context.Context) error {
	for _, read := range []func(context.Context) error{s.policy.load, s.secret.load, s.claim.load, s.service.load, s.set.load} {
		if err := read(ctx); err != nil {
			return err
		}
	}
	return nil
}

// A StatefulSet can adopt an orphan with matching labels. Refuse a
// pre-existing ordinal unless its controller and tenant also match.
func (s *resources) checkPod(ctx context.Context, pods typedcorev1.PodInterface) error {
	name := s.set.want.Name + "-0"
	pod, err := pods.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return apiError(ctx, "read", &corev1.Pod{}, err)
	}
	owner := metav1.GetControllerOfNoCopy(pod)
	if pod.Name != name || pod.Namespace != s.set.want.Namespace || owner == nil ||
		owner.APIVersion != "apps/v1" || owner.Kind != "StatefulSet" || owner.Name != s.set.want.Name ||
		s.set.exists() && owner.UID != s.set.live.UID {
		return errors.New("app services: unexpected pod controller")
	}
	for k, v := range s.service.want.Spec.Selector {
		if pod.Labels[k] != v {
			return errors.New("app services: unexpected pod identity")
		}
	}
	s.pod = pod
	return nil
}

type object interface {
	metav1.Object
	comparable
}

type managed[T object] struct {
	api interface {
		Get(context.Context, string, metav1.GetOptions) (T, error)
		Create(context.Context, T, metav1.CreateOptions) (T, error)
		Update(context.Context, T, metav1.UpdateOptions) (T, error)
		Delete(context.Context, string, metav1.DeleteOptions) error
	}
	want, live T
	matches    func(live, want T) bool
}

func (m *managed[T]) exists() bool {
	var zero T
	return m.live != zero
}

func (m *managed[T]) terminating() bool {
	return m.exists() && m.live.GetDeletionTimestamp() != nil
}

func (m *managed[T]) accept(got T) error {
	if got.GetName() != m.want.GetName() || got.GetNamespace() != m.want.GetNamespace() ||
		!maps.Equal(got.GetLabels(), m.want.GetLabels()) || len(got.GetOwnerReferences()) != 0 || !m.matches(got, m.want) {
		return fmt.Errorf("app services: unexpected identity or configuration for %T", m.want)
	}
	m.live = got
	return nil
}

func (m *managed[T]) load(ctx context.Context) error {
	got, err := m.api.Get(ctx, m.want.GetName(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		var zero T
		m.live = zero
		return nil
	}
	if err != nil {
		return apiError(ctx, "read", m.want, err)
	}
	return m.accept(got)
}

func (m *managed[T]) create(ctx context.Context) error {
	if m.exists() {
		return nil
	}
	got, err := m.api.Create(ctx, m.want, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		// A concurrent reconciliation may have won the race. Never adopt
		// the winner without checking its ownership and specification.
		if err := m.load(ctx); err != nil {
			return err
		}
		if !m.exists() || m.terminating() {
			return errors.New("app services: concurrent deletion")
		}
		return nil
	}
	if err != nil {
		return apiError(ctx, "create", m.want, err)
	}
	if got.GetDeletionTimestamp() != nil {
		return errors.New("app services: concurrent deletion")
	}
	return m.accept(got)
}

func (m *managed[T]) update(ctx context.Context, next T) error {
	// next is a copy of the inspected object, including UID and resourceVersion.
	got, err := m.api.Update(ctx, next, metav1.UpdateOptions{})
	if err != nil {
		return apiError(ctx, "update", m.want, err)
	}
	return m.accept(got)
}

func (m *managed[T]) remove(ctx context.Context) error {
	if !m.exists() || m.terminating() {
		return nil
	}
	uid, version := m.live.GetUID(), m.live.GetResourceVersion()
	propagation := metav1.DeletePropagationForeground
	err := m.api.Delete(ctx, m.want.GetName(), metav1.DeleteOptions{
		Preconditions:     &metav1.Preconditions{UID: &uid, ResourceVersion: &version},
		PropagationPolicy: &propagation,
	})
	if err != nil && !apierrors.IsNotFound(err) {
		return apiError(ctx, "delete", m.want, err)
	}
	return nil
}

// Admission webhooks and validation errors can echo the submitted Secret.
// Only surface fixed error categories, never the API response or request.
func apiError(ctx context.Context, op string, obj metav1.Object, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	reason := "Kubernetes API error"
	switch {
	case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
		reason = "access denied"
	case apierrors.IsConflict(err):
		reason = "concurrent change"
	case apierrors.IsInvalid(err):
		reason = "invalid object"
	}
	return fmt.Errorf("app services: cannot %s %T (%s)", op, obj, reason)
}

func matchesPolicy(got, want *networkingv1.NetworkPolicy) bool {
	spec := want.Spec
	if len(got.Spec.Ingress) == 0 {
		spec.Ingress = nil // suspended, deny all
	}
	return equality.Semantic.DeepEqual(got.Spec, spec)
}

func matchesSecret(got, want *corev1.Secret) bool {
	return got.Immutable != nil && *got.Immutable && got.Type == want.Type &&
		len(got.StringData) == 0 && equality.Semantic.DeepEqual(got.Data, want.Data)
}

func matchesClaim(got, want *corev1.PersistentVolumeClaim) bool {
	spec := got.Spec
	spec.VolumeName = "" // assigned by the binder
	return equality.Semantic.DeepEqual(spec, want.Spec)
}

func matchesService(got, want *corev1.Service) bool {
	spec := got.Spec
	if spec.ClusterIP != "" {
		addr, err := netip.ParseAddr(spec.ClusterIP)
		if err != nil || !addr.IsPrivate() || addr.Zone() != "" {
			return false
		}
	}
	if len(spec.ClusterIPs) > 1 || len(spec.ClusterIPs) == 1 && spec.ClusterIPs[0] != spec.ClusterIP {
		return false
	}
	spec.ClusterIP, spec.ClusterIPs, spec.IPFamilies = "", nil, nil
	return equality.Semantic.DeepEqual(spec, want.Spec)
}

func matchesSet(got, want *appsv1.StatefulSet) bool {
	spec := got.Spec
	if spec.Replicas == nil || (*spec.Replicas != 0 && *spec.Replicas != 1) {
		return false
	}
	spec.Replicas = want.Spec.Replicas
	return equality.Semantic.DeepEqual(spec, want.Spec)
}
