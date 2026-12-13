package kube

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ktesting "k8s.io/client-go/testing"
)

func TestEnsurePrivateTemplatesAndDial(t *testing.T) {
	for _, tc := range []struct {
		kind, image string
		port        int32
	}{
		{appservices.Postgres, testConfig().PostgresImage, 5432},
		{appservices.Redis, testConfig().RedisImage, 6379},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			d, client := testDriver(t)
			ctx, r := t.Context(), testResource(tc.kind)
			prepare(t, d, &r)
			ready, err := d.Ensure(ctx, r)
			require.NoError(t, err)
			require.False(t, ready)
			require.Equal(t, []string{
				"create networkpolicies", "create secrets", "create persistentvolumeclaims", "create services", "create statefulsets",
			}, mutations(client))
			_, err = d.Dial(ctx, r)
			require.Error(t, err)
			s, err := d.inspect(ctx, r)
			require.NoError(t, err)

			set, claim, service := s.set.live, s.claim.live, s.service.live
			for _, obj := range []metav1.Object{set, s.policy.live, claim, service, s.secret.live} {
				require.Equal(t, d.cfg.Namespace, obj.GetNamespace())
				require.Equal(t, set.Labels, obj.GetLabels())
				require.NotEmpty(t, obj.GetLabels()[tenantLabel])
				require.Empty(t, obj.GetOwnerReferences())
			}
			require.True(t, *s.secret.live.Immutable)
			require.Equal(t, corev1.ServiceTypeClusterIP, service.Spec.Type)
			require.Empty(t, service.Spec.ExternalName)
			require.Empty(t, service.Spec.ExternalIPs)
			require.Len(t, service.Spec.Ports, 1)
			require.Equal(t, tc.port, service.Spec.Ports[0].Port)
			require.Equal(t, tc.port, service.Spec.Ports[0].TargetPort.IntVal)
			require.Zero(t, service.Spec.Ports[0].NodePort)
			require.Equal(t, service.Name, set.Spec.ServiceName)
			require.Subset(t, service.Spec.Selector, set.Spec.Template.Labels)
			require.Equal(t, set.Name+"-0", service.Spec.Selector["statefulset.kubernetes.io/pod-name"])
			require.Equal(t, set.Spec.Template.Labels, set.Spec.Selector.MatchLabels)
			require.EqualValues(t, 1, *set.Spec.Replicas)
			require.Empty(t, set.Spec.VolumeClaimTemplates)
			require.Equal(t, d.cfg.StorageClass, *claim.Spec.StorageClassName)
			require.Equal(t, []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}, claim.Spec.AccessModes)
			require.Equal(t, "5Gi", claim.Spec.Resources.Requests.Storage().String())
			policy := s.policy.live.Spec
			require.Equal(t, *set.Spec.Selector, policy.PodSelector)
			require.ElementsMatch(t, []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress}, policy.PolicyTypes)
			require.Empty(t, policy.Egress)
			require.Len(t, policy.Ingress, 1)
			require.Len(t, policy.Ingress[0].From, 1)
			peer := policy.Ingress[0].From[0]
			require.Equal(t, map[string]string{"kubernetes.io/metadata.name": d.cfg.GatewayNamespace}, peer.NamespaceSelector.MatchLabels)
			require.Equal(t, map[string]string{"everstack.ai/app-service-client": "true"}, peer.PodSelector.MatchLabels)
			require.Len(t, policy.Ingress[0].Ports, 1)
			require.Equal(t, tc.port, policy.Ingress[0].Ports[0].Port.IntVal)
			require.Equal(t, corev1.ProtocolTCP, *policy.Ingress[0].Ports[0].Protocol)

			pod := set.Spec.Template.Spec
			require.False(t, *pod.AutomountServiceAccountToken)
			require.False(t, *pod.EnableServiceLinks)
			require.False(t, pod.HostNetwork || pod.HostPID || pod.HostIPC)
			require.True(t, *pod.SecurityContext.RunAsNonRoot)
			require.EqualValues(t, 999, *pod.SecurityContext.RunAsUser)
			require.EqualValues(t, 999, *pod.SecurityContext.FSGroup)
			require.Equal(t, corev1.SeccompProfileTypeRuntimeDefault, pod.SecurityContext.SeccompProfile.Type)
			require.Len(t, pod.Containers, 1)
			c := pod.Containers[0]
			require.NotNil(t, c.StartupProbe)
			require.NotNil(t, c.ReadinessProbe)
			require.NotNil(t, c.LivenessProbe)
			require.Len(t, pod.Volumes, 3)
			require.Equal(t, claim.Name, pod.Volumes[0].PersistentVolumeClaim.ClaimName)
			require.Equal(t, s.secret.live.Name, pod.Volumes[1].Secret.SecretName)
			require.EqualValues(t, 0440, *pod.Volumes[1].Secret.DefaultMode)
			for _, container := range append(pod.InitContainers, c) {
				require.Equal(t, tc.image, container.Image)
				require.True(t, *container.SecurityContext.RunAsNonRoot)
				require.True(t, *container.SecurityContext.ReadOnlyRootFilesystem)
				require.False(t, *container.SecurityContext.AllowPrivilegeEscalation)
				require.Equal(t, []corev1.Capability{"ALL"}, container.SecurityContext.Capabilities.Drop)
				require.Positive(t, container.Resources.Limits.Cpu().MilliValue())
				require.Positive(t, container.Resources.Limits.Memory().Value())
				require.Contains(t, container.VolumeMounts, corev1.VolumeMount{Name: "data", MountPath: "/data"})
			}
			raw, err := json.Marshal([]any{set, service, claim, s.policy.live})
			require.NoError(t, err)
			require.NotContains(t, string(raw), r.Password)
			require.NotContains(t, string(raw), r.Tenant)
			credentials := corev1.VolumeMount{Name: "credentials", MountPath: "/credentials", ReadOnly: true}
			if r.Kind == appservices.Postgres {
				require.Len(t, s.secret.live.Data, 1)
				verifier := string(s.secret.live.Data["scram"])
				require.True(t, strings.HasPrefix(verifier, "SCRAM-SHA-256$16384:"))
				require.False(t, strings.Contains(verifier, r.Password))
				require.False(t, strings.Contains(string(raw), verifier))
				require.Equal(t, []corev1.KeyToPath{{Key: "scram", Path: "scram"}}, pod.Volumes[1].Secret.Items)
				require.Len(t, pod.InitContainers, 1)
				init := pod.InitContainers[0]
				require.Contains(t, init.VolumeMounts, credentials)
				require.NotContains(t, c.VolumeMounts, credentials)
				require.Equal(t, []corev1.EnvVar{{Name: "PGDATA", Value: "/data/pgdata"}}, init.Env)
				require.Equal(t, init.Env, c.Env)
				script := strings.Join(init.Command, " ")
				require.Contains(t, script, "host app app all scram-sha-256")
				require.Contains(t, script, "CREATE ROLE app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS")
				require.Contains(t, script, "CREATE DATABASE app OWNER app")
				require.Contains(t, script, "pg_read_file('/credentials/scram')")
				require.NotContains(t, script, "/credentials/password")
				require.NotContains(t, script, "\\password")
			} else {
				require.Empty(t, pod.InitContainers)
				require.Contains(t, c.VolumeMounts, credentials)
				require.Contains(t, strings.Join(c.Args, " "), "--aclfile /credentials/users.acl --appendonly yes --appendfsync everysec")
				acl := string(s.secret.live.Data["users.acl"])
				require.NotContains(t, acl, r.Password)
				require.Contains(t, acl, fmt.Sprintf("user default reset off\nuser app reset on #%x ", sha256.Sum256([]byte(r.Password))))
				require.Contains(t, acl, "-@admin -@dangerous -@scripting")
			}
			markReady(t, d, r)
			client.ClearActions()
			ready, err = d.Ensure(ctx, r)
			require.NoError(t, err)
			require.True(t, ready)
			d.dial = func(_ context.Context, network, address string) (net.Conn, error) {
				require.Equal(t, "tcp", network)
				require.Equal(t, "10.96.3.10:"+strconv.Itoa(int(tc.port)), address)
				a, b := net.Pipe()
				t.Cleanup(func() { _ = b.Close() })
				return a, nil
			}
			conn, err := d.Dial(ctx, r)
			require.NoError(t, err)
			require.NoError(t, conn.Close())
			require.Empty(t, mutations(client))
		})
	}
}

func TestReconciliationAfterSecretFailure(t *testing.T) {
	d, client := testDriver(t)
	ctx, r := t.Context(), testResource(appservices.Postgres)
	var echoed string
	client.PrependReactor("create", "secrets", func(a ktesting.Action) (bool, runtime.Object, error) {
		if echoed == "" {
			echoed = string(a.(ktesting.CreateAction).GetObject().(*corev1.Secret).Data["scram"])
			return true, nil, errors.New("webhook echoed " + echoed + " " + r.Password)
		}
		return false, nil, nil
	})
	_, err := d.Prepare(ctx, r)
	require.Error(t, err)
	require.NotContains(t, err.Error(), r.Password)
	require.NotEmpty(t, echoed)
	require.False(t, strings.Contains(err.Error(), echoed))
	require.Equal(t, []string{"create networkpolicies", "create secrets"}, mutations(client))
	client.ClearActions()
	prepare(t, d, &r)
	_, err = d.Ensure(ctx, r)
	require.NoError(t, err)
	require.Equal(t, []string{"create secrets", "create persistentvolumeclaims", "create services", "create statefulsets"}, mutations(client))
	for _, who := range []appservices.Resource{
		{ID: r.ID, Tenant: "other", Kind: r.Kind, Password: r.Password},
		{ID: r.ID, Tenant: r.Tenant, Kind: appservices.Redis, Password: r.Password},
		{ID: r.ID, Tenant: r.Tenant, Kind: r.Kind, Password: strings.Repeat("a", 64)},
	} {
		client.ClearActions()
		assertRejected(t, d, who)
		require.Empty(t, mutations(client))
	}
}

func TestNoReprovisionOnVolumeLossOrPendingDeletion(t *testing.T) {
	d, client := testDriver(t)
	ctx, r := t.Context(), testResource(appservices.Redis)
	prepare(t, d, &r)
	_, err := d.Ensure(ctx, r)
	require.NoError(t, err)
	markReady(t, d, r)
	s, err := d.inspect(ctx, r)
	require.NoError(t, err)
	now := metav1.Now()
	s.claim.live.DeletionTimestamp = &now
	_, err = s.claim.api.Update(ctx, s.claim.live, metav1.UpdateOptions{})
	require.NoError(t, err)
	client.ClearActions()
	ready, err := d.Ensure(ctx, r)
	require.NoError(t, err)
	require.False(t, ready)
	_, err = d.Dial(ctx, r)
	require.Error(t, err)
	require.Empty(t, mutations(client))
	require.NoError(t, s.claim.api.Delete(ctx, s.claim.live.Name, metav1.DeleteOptions{}))
	client.ClearActions()
	_, err = d.Ensure(ctx, r)
	require.Error(t, err)
	require.Empty(t, mutations(client))
}
