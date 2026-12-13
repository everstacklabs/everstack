package kube

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
	ktesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
)

func testConfig() Config {
	return Config{
		Namespace: "private-databases", GatewayNamespace: "gateways",
		StorageClass: "ssd", StorageGiB: 5,
		PostgresImage: "pgvector/pgvector:pg16", RedisImage: "redis:7-alpine",
	}
}

func testResource(kind string) appservices.Resource {
	return appservices.Resource{
		ID: "bec6bc8f-c7f0-48b0-a20e-c0fa761cde62", Tenant: "account/42", Kind: kind,
		Password: strings.Repeat("0123456789abcdef", 4),
	}
}

func testDriver(t *testing.T) (*Driver, *fake.Clientset) {
	t.Helper()
	client := fake.NewSimpleClientset()
	// Model API-assigned fields that the simple object tracker omits.
	client.PrependReactor("create", "*", func(a ktesting.Action) (bool, runtime.Object, error) {
		obj := a.(ktesting.CreateAction).GetObject().(metav1.Object)
		obj.SetUID(types.UID(a.GetResource().Resource + "-uid"))
		obj.SetResourceVersion("3")
		switch v := obj.(type) {
		case *corev1.Service:
			v.Spec.ClusterIP = "10.96.3.10"
			v.Spec.ClusterIPs = []string{v.Spec.ClusterIP}
			v.Spec.IPFamilies = []corev1.IPFamily{corev1.IPv4Protocol}
		case *corev1.PersistentVolumeClaim:
			v.Spec.VolumeName = "pv-42"
			v.Status.Phase = corev1.ClaimBound
		case *appsv1.StatefulSet:
			v.Generation = 1
		}
		return false, nil, nil
	})
	d, err := New(client, testConfig())
	require.NoError(t, err)
	d.dial = func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("unexpected dial")
		return nil, nil
	}
	return d, client
}

func mutations(client *fake.Clientset) []string {
	var actions []string
	for _, a := range client.Actions() {
		if a.GetVerb() != "get" {
			actions = append(actions, a.GetVerb()+" "+a.GetResource().Resource)
		}
	}
	return actions
}

func TestConfigAndResourceValidation(t *testing.T) {
	d, client := testDriver(t)
	_, err := New(nil, testConfig())
	require.Error(t, err)
	for _, modify := range []func(*Config){
		func(c *Config) { c.Namespace = "default" },
		func(c *Config) { c.Namespace = "kube-system" },
		func(c *Config) { c.Namespace = "apps.prod" },
		func(c *Config) { c.Namespace = c.GatewayNamespace },
		func(c *Config) { c.GatewayNamespace = "" },
		func(c *Config) { c.GatewayNamespace = "Invalid" },
		func(c *Config) { c.StorageClass = "" },
		func(c *Config) { c.StorageClass = "a/b" },
		func(c *Config) { c.StorageGiB = 0 },
		func(c *Config) { c.StorageGiB = 101 },
		func(c *Config) { c.PostgresImage = "" },
		func(c *Config) { c.RedisImage = "redis" },
		func(c *Config) { c.RedisImage = "redis:latest" },
		func(c *Config) { c.PostgresImage = "postgres:16 --bad" },
	} {
		cfg := testConfig()
		modify(&cfg)
		_, err := New(client, cfg)
		require.Error(t, err, "%+v", cfg)
	}
	cfg := testConfig()
	cfg.PostgresImage = "registry.local:5000/postgres@sha256:" + strings.Repeat("a", 64)
	_, err = New(client, cfg)
	require.NoError(t, err)
	for _, modify := range []func(*appservices.Resource){
		func(r *appservices.Resource) { r.Tenant = " " },
		func(r *appservices.Resource) { r.ID = "../service" },
		func(r *appservices.Resource) { r.ID = strings.ToUpper(r.ID) },
		func(r *appservices.Resource) { r.ID = strings.ReplaceAll(r.ID, "-", "") },
		func(r *appservices.Resource) { r.Kind = "other" },
		func(r *appservices.Resource) { r.Password = "malformed-credential" },
		func(r *appservices.Resource) { r.Password = strings.ToUpper(r.Password) },
	} {
		r := testResource(appservices.Postgres)
		modify(&r)
		assertRejected(t, d, r)
	}
	require.Empty(t, client.Actions())
}

func assertRejected(t *testing.T, d *Driver, r appservices.Resource) {
	t.Helper()
	for _, operation := range []func(context.Context, appservices.Resource) (bool, error){d.Ensure, d.Suspend, d.Delete} {
		done, err := operation(t.Context(), r)
		require.Error(t, err)
		require.False(t, done)
		require.NotContains(t, err.Error(), r.Password)
	}
	_, err := d.Dial(t.Context(), r)
	require.Error(t, err)
}

func prepare(t *testing.T, d *Driver, r *appservices.Resource) {
	t.Helper()
	uid, err := d.Prepare(t.Context(), *r)
	require.NoError(t, err)
	require.NotEmpty(t, uid)
	r.VolumeUID = uid
}

func markReady(t *testing.T, d *Driver, r appservices.Resource) {
	t.Helper()
	s, err := d.inspect(t.Context(), r)
	require.NoError(t, err)
	set := s.set.live
	_, err = d.client.CoreV1().Pods(d.cfg.Namespace).Create(t.Context(), &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name: set.Name + "-0", Namespace: d.cfg.Namespace, Labels: s.service.live.Spec.Selector,
		OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(set, appsv1.SchemeGroupVersion.WithKind("StatefulSet"))},
	}}, metav1.CreateOptions{})
	require.NoError(t, err)
	set.Status = appsv1.StatefulSetStatus{ObservedGeneration: set.Generation, Replicas: 1, ReadyReplicas: 1}
	_, err = d.client.AppsV1().StatefulSets(d.cfg.Namespace).UpdateStatus(t.Context(), set, metav1.UpdateOptions{})
	require.NoError(t, err)
}

func TestSuspendResumeAndPurge(t *testing.T) {
	d, client := testDriver(t)
	ctx, r := t.Context(), testResource(appservices.Postgres)
	for _, fn := range []func(context.Context, appservices.Resource) (bool, error){d.Suspend, d.Delete} {
		done, err := fn(ctx, r)
		require.NoError(t, err)
		require.True(t, done)
	}
	require.Empty(t, mutations(client))
	prepare(t, d, &r)
	ready, err := d.Ensure(ctx, r)
	require.NoError(t, err)
	require.False(t, ready)
	markReady(t, d, r)
	s, err := d.inspect(ctx, r)
	require.NoError(t, err)
	pods := client.CoreV1().Pods(d.cfg.Namespace)
	pod := s.pod
	require.NotNil(t, pod)
	client.ClearActions()
	stopped, err := d.Suspend(ctx, r)
	require.NoError(t, err)
	require.False(t, stopped)
	require.Equal(t, []string{"update networkpolicies", "delete services", "update statefulsets"}, mutations(client))
	s, err = d.inspect(ctx, r)
	require.NoError(t, err)
	require.Empty(t, s.policy.live.Spec.Ingress)
	require.Empty(t, s.policy.live.Spec.Egress)
	require.Nil(t, s.service.live)
	require.Zero(t, *s.set.live.Spec.Replicas)
	require.Equal(t, "pv-42", s.claim.live.Spec.VolumeName)
	require.NotNil(t, s.secret.live)
	_, err = d.Dial(ctx, r)
	require.Error(t, err)
	gone, err := d.Delete(ctx, r)
	require.NoError(t, err)
	require.False(t, gone)
	s.set.live.Status = appsv1.StatefulSetStatus{ObservedGeneration: s.set.live.Generation}
	_, err = client.AppsV1().StatefulSets(d.cfg.Namespace).UpdateStatus(ctx, s.set.live, metav1.UpdateOptions{})
	require.NoError(t, err)
	client.ClearActions()
	gone, err = d.Delete(ctx, r)
	require.NoError(t, err)
	require.False(t, gone, "a terminating pod can still have active sessions")
	require.Empty(t, mutations(client))
	require.NoError(t, pods.Delete(ctx, pod.Name, metav1.DeleteOptions{}))
	client.ClearActions()
	stopped, err = d.Suspend(ctx, r)
	require.NoError(t, err)
	require.True(t, stopped)
	require.Empty(t, mutations(client))
	ready, err = d.Ensure(ctx, r)
	require.NoError(t, err)
	require.False(t, ready)
	require.Equal(t, []string{"update networkpolicies", "create services", "update statefulsets"}, mutations(client))
	markReady(t, d, r)
	ready, err = d.Ensure(ctx, r)
	require.NoError(t, err)
	require.True(t, ready)

	// Purge directly from running must first close access and stop the set.
	client.ClearActions()
	gone, err = d.Delete(ctx, r)
	require.NoError(t, err)
	require.False(t, gone)
	require.Equal(t, []string{"update networkpolicies", "delete services", "update statefulsets"}, mutations(client))
	s, err = d.inspect(ctx, r)
	require.NoError(t, err)
	s.set.live.Status = appsv1.StatefulSetStatus{ObservedGeneration: s.set.live.Generation}
	_, err = client.AppsV1().StatefulSets(d.cfg.Namespace).UpdateStatus(ctx, s.set.live, metav1.UpdateOptions{})
	require.NoError(t, err)
	require.NoError(t, pods.Delete(ctx, pod.Name, metav1.DeleteOptions{}))
	for _, expected := range [][]string{{"delete statefulsets"}, {"delete persistentvolumeclaims", "delete secrets"}, {"delete networkpolicies"}, nil, nil} {
		client.ClearActions()
		gone, err = d.Delete(ctx, r)
		require.NoError(t, err)
		require.Equal(t, len(expected) == 0, gone)
		require.Equal(t, expected, mutations(client))
		for _, a := range client.Actions() {
			if a.GetVerb() == "delete" {
				opts := a.(ktesting.DeleteAction).GetDeleteOptions()
				require.Equal(t, types.UID(a.GetResource().Resource+"-uid"), *opts.Preconditions.UID)
				require.Equal(t, "3", *opts.Preconditions.ResourceVersion)
				require.Equal(t, metav1.DeletePropagationForeground, *opts.PropagationPolicy)
			}
		}
	}
}

func TestCollisionRejectsEveryOperationBeforeMutation(t *testing.T) {
	for name, tamper := range map[string]func(*resources) runtime.Object{
		"tenant on policy":  func(s *resources) runtime.Object { s.policy.live.Labels[tenantLabel] = "other"; return s.policy.live },
		"tenant on secret":  func(s *resources) runtime.Object { s.secret.live.Labels[tenantLabel] = "other"; return s.secret.live },
		"tenant on claim":   func(s *resources) runtime.Object { s.claim.live.Labels[tenantLabel] = "other"; return s.claim.live },
		"tenant on service": func(s *resources) runtime.Object { s.service.live.Labels[tenantLabel] = "other"; return s.service.live },
		"tenant on set":     func(s *resources) runtime.Object { s.set.live.Labels[tenantLabel] = "other"; return s.set.live },
		"tenant on pod":     func(s *resources) runtime.Object { s.pod.Labels[tenantLabel] = "other"; return s.pod },
		"orphan pod":        func(s *resources) runtime.Object { s.pod.OwnerReferences = nil; return s.pod },
		"wrong set uid":     func(s *resources) runtime.Object { s.pod.OwnerReferences[0].UID = "other"; return s.pod },
		"egress": func(s *resources) runtime.Object {
			s.policy.live.Spec.Egress = []networkingv1.NetworkPolicyEgressRule{{}}
			return s.policy.live
		},
		"gateway selector": func(s *resources) runtime.Object {
			s.policy.live.Spec.Ingress[0].From[0].PodSelector = nil
			return s.policy.live
		},
		"mutable secret": func(s *resources) runtime.Object { s.secret.live.Immutable = ptr.To(false); return s.secret.live },
		"wrong verifier": func(s *resources) runtime.Object {
			s.secret.live.Data["scram"][len(s.secret.live.Data["scram"])-2] ^= 1
			return s.secret.live
		},
		"extra raw credential": func(s *resources) runtime.Object {
			s.secret.live.Data["password"] = []byte(testResource(appservices.Postgres).Password)
			return s.secret.live
		},
		"legacy password secret": func(s *resources) runtime.Object {
			s.secret.live.Data = map[string][]byte{"password": []byte(testResource(appservices.Postgres).Password)}
			return s.secret.live
		},
		"legacy credential mount": func(s *resources) runtime.Object {
			s.set.live.Spec.Template.Spec.Volumes[1].Secret.Items = nil
			return s.set.live
		},
		"claim owner": func(s *resources) runtime.Object {
			s.claim.live.OwnerReferences = []metav1.OwnerReference{{Name: "app"}}
			return s.claim.live
		},
		"claim replaced": func(s *resources) runtime.Object {
			s.claim.live.UID = "another-volume"
			return s.claim.live
		},
		"storage": func(s *resources) runtime.Object {
			s.claim.live.Spec.StorageClassName = ptr.To("other")
			return s.claim.live
		},
		"port": func(s *resources) runtime.Object { s.service.live.Spec.Ports[0].Port = 80; return s.service.live },
		"external name": func(s *resources) runtime.Object {
			s.service.live.Spec.ExternalName = "foreign.example"
			return s.service.live
		},
		"external IP": func(s *resources) runtime.Object {
			s.service.live.Spec.ExternalIPs = []string{"192.0.2.1"}
			return s.service.live
		},
		"public destination": func(s *resources) runtime.Object {
			s.service.live.Spec.ClusterIP = "192.0.2.1"
			s.service.live.Spec.ClusterIPs = nil
			return s.service.live
		},
		"selector": func(s *resources) runtime.Object { s.service.live.Spec.Selector = nil; return s.service.live },
		"image": func(s *resources) runtime.Object {
			s.set.live.Spec.Template.Spec.Containers[0].Image = "other:1"
			return s.set.live
		},
		"host access": func(s *resources) runtime.Object { s.set.live.Spec.Template.Spec.HostNetwork = true; return s.set.live },
		"replicas":    func(s *resources) runtime.Object { s.set.live.Spec.Replicas = ptr.To(int32(2)); return s.set.live },
	} {
		t.Run(name, func(t *testing.T) {
			d, client := testDriver(t)
			r := testResource(appservices.Postgres)
			prepare(t, d, &r)
			_, err := d.Ensure(t.Context(), r)
			require.NoError(t, err)
			markReady(t, d, r)
			s, err := d.inspect(t.Context(), r)
			require.NoError(t, err)
			obj := tamper(s)
			kinds, _, err := scheme.Scheme.ObjectKinds(obj)
			require.NoError(t, err)
			gvr, _ := meta.UnsafeGuessKindToResource(kinds[0])
			require.NoError(t, client.Tracker().Update(gvr, obj, d.cfg.Namespace))
			client.ClearActions()
			assertRejected(t, d, r)
			require.Empty(t, mutations(client))
		})
	}
}

func TestNetworkPolicyFailureAndCreateRace(t *testing.T) {
	for _, foreign := range []bool{false, true} {
		d, client := testDriver(t)
		r := testResource(appservices.Redis)
		attempt := 0
		client.PrependReactor("create", "networkpolicies", func(a ktesting.Action) (bool, runtime.Object, error) {
			attempt++
			if attempt == 1 {
				return true, nil, errors.New("admission failed: " + r.Password)
			}
			winner := a.(ktesting.CreateAction).GetObject().(*networkingv1.NetworkPolicy)
			if foreign {
				winner.Labels[tenantLabel] = "different"
			}
			require.NoError(t, client.Tracker().Create(a.GetResource(), winner, a.GetNamespace()))
			return true, nil, apierrors.NewAlreadyExists(a.GetResource().GroupResource(), winner.Name)
		})
		_, err := d.Prepare(t.Context(), r)
		require.Error(t, err)
		require.NotContains(t, err.Error(), r.Password)
		require.Equal(t, []string{"create networkpolicies"}, mutations(client))
		client.ClearActions()
		r.VolumeUID, err = d.Prepare(t.Context(), r)
		if foreign {
			require.Error(t, err)
			require.Equal(t, []string{"create networkpolicies"}, mutations(client))
		} else {
			require.NoError(t, err)
			require.NotContains(t, mutations(client), "create statefulsets")
			_, err = d.Ensure(t.Context(), r)
			require.NoError(t, err)
			require.Contains(t, mutations(client), "create statefulsets")
		}
	}
}

func TestDeleteConflictNeverRemovesReplacement(t *testing.T) {
	d, client := testDriver(t)
	ctx, r := t.Context(), testResource(appservices.Postgres)
	prepare(t, d, &r)
	_, err := d.Ensure(ctx, r)
	require.NoError(t, err)
	markReady(t, d, r)
	s, err := d.inspect(ctx, r)
	require.NoError(t, err)
	service := s.service.live
	client.PrependReactor("delete", "services", func(a ktesting.Action) (bool, runtime.Object, error) {
		opts := a.(ktesting.DeleteAction).GetDeleteOptions()
		require.Equal(t, service.UID, *opts.Preconditions.UID)
		require.Equal(t, service.ResourceVersion, *opts.Preconditions.ResourceVersion)
		service.Labels[tenantLabel] = "replacement"
		service.UID, service.ResourceVersion = "replacement", "4"
		require.NoError(t, client.Tracker().Update(a.GetResource(), service, a.GetNamespace()))
		return true, nil, apierrors.NewConflict(a.GetResource().GroupResource(), service.Name, errors.New(r.Password))
	})
	gone, err := d.Delete(ctx, r)
	require.False(t, gone)
	require.Error(t, err)
	require.NotContains(t, err.Error(), r.Password)
	client.ClearActions()
	assertRejected(t, d, r)
	require.Empty(t, mutations(client))
}

func TestPurgeWaitsForProtectedClaim(t *testing.T) {
	d, client := testDriver(t)
	ctx, r := t.Context(), testResource(appservices.Redis)
	s, err := d.resources(r)
	require.NoError(t, err)
	now := metav1.Now()
	s.claim.want.DeletionTimestamp = &now
	s.policy.want.Spec.Ingress = nil
	_, err = s.claim.api.Create(ctx, s.claim.want, metav1.CreateOptions{})
	require.NoError(t, err)
	_, err = s.policy.api.Create(ctx, s.policy.want, metav1.CreateOptions{})
	require.NoError(t, err)
	client.ClearActions()
	gone, err := d.Delete(ctx, r)
	require.NoError(t, err)
	require.False(t, gone)
	require.Empty(t, mutations(client))
	require.NoError(t, s.claim.api.Delete(ctx, s.claim.want.Name, metav1.DeleteOptions{}))
	client.ClearActions()
	gone, err = d.Delete(ctx, r)
	require.NoError(t, err)
	require.False(t, gone)
	require.Equal(t, []string{"delete networkpolicies"}, mutations(client))
	gone, err = d.Delete(ctx, r)
	require.NoError(t, err)
	require.True(t, gone)
}

func TestStaleReadyStatusAndLostSecret(t *testing.T) {
	d, client := testDriver(t)
	ctx, r := t.Context(), testResource(appservices.Redis)
	prepare(t, d, &r)
	_, err := d.Ensure(ctx, r)
	require.NoError(t, err)
	markReady(t, d, r)
	s, err := d.inspect(ctx, r)
	require.NoError(t, err)
	require.NoError(t, client.CoreV1().Pods(d.cfg.Namespace).Delete(ctx, s.pod.Name, metav1.DeleteOptions{}))
	ready, err := d.Ensure(ctx, r)
	require.NoError(t, err)
	require.False(t, ready)
	_, err = d.Dial(ctx, r)
	require.Error(t, err)
	require.NoError(t, s.secret.api.Delete(ctx, s.secret.live.Name, metav1.DeleteOptions{}))
	client.ClearActions()
	_, err = d.Ensure(ctx, r)
	require.Error(t, err)
	require.Empty(t, mutations(client), "cannot verify the retained volume's original credentials")
}

func TestVolumeIdentitySurvivesLossOfAllClusterResources(t *testing.T) {
	ctx := t.Context()
	d, client := testDriver(t)
	r := testResource(appservices.Postgres)
	uid, err := d.Prepare(ctx, r)
	require.NoError(t, err)
	require.NotEmpty(t, uid)
	require.Equal(t, []string{"create networkpolicies", "create secrets", "create persistentvolumeclaims"}, mutations(client))
	client.ClearActions()
	// Retry after a database commit failed. The workload still cannot start.
	prepare(t, d, &r)
	require.Equal(t, uid, r.VolumeUID)
	require.Empty(t, mutations(client))
	_, err = d.Ensure(ctx, r)
	require.NoError(t, err)
	markReady(t, d, r)
	blank, replacement := testDriver(t)
	_, err = blank.Ensure(ctx, r)
	require.ErrorIs(t, err, appservices.ErrVolumeLost)
	_, err = blank.Prepare(ctx, r)
	require.ErrorIs(t, err, appservices.ErrVolumeLost)
	_, err = blank.Suspend(ctx, r)
	require.ErrorIs(t, err, appservices.ErrVolumeLost)
	_, err = blank.Dial(ctx, r)
	require.Error(t, err)
	require.Empty(t, mutations(replacement))
}
